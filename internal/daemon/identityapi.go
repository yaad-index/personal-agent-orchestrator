package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	"github.com/yaad-index/personal-agent-orchestrator/internal/operational"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

// identityAPI is the operator's view of subjects and bindings
// (adminapi.IdentityAPI), over this node's identity store.
type identityAPI struct {
	s *identity.Store
	// providers are the providers the node was started with. A sender is
	// bound on its provider, so a binding under any other name would never be
	// read.
	providers []string
	// owners holds the owner of each channel the node runs, by name.
	owners map[string]string
	// reaches says which one channel pao reaches a person on now (ADR-0081);
	// nil says nothing.
	reaches func(person string) (string, bool, bool)
	// tagged says what carries name as a tag other than as that person's
	// owner tag, or "" for nothing; nil checks nothing.
	tagged func(name string) string
	// folders are the people's operational folders (ADR-0148): a person
	// added has theirs made; nil makes none.
	folders *operational.Folders
}

func identityErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, identity.ErrNoSubject), errors.Is(err, identity.ErrNoBinding), errors.Is(err, identity.ErrNoInvitation):
		return translated{apitypes.ErrNotFound, err}
	case errors.Is(err, identity.ErrSubjectExists), errors.Is(err, identity.ErrBound):
		return translated{apitypes.ErrConflict, err}
	case errors.Is(err, identity.ErrInvalid):
		return translated{apitypes.ErrBadRequest, err}
	}
	return err
}

// AddSubject adds a person, unless their name is already a tag something here
// carries for another reason: a person's name on an agent is that person's
// owner tag, so it would attach to them unseen (ADR-0065 point 6). The check
// and the add are not one step: a tag added in between is caught by the owner
// check at the next start.
func (a identityAPI) AddSubject(_ context.Context, name string) error {
	if a.tagged != nil {
		if what := a.tagged(name); what != "" {
			return translated{apitypes.ErrConflict, fmt.Errorf("%q is already a tag %s carries; a person's name on an agent is that person's owner tag, so rename the tag or the person first", name, what)}
		}
	}
	if err := a.s.AddSubject(name); err != nil {
		return identityErr(err)
	}
	if a.folders != nil {
		if err := a.folders.Ensure(name); err != nil {
			slog.Warn("could not make a person's operational folder; it is made at their first notice", "user", name, "error", err)
		}
	}
	return nil
}

func (a identityAPI) RemoveSubject(_ context.Context, name string) error {
	return identityErr(a.s.RemoveSubject(name))
}

func (a identityAPI) SetOperator(_ context.Context, name string, on bool) error {
	return identityErr(a.s.SetOperator(name, on))
}

// SetPermission sets a subject's permission channel: one of the channels the
// node runs that the subject owns, since pao asks there about the subject's
// agents (ADR-0058 point 6), or "" for the subject's private conversation.
func (a identityAPI) SetPermission(ctx context.Context, name, channel string) error {
	return a.SetChannel(ctx, name, "base", channel)
}

func (a identityAPI) SetChannel(_ context.Context, name, purpose, channel string) error {
	if owner, ok := a.owners[channel]; channel != "" && (!ok || owner != name) {
		if !ok {
			return translated{apitypes.ErrBadRequest, fmt.Errorf("no channel %q", channel)}
		}
		return translated{apitypes.ErrBadRequest, fmt.Errorf("channel %q is %s's, not %s's: a delivery channel is one of the user's own", channel, owner, name)}
	}
	return identityErr(a.s.SetChannel(name, purpose, channel))
}

// SetChatLevel sets the least level of pao's notices the subject's chat shows
// (ADR-0148 point 3).
func (a identityAPI) SetChatLevel(_ context.Context, name, level string) error {
	return identityErr(a.s.SetChatLevel(name, level))
}

