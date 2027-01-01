// Package chanconf is who may see, add, change and remove the channels pao
// manages (#1143, ADR-0055, ADR-0083). The admin manages every channel. A
// person may add a channel of their own, and sees, changes and removes only
// the channels that are theirs: those they added and still own (ADR-0160). A
// channel the admin gave a person is theirs to use, not to redefine. The
// decision is made here, so the chat commands and the admin API both call this
// and check nothing themselves.
package chanconf

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

// Store is the channel configuration itself: what the node runs and the file
// pao manages. Whether a person may ask is decided here; forPerson, the person
// a change is made for ("" for the admin), is passed so the store checks again,
// inside the edit that writes the file, that a person's channel is still
// theirs: the owner read by the service may change before the write.
type Store interface {
	List(ctx context.Context) (apitypes.ChannelConfigListJSON, error)
	// Put redefines a channel on the same target, owner and provider. For a
	// person, the channel must be theirs when it is written.
	Put(ctx context.Context, c apitypes.ChannelConfigJSON, forPerson string) error
	// IssueClaim gives a one-time token for the channel c would define; the
	// channel is defined once its owner posts it in its conversation. A
	// person's token is redeemed only while the channel is new or still
	// theirs, and never replaces a token someone else is waiting on.
	IssueClaim(ctx context.Context, c apitypes.ChannelConfigJSON, forPerson string) (apitypes.ClaimTokenJSON, error)
	// Delete removes a channel from the managed file. For a person, the
	// channel must be theirs when it is removed.
	Delete(ctx context.Context, name, forPerson string) error
}

// Service is the channel configuration feature.
type Service struct {
	Store Store
}

// errNoStore is a node that manages no channels.
var errNoStore = apitypes.Wrap(apitypes.ErrConflict, errors.New("this node manages no channels: it was started without a configuration file"))

// errForeign refuses a person a channel that is not theirs, as one that does
// not exist.
func errForeign(name string) error {
	return apitypes.Wrap(apitypes.ErrNotFound, fmt.Errorf("no channel %q of yours", name))
}

// person is the person c acts as where c is not the admin; an unknown caller
// is refused.
func person(c reach.Caller) (string, error) {
	if c.Person == "" {
		return "", reach.ErrNoPerson
	}
	return c.Person, nil
}

// List is the channels c manages: every one for the admin, a person's own for
// a person. A person is shown only each provider's name and kind, to name one
// for a channel: whether its credential resolves, and which channels it
// carries, are the admin's.
func (s Service) List(ctx context.Context, c reach.Caller) (apitypes.ChannelConfigListJSON, error) {
	if s.Store == nil {
		return apitypes.ChannelConfigListJSON{}, errNoStore
	}
	all, err := s.Store.List(ctx)
	if err != nil || c.Operator {
		return all, err
	}
	who, err := person(c)
	if err != nil {
		return apitypes.ChannelConfigListJSON{}, err
	}
	out := apitypes.ChannelConfigListJSON{ManagedFile: all.ManagedFile, RestartNeeded: all.RestartNeeded,
		Channels: []apitypes.ChannelConfigEntryJSON{}, Providers: []apitypes.ProviderJSON{}}
	for _, ch := range all.Channels {
		if theirs(ch, who) {
			out.Channels = append(out.Channels, ch)
		}
	}
	for _, p := range all.Providers {
		out.Providers = append(out.Providers, apitypes.ProviderJSON{Name: p.Name, Kind: p.Kind})
	}
	return out, nil
}

// theirs reports whether ch is who's to see, change and remove: they added it
// and still own it.
func theirs(ch apitypes.ChannelConfigEntryJSON, who string) bool {
	return who != "" && ch.Owner == who && ch.AddedBy == who
}

// lookup is the channel named name, and whether there is one.
func (s Service) lookup(ctx context.Context, name string) (apitypes.ChannelConfigEntryJSON, bool, error) {
	all, err := s.Store.List(ctx)
	if err != nil {
		return apitypes.ChannelConfigEntryJSON{}, false, err
	}
	i := slices.IndexFunc(all.Channels, func(ch apitypes.ChannelConfigEntryJSON) bool { return ch.Name == name })
	if i < 0 {
		return apitypes.ChannelConfigEntryJSON{}, false, nil
	}
	return all.Channels[i], true, nil
}

// mine checks that the channel named name is who's; one that is not is
// refused as one that does not exist.
func (s Service) mine(ctx context.Context, who, name string) error {
	ch, ok, err := s.lookup(ctx, name)
	switch {
	case err != nil:
		return err
	case !ok || !theirs(ch, who):
		return errForeign(name)
	}
	return nil
}

