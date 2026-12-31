package trigger

import (
	"context"
	"fmt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"log/slog"
)

func (t Trigger) authority() task.Authority {
	return task.Authority{Owner: t.Owner, Grantor: t.Grantor, GrantorProfile: t.GrantorProfile, GrantorUser: t.GrantorUser}
}

func (t *Trigger) setAuthority(a task.Authority) {
	t.Owner, t.Grantor, t.GrantorProfile, t.GrantorUser = a.Owner, a.Grantor, a.GrantorProfile, a.GrantorUser
}

// ReconcileOwnership runs before the first firing and on revocation.
func (e *Engine) ReconcileOwnership(ctx context.Context, s *task.Service, revoked task.Revoked) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ts, err := e.Store.List()
	if err != nil {
		return err
	}
	for _, t := range ts {
		var lost string
		if t.Grantor == "" {
			a, note, tag, err := s.Upgrade(t.Owner, &t.Maker, t.Task.Tags)
			if err != nil {
				return err
			}
			t.setAuthority(a)
			if note != "" {
				t.add(Entry{At: e.now(), Text: note})
			}
			lost = tag
		} else {
			if err := t.authority().Validate(); err != nil {
				return err
			}
			if revoked == nil || t.State != Active {
				continue
			}
			lost = revoked(t.authority(), t.Task.Tags)
			if lost == "" {
				continue
			}
		}
		paused := lost != "" && t.State == Active
		reason := fmt.Sprintf("trigger %s paused: grantor %s cannot authorize tag %q", t.Name, t.Grantor, lost)
		if paused {
			t.State = Paused
			t.add(Entry{At: e.now(), Text: reason})
		}
		if err := e.Store.Put(t); err != nil {
			return err
		}
		if paused && e.Tell != nil {
			owner, _ := access.ParseSubject(t.Owner)
			if err := e.Tell(ctx, owner, t.Notice(), reason); err != nil {
				slog.Warn("trigger pause notice failed", "trigger", t.Name, "error", err)
			}
		}
	}
	if revoked == nil {
		e.Store.migrated.Store(true)
	}
	return nil
}
