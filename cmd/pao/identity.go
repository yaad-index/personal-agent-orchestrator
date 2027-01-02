package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// IdentityCmd groups the commands that manage who the humans are and which
// sender ids are theirs.
type IdentityCmd struct {
	Subjects   SubjectsCmd      `cmd:"" help:"List the human subjects."`
	Add        SubjectAddCmd    `cmd:"" help:"Create a human subject."`
	Operator   OperatorCmd      `cmd:"" help:"Flag a subject as acting as the operator, or clear the flag."`
	Permission PermissionCmd    `cmd:"" help:"Set the base channel for notices, task results and gate questions, or go back to the first of theirs, privately."`
	ChatLevel  ChatLevelCmd     `cmd:"" name:"chat-level" help:"Set the least level of pao's notices shown in a person's chat: info, warn or error (ADR-0148). Every notice is kept in their operational folder whatever it is."`
	Tags       SubjectTagsCmd   `cmd:"" help:"Add or remove tags a subject carries, which bound what it may give (ADR-0068)."`
	Skills     SubjectSkillsCmd `cmd:"" help:"Set a subject's own skills source, looked up before the node's for their agents, or remove it (ADR-0070)."`
	Remove     SubjectRemoveCmd `cmd:"" help:"Delete a subject and every binding that resolves to it."`
	Signout    SignoutCmd       `cmd:"" help:"End every sign-in a person has to the user UI at /me (ADR-0162)."`
	Bindings   BindingsCmd      `cmd:"" help:"List the bindings, of one subject or of all."`
	Bind       BindCmd          `cmd:"" help:"Tie a provider's sender id to a subject."`
	Revoke     RevokeCmd        `cmd:"" help:"Remove a binding; the sender id is unbound again."`
	Invite     InviteCmd        `cmd:"" help:"Issue an invitation that registers its holder as the given subject."`
	Invites    InvitesCmd       `cmd:"" help:"List the invitations."`
	Uninvite   UninviteCmd      `cmd:"" help:"Revoke an invitation before it is used."`
}

// SubjectsCmd lists subjects.
type SubjectsCmd struct{ NodeFlags }

// Run implements identity subjects.
func (c SubjectsCmd) Run() error { return c.run(os.Stdout) }

func (c SubjectsCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	subs, err := cl.Subjects(ctx)
	if err != nil {
		return err
	}
	for _, s := range subs {
		// their base channel: the one set, or, unset, the
		// first of theirs, privately (ADR-0081)
		perm := s.Permission
		switch {
		case perm != "":
		case s.Reaches != "":
			perm = "private:" + s.Reaches
		default:
			perm = "private"
		}
		src := s.Skills
		if src == "" {
			src = "-"
		}
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", s.Name, s.Created.UTC().Format("2006-01-02T15:04:05Z"), flagWord(s.Operator), perm, tagList(s.Tags), src); err != nil {
			return err
		}
	}
	return nil
}

// SubjectAddCmd creates a subject.
type SubjectAddCmd struct {
	NodeFlags
	Name       string `arg:"" help:"Subject name: lowercase letters, digits, '-' and '_', at most 32."`
	Permission string `help:"The subject's base channel; by default the first of theirs, privately."`
}

// Run implements identity add.
func (c SubjectAddCmd) Run() error { return c.run(os.Stdout) }

func (c SubjectAddCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	if err := cl.AddSubject(ctx, c.Name); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "subject %s added\n", c.Name); err != nil {
		return err
	}
	if c.Permission == "" {
		return nil
	}
	if err := cl.SetPermission(ctx, c.Name, c.Permission); err != nil {
		return fmt.Errorf("its permission channel was not set: %w", err)
	}
	_, err = fmt.Fprintf(w, "%s's permission channel is %s\n", c.Name, c.Permission)
	return err
}

// PermissionCmd sets a subject's base channel (ADR-0081).
type PermissionCmd struct {
	NodeFlags
	Name    string `arg:"" help:"Subject."`
	Channel string `arg:"" optional:"" help:"A channel of the subject's. Left out, pao reaches them on the first of theirs, privately."`
}

// Run implements identity permission.
func (c PermissionCmd) Run() error { return c.run(os.Stdout) }