// Put changes a channel c manages, keeping its owner: a person changes only
// their own channels, and keeps them theirs. The store checks the owner again
// as it writes.
func (s Service) Put(ctx context.Context, c reach.Caller, def apitypes.ChannelConfigJSON) error {
	if s.Store == nil {
		return errNoStore
	}
	forPerson := ""
	if !c.Operator {
		who, err := person(c)
		if err != nil {
			return err
		}
		if err := s.mine(ctx, who, def.Name); err != nil {
			return err
		}
		if def.Owner != who {
			return apitypes.Wrap(apitypes.ErrForbidden, fmt.Errorf("channel %q is yours: only the admin gives a channel to someone else", def.Name))
		}
		forPerson = who
	}
	return s.Store.Put(ctx, def, forPerson)
}

// Claim gives a token that defines the channel def names once its owner posts
// it in that conversation: a new channel, or one moved to another
// conversation or provider. A person claims only for themselves, a new
// channel or one of their own; the admin for anyone, or leaves a group's claim
// open (ADR-0128 point 4). A person's claim carries them, so the store checks
// again when it is redeemed that the channel is new or still theirs.
func (s Service) Claim(ctx context.Context, c reach.Caller, def apitypes.ChannelConfigJSON) (apitypes.ClaimTokenJSON, error) {
	if s.Store == nil {
		return apitypes.ClaimTokenJSON{}, errNoStore
	}
	forPerson := ""
	if !c.Operator {
		who, err := person(c)
		if err != nil {
			return apitypes.ClaimTokenJSON{}, err
		}
		forPerson = who
		switch def.Owner {
		case "":
			def.Owner = who
		case who:
		default:
			return apitypes.ClaimTokenJSON{}, apitypes.Wrap(apitypes.ErrForbidden, errors.New("you may add a channel only for yourself"))
		}
		ch, ok, err := s.lookup(ctx, def.Name)
		if err != nil {
			return apitypes.ClaimTokenJSON{}, err
		}
		if ok && !theirs(ch, who) {
			return apitypes.ClaimTokenJSON{}, apitypes.Wrap(apitypes.ErrConflict, fmt.Errorf("the name %q is taken: choose another", def.Name))
		}
	}
	if len(def.Groups) == 0 {
		all, err := s.Store.List(ctx)
		if err != nil {
			return apitypes.ClaimTokenJSON{}, err
		}
		def.Groups = groupsFor(def, all.Channels)
	}
	return s.Store.IssueClaim(ctx, def, forPerson)
}

// groupsFor is the group a claim for a group or topic target serves, where the
// claim names none (a chat command gives only the target): the configuration
// requires a group or topic target to list its group. A channel that moves
// within its group keeps that group's settings, and the one topic it is now
// for; otherwise the group is new, named after the channel, admitting the
// operators. A private target lists no groups.
func groupsFor(def apitypes.ChannelConfigJSON, channels []apitypes.ChannelConfigEntryJSON) []apitypes.GroupConfigJSON {
	if def.Target == "" || def.Target == config.TargetPrivate {
		return nil
	}
	group, topic, _ := strings.Cut(def.Target, "/")
	if group == "" {
		return nil // not a target; the configuration check says why
	}
	taken := map[string]bool{}
	for _, ch := range channels {
		if ch.Name == def.Name {
			if len(ch.Groups) == 1 && ch.Groups[0].ID == group {
				g := ch.Groups[0]
				// non-nil even when empty: the topics are given, so the
				// store keeps none the channel had (it keeps a group's
				// topics only when a form leaves them out)
				topics := []apitypes.TopicConfigJSON{}
				for _, t := range g.Topics {
					if t.ID == topic {
						topics = append(topics, t)
					}
				}
				g.Topics = topics
				return []apitypes.GroupConfigJSON{g}
			}
			continue // the claim replaces it, names and all
		}
		for _, g := range ch.Groups {
			taken[g.Name] = true
			for _, t := range g.Topics {
				taken[t.Name] = true
			}
		}
	}
	return []apitypes.GroupConfigJSON{{ID: group, Name: freeName(def.Name, taken), Members: config.MembersOperators}}
}

// freeName is name, or name with the first free "-<n>" suffix, that no group
// or topic on the node is named: their names are unique on the node. It stays
// within the 32 characters a name may have.
func freeName(name string, taken map[string]bool) string {
	for n := 1; ; n++ {
		c := name
		if n > 1 {
			suffix := fmt.Sprintf("-%d", n)
			c = name[:min(len(name), 32-len(suffix))] + suffix
		}
		if !taken[c] {
			return c
		}
	}
}

// Delete removes a channel c manages: a person only their own. The store
// checks the owner again as it removes it.
func (s Service) Delete(ctx context.Context, c reach.Caller, name string) error {
	if s.Store == nil {
		return errNoStore
	}
	forPerson := ""
	if !c.Operator {
		who, err := person(c)
		if err != nil {
			return err
		}
		if err := s.mine(ctx, who, name); err != nil {
			return err
		}
		forPerson = who
	}
	return s.Store.Delete(ctx, name, forPerson)
}
