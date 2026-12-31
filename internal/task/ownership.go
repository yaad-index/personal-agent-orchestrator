package task

import (
	"context"
	"errors"
	"fmt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"log/slog"
)

// ResolveAgent returns the immutable launch identity needed for revocation.
type ResolveAgent func(name string) (owner, profile, user string)

type Authority struct {
	Owner, Grantor, GrantorProfile, GrantorUser string
}

func ResolveAuthority(who access.Subject, resolve ResolveAgent) Authority {
	a := Authority{Owner: who.String(), Grantor: who.String()}
	if who.Kind == access.KindAgent {
		a.Owner, a.GrantorProfile, a.GrantorUser = resolve(who.Name)
	}
	return a
}

func (a Authority) Validate() error {
	o, err := access.ParseSubject(a.Owner)
	if err != nil || o.Kind == access.KindAgent {
		return fmt.Errorf("invalid user owner %q", a.Owner)
	}
	g, err := access.ParseSubject(a.Grantor)
	if err != nil {
		return fmt.Errorf("invalid grantor %q", a.Grantor)
	}
	if g.Kind != access.KindAgent && (a.GrantorProfile != "" || a.GrantorUser != "") {
		return fmt.Errorf("only agent grantors have launch records")
	}
	return nil
}

func (t Task) Authority() Authority {
	return Authority{t.Owner, t.Grantor, t.GrantorProfile, t.GrantorUser}
}
func (t *Task) setAuthority(a Authority) {
	t.Owner, t.Grantor, t.GrantorProfile, t.GrantorUser = a.Owner, a.Grantor, a.GrantorProfile, a.GrantorUser
}

// Upgrade recovers an old owner's launch record once. An absent agent
// leaves an operator-owned record with no recoverable launch identity.
func (s *Service) Upgrade(owner string, maker *string, tags []string) (Authority, string, string, error) {
	who, err := access.ParseSubject(owner)
	if err != nil {
		return Authority{}, "", "", err
	}
	a := ResolveAuthority(who, s.Resolve)
	var note, lost string
	if who.Kind == access.KindAgent {
		if *maker == "" {
			*maker = owner
		}
		if a.Owner == "" || a.GrantorProfile == "" || a.GrantorUser == "" {
			a.Owner, a.GrantorProfile, a.GrantorUser = "operator", "", ""
			note = "reassigned to operator because the launch record of " + owner + " is unavailable"
			if len(tags) > 0 {
				lost = tags[0]
			}
		} else {
			lost, _ = s.unheld(who, tags)
		}
	}
	return a, note, lost, a.Validate()
}

// Revoked returns a lost tag for a recorded authority, or empty.
type Revoked func(Authority, []string) string

// ReconcileOwnership runs at startup with nil revoked, then on grant losses.
// Each rewritten file contains both the identity and any required pause.
func (s *Service) ReconcileOwnership(ctx context.Context, revoked Revoked) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, failures := s.Store.List()
	if revoked == nil && failures != nil {
		slog.Warn("skipping unreadable records during migration", "error", failures)
		failures = nil
	}
	for _, e := range entries {
		t := e.Task
		var lost string
		if t.Grantor == "" {
			a, note, tag, err := s.Upgrade(t.Owner, &t.Maker, t.Tags)
			if err != nil {
				failures = errors.Join(failures, err)
				continue
			}
			t.setAuthority(a)
			if note != "" {
				t.add(LogEntry{At: s.now(), By: Pao, Kind: EntryLog, Text: note})
			}
			lost = tag
		} else {
			if err := t.Authority().Validate(); err != nil {
				failures = errors.Join(failures, err)
				continue
			}
			if revoked == nil || e.Folder != FolderOpen || t.Status.Terminal() || t.Status == Paused {
				continue
			}
			lost = revoked(t.Authority(), t.Tags)
			if lost == "" {
				continue
			}
		}
		paused := lost != "" && e.Folder == FolderOpen && !t.Status.Terminal() && t.Status != Paused
		reason := fmt.Sprintf("task %s paused: grantor %s cannot authorize tag %q", t.ID, t.Grantor, lost)
		worker := t.Assignee
		if paused {
			t.setStatus(Paused)
			if !t.OneOff {
				t.Assignee = ""
			}
			t.add(LogEntry{At: s.now(), By: Pao, Kind: EntryStatus, Status: Paused, Text: reason})
		}
		if err := s.Store.Put(e.Folder, t); err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		if paused {
			s.notify(ctx, t, Pao, core.NoticeTaskPaused, reason)
			if worker != "" && !t.OneOff && s.Tell != nil {
				if err := s.Tell(ctx, worker, t.Owner, reason); err != nil {
					slog.Warn("task pause notice failed", "agent", worker, "error", err)
				}
			}
		}
	}
	if revoked == nil {
		s.Store.migrated.Store(true)
	}
	return failures
}