func (c PermissionCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	if err := cl.SetPermission(ctx, c.Name, c.Channel); err != nil {
		return err
	}
	where := c.Channel
	if where == "" {
		where = "the first of their channels, in their private conversation"
	}
	_, err = fmt.Fprintf(w, "pao reaches %s in %s\n", c.Name, where)
	return err
}

// ChatLevelCmd sets the least level of pao's notices a person's chat shows
// (ADR-0148 point 3).
type ChatLevelCmd struct {
	NodeFlags
	Name  string `arg:"" help:"Subject."`
	Level string `arg:"" optional:"" help:"info, warn or error. Left out, the default, warn: info is kept only in the operational folder."`
}

// Run implements identity chat-level.
func (c ChatLevelCmd) Run() error { return c.run(os.Stdout) }

func (c ChatLevelCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	if err := cl.SetChatLevel(ctx, c.Name, c.Level); err != nil {
		return err
	}
	level := cmp.Or(c.Level, core.DefaultChatLevel.String())
	_, err = fmt.Fprintf(w, "%s's chat shows pao's notices at %s and above; every notice is kept in their operational folder\n", c.Name, level)
	return err
}

// SubjectRemoveCmd deletes a subject.
type SubjectRemoveCmd struct {
	NodeFlags
	Name string `arg:"" help:"Subject to delete."`
}

// Run implements identity remove.
func (c SubjectRemoveCmd) Run() error { return c.run(os.Stdout) }

func (c SubjectRemoveCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	if err := cl.RemoveSubject(ctx, c.Name); err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "subject %s removed with its bindings\n", c.Name)
	return err
}

// SignoutCmd ends a person's sign-ins to the user UI.
type SignoutCmd struct {
	NodeFlags
	Name string `arg:"" help:"The person whose sign-ins to end."`
}

// Run implements identity signout.
func (c SignoutCmd) Run() error { return c.run(os.Stdout) }

func (c SignoutCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	if err := cl.SignOutSubject(ctx, c.Name); err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s is signed out of the user UI; they sign in again with a new code\n", c.Name)
	return err
}

// BindingsCmd lists bindings.
type BindingsCmd struct {
	NodeFlags
	Subject string `help:"Only the bindings of this subject."`
}

// Run implements identity bindings.
func (c BindingsCmd) Run() error { return c.run(os.Stdout) }

func (c BindingsCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	bs, err := cl.Bindings(ctx, c.Subject)
	if err != nil {
		return err
	}
	for _, b := range bs {
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\n", b.Channel, b.Sender, b.Subject); err != nil {
			return err
		}
	}
	return nil
}

// BindCmd binds a sender id to a subject.
type BindCmd struct {
	NodeFlags
	Channel string `arg:"" help:"Provider name: a sender id is the provider's, whichever of its channels it writes in."`
	Sender  string `arg:"" help:"The platform's own id for the sender on that provider."`
	Subject string `arg:"" help:"Subject the sender resolves to."`
}

// Run implements identity bind.
func (c BindCmd) Run() error { return c.run(os.Stdout) }

func (c BindCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	if err := cl.Bind(ctx, bindingOf(c.Channel, c.Sender, c.Subject)); err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s %s bound to %s\n", c.Channel, c.Sender, c.Subject)
	return err
}

// RevokeCmd removes a binding.
type RevokeCmd struct {
	NodeFlags
	Channel string `arg:"" help:"Provider name."`
	Sender  string `arg:"" help:"The sender id to unbind."`
}

// Run implements identity revoke.
func (c RevokeCmd) Run() error { return c.run(os.Stdout) }

func (c RevokeCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	if err := cl.Revoke(ctx, c.Channel, c.Sender); err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s %s unbound\n", c.Channel, c.Sender)
	return err
}

func bindingOf(channel, sender, subject string) apitypes.BindingJSON {
	return apitypes.BindingJSON{Channel: channel, Sender: sender, Subject: subject}
}

// InviteCmd issues an invitation.
type InviteCmd struct {
	NodeFlags
	Subject string        `arg:"" help:"Subject the invitation registers its holder as."`
	TTL     time.Duration `help:"How long the invitation lasts. Default 15m." default:"0s"`
}

