package task

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const agentsBusy = "every agent that could run it holds another task"

// Keep the episode across restarts and log truncation. Assignment ends it.
type dispatchWait struct {
	Reason string
	Since  time.Time
	Holder string
	Busy   bool
	Warned bool
}

func (d *Dispatcher) warnWaiting(ctx context.Context, open []Task, active map[string]bool) {
	if d.Svc.Notify == nil {
		return
	}
	now := d.Svc.now()
	type key struct{ owner, reason string }
	groups := map[key][]Task{}
	for _, t := range open {
		w := t.DispatchWait
		if w == nil || w.Warned || w.Busy || active[w.Holder] || now.Sub(w.Since) <= d.WaitWarnAfter {
			continue
		}
		if d.markWarned(t) {
			k := key{t.Owner, w.Reason}
			groups[k] = append(groups[k], t)
		}
	}
	for k, tasks := range groups {
		var lines []string
		for _, t := range tasks {
			lines = append(lines, fmt.Sprintf("%s has waited %s", head(t), now.Sub(t.DispatchWait.Since).Truncate(time.Second)))
		}
		d.Svc.notify(ctx, tasks[0], Pao, core.NoticeTaskWaiting, strings.Join(lines, "; ")+": "+k.reason)
	}
}

// Recheck the pass snapshot under the service lock before claiming a notice.
func (d *Dispatcher) markWarned(before Task) bool {
	s := d.Svc
	s.mu.Lock()
	defer s.mu.Unlock()
	t, folder, err := s.Store.Get(before.ID)
	if err != nil || t.Status != Open || t.Assignee != "" || t.DispatchWait == nil || *t.DispatchWait != *before.DispatchWait {
		return false
	}
	t.DispatchWait.Warned = true
	if err := s.Store.Put(folder, t); err != nil {
		slog.Warn("dispatch: could not record wait warning", "task", t.ID, "error", err)
		return false
	}
	return true
}