// ChangeTags changes the tags a subject carries (ADR-0068 point 7). The
// operator's surface is the only caller.
func (a identityAPI) ChangeTags(_ context.Context, name string, c apitypes.TagChangeJSON) ([]string, error) {
	tags, err := a.s.ChangeTags(name, c.Add, c.Remove)
	return tags, identityErr(err)
}

// SetSkills sets a subject's own skills source (ADR-0070 point 1), once its
// index reads as valid, so a source pao could not use is refused when it is
// set rather than found broken later. "" removes it.
func (a identityAPI) SetSkills(_ context.Context, name, dir string) error {
	if dir != "" {
		if _, err := skills.Load(dir); err != nil {
			return translated{apitypes.ErrBadRequest, err}
		}
	}
	return identityErr(a.s.SetSkills(name, dir))
}

func (a identityAPI) Subjects(context.Context) ([]apitypes.SubjectJSON, error) {
	subs, err := a.s.Subjects()
	out := make([]apitypes.SubjectJSON, 0, len(subs))
	for _, s := range subs {
		j := apitypes.SubjectJSON{Name: s.Name, Created: s.Created, Operator: s.Operator, Permission: s.Permission, NotificationChannel: s.NotificationChannel, PermissionAskChannel: s.PermissionAskChannel, ChatLevel: cmp.Or(s.ChatLevel, core.DefaultChatLevel.String()), Tags: s.Tags, Skills: s.Skills}
		if a.folders != nil {
			if dir, err := a.folders.Dir(s.Name); err == nil {
				j.OperationalDir = dir
			}
		}
		if a.reaches != nil {
			if ch, _, ok := a.reaches(s.Name); ok {
				j.Reaches = ch
			}
		}
		out = append(out, j)
	}
	return out, identityErr(err)
}

func (a identityAPI) Bind(_ context.Context, b apitypes.BindingJSON) error {
	if !slices.Contains(a.providers, b.Channel) {
		return translated{apitypes.ErrBadRequest, fmt.Errorf("no provider %q: a sender is bound on the provider it writes through, not on a channel (have: %q)", b.Channel, a.providers)}
	}
	return identityErr(a.s.Bind(b.Channel, b.Sender, b.Subject))
}

func (a identityAPI) Revoke(_ context.Context, channel, sender string) error {
	return identityErr(a.s.Revoke(channel, sender))
}

func (a identityAPI) Bindings(_ context.Context, subject string) ([]apitypes.BindingJSON, error) {
	bs, err := a.s.Bindings(subject)
	out := make([]apitypes.BindingJSON, 0, len(bs))
	for _, b := range bs {
		out = append(out, apitypes.BindingJSON{Channel: b.Channel, Sender: b.Sender, Subject: b.Subject})
	}
	return out, identityErr(err)
}

func (a identityAPI) Invite(_ context.Context, subject string, ttl time.Duration) (apitypes.InvitationJSON, error) {
	secret, inv, err := a.s.Invite(subject, ttl)
	if err != nil {
		return apitypes.InvitationJSON{}, identityErr(err)
	}
	return apitypes.InvitationJSON{ID: inv.ID, Subject: inv.Subject, Expires: inv.Expires, Secret: secret}, nil
}

func (a identityAPI) Invitations(context.Context) ([]apitypes.InvitationJSON, error) {
	invs, err := a.s.Invitations()
	out := make([]apitypes.InvitationJSON, 0, len(invs))
	for _, i := range invs {
		out = append(out, apitypes.InvitationJSON{ID: i.ID, Subject: i.Subject, Expires: i.Expires})
	}
	return out, identityErr(err)
}

func (a identityAPI) RevokeInvitation(_ context.Context, id string) error {
	return identityErr(a.s.RevokeInvitation(id))
}

// channelOwners maps each channel to its owner.
func channelOwners(chs []config.Channel) map[string]string {
	out := make(map[string]string, len(chs))
	for _, c := range chs {
		out[c.Name] = c.Owner
	}
	return out
}

// providerNames lists the configured providers by name.
func providerNames(ps []config.Provider) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.Name)
	}
	return out
}