// Run implements identity invite.
func (c InviteCmd) Run() error { return c.run(os.Stdout) }

func (c InviteCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	inv, err := cl.Invite(ctx, c.Subject, c.TTL)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "invitation %s for %s, valid until %s\nsecret (shown once): %s\n", inv.ID, inv.Subject, inv.Expires.UTC().Format("2006-01-02T15:04:05Z"), inv.Secret)
	return err
}

// InvitesCmd lists invitations.
type InvitesCmd struct{ NodeFlags }

// Run implements identity invites.
func (c InvitesCmd) Run() error { return c.run(os.Stdout) }

func (c InvitesCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	invs, err := cl.Invitations(ctx)
	if err != nil {
		return err
	}
	for _, i := range invs {
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\n", i.ID, i.Subject, i.Expires.UTC().Format("2006-01-02T15:04:05Z")); err != nil {
			return err
		}
	}
	return nil
}

// UninviteCmd revokes an invitation.
type UninviteCmd struct {
	NodeFlags
	ID string `arg:"" help:"Invitation id, as invites lists it."`
}

// Run implements identity uninvite.
func (c UninviteCmd) Run() error { return c.run(os.Stdout) }

func (c UninviteCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	if err := cl.RevokeInvitation(ctx, c.ID); err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "invitation %s revoked\n", c.ID)
	return err
}

func flagWord(op bool) string {
	if op {
		return "operator"
	}
	return "-"
}

// SubjectTagsCmd changes the tags a subject carries (ADR-0068 point 7).
type SubjectTagsCmd struct {
	NodeFlags
	Name   string   `arg:"" help:"Subject whose tags to change."`
	Add    []string `help:"A tag to add (repeatable)."`
	Remove []string `help:"A tag to remove (repeatable)."`
}

// Run implements identity tags.
func (c SubjectTagsCmd) Run() error { return c.run(os.Stdout) }

func (c SubjectTagsCmd) run(w io.Writer) error {
	if len(c.Add) == 0 && len(c.Remove) == 0 {
		return errors.New("give --add or --remove")
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	tags, err := cl.ChangeSubjectTags(ctx, c.Name, apitypes.TagChangeJSON{Add: c.Add, Remove: c.Remove})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "subject %s carries: %s\n", c.Name, tagList(tags))
	return err
}

// SubjectSkillsCmd sets a subject's own skills source (ADR-0070 point 1).
type SubjectSkillsCmd struct {
	NodeFlags
	Name string `arg:"" help:"Subject."`
	Dir  string `arg:"" optional:"" help:"The source: a directory on the node with an index.yaml. Left out, the subject's source is removed and their agents use the node's alone."`
}

// Run implements identity skills.
func (c SubjectSkillsCmd) Run() error { return c.run(os.Stdout) }

func (c SubjectSkillsCmd) run(w io.Writer) error {
	dir := c.Dir
	if dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		dir = abs
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	if err := cl.SetSubjectSkills(ctx, c.Name, dir); err != nil {
		return err
	}
	if dir == "" {
		_, err = fmt.Fprintf(w, "%s keeps no skills source: their agents use the node's alone\n", c.Name)
		return err
	}
	_, err = fmt.Fprintf(w, "%s's skills come from %s, then the node's\n", c.Name, dir)
	return err
}

// tagList is tags as one column: comma-separated, or "-" for none.
func tagList(tags []string) string {
	if len(tags) == 0 {
		return "-"
	}
	return strings.Join(tags, ",")
}

// OperatorCmd flags or unflags an operator subject.
type OperatorCmd struct {
	NodeFlags
	Name string `arg:"" help:"Subject to flag."`
	Off  bool   `help:"Clear the flag instead of setting it."`
}

// Run implements identity operator.
func (c OperatorCmd) Run() error { return c.run(os.Stdout) }

func (c OperatorCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	if err := cl.SetOperator(ctx, c.Name, !c.Off); err != nil {
		return err
	}
	if c.Off {
		_, err = fmt.Fprintf(w, "subject %s is no longer an operator\n", c.Name)
	} else {
		_, err = fmt.Fprintf(w, "subject %s now acts as the operator\n", c.Name)
	}
	return err
}
