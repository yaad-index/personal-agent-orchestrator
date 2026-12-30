package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// A gauge can retain an earlier turn end while the harness is thinking.
// Require the last non-metadata record of the bound file to end a turn. An
// incomplete, oversized or unrecognized record defers the restart.
func endedTurn(path string, reader core.ContextReader, input time.Time) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !st.ModTime().After(input) || st.Size() < 2 {
		return false
	}
	size := min(st.Size(), 1<<20)
	b := make([]byte, size)
	if _, err = f.ReadAt(b, st.Size()-size); err != nil || b[size-1] != '\n' {
		return false
	}
	b = b[:size-1]
	metadata, _ := reader.(interface{ TurnMetadata([]byte) bool })
	for len(b) > 0 {
		start := bytes.LastIndexByte(b, '\n') + 1
		if start == 0 && size < st.Size() {
			return false
		}
		line := b[start:]
		if metadata == nil || !metadata.TurnMetadata(line) {
			r, ok := reader.Read(line)
			return ok && r.TurnEnded
		}
		if start == 0 {
			return false
		}
		b = b[:start-1]
	}
	return false
}

func (e compactEnv) sessionLock(name string) *sync.Mutex {
	v, _ := e.work.LoadOrStore(name, new(sync.Mutex))
	return v.(*sync.Mutex)
}

type autoRestart struct {
	execs *execer
	life  lifecycle
	env   compactEnv
	tasks *task.Service
	orch  orchestrator
	idle  func(context.Context, core.Profile) bool
	tell  func(kind, text string)
}

var errWaiting = errors.New("waiting for a safe restart")

func (a *autoRestart) safe(ctx context.Context, p core.Profile) bool {
	e, n := a.env, p.Name
	return ctx.Err() == nil && a.orch().AutoRestart.Allows(p.TemplateName) && e.reg.Stale(n) && e.reg.ActivityKnown(n) &&
		!e.reg.Calling(n) && !e.GateAsked(n) && !e.MenuAsked(n) && !e.Blocked(ctx, n) && a.idle(ctx, p)
}

func (a *autoRestart) attempt(ctx context.Context, p core.Profile) error {
	n := p.Name
	lock := a.env.sessionLock(n)
	if !lock.TryLock() {
		return errWaiting
	}
	defer lock.Unlock()
	commands := a.execs.commandLock(n)
	if !commands.TryLock() {
		return errWaiting
	}
	defer commands.Unlock()
	if !a.safe(ctx, p) {
		return errWaiting
	}
	release, ok := a.tasks.ReserveRestart(n)
	if !ok {
		return errWaiting
	}
	defer release()
	resumeDelivery, ok := a.life.router.TryHoldDelivery(n)
	if !ok {
		return errWaiting
	}
	defer resumeDelivery()
	return a.life.resumeWhen(ctx, n, func(current core.Profile) error {
		if !a.safe(ctx, current) {
			return errWaiting
		}
		return nil
	})
}

func (a *autoRestart) run(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	waiting := map[string]time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.pass(ctx, waiting)
		}
	}
}

// pass tries every running agent with a stale tool connection whose profile
// allows it (ADR-0146 point 5). A task's one-off has no restart (ADR-0121
// point 3), so it is not tried.
func (a *autoRestart) pass(ctx context.Context, waiting map[string]time.Time) {
	for _, v := range a.env.reg.All() {
		n := v.Profile.Name
		if !v.Stale || v.Info.OneOff || v.State != core.Running || !a.orch().AutoRestart.Allows(v.Profile.TemplateName) {
			delete(waiting, n)
			continue
		}
		err := a.attempt(ctx, v.Profile)
		if ctx.Err() != nil {
			return
		}
		switch {
		case err == nil:
			delete(waiting, n)
			slog.Info("automatically resumed agent", "agent", n, "reason", "stale tool connection")
			a.tell(core.NoticeAgent, fmt.Sprintf("Automatically restarted agent %q with resume because its tool connection was stale.", n))
		case !a.env.reg.Stale(n):
			if _, state, _ := a.env.reg.Lookup(n); state == core.Running {
				delete(waiting, n)
				continue
			}
			slog.Warn("automatic resume did not complete", "agent", n, "error", err)
			a.tell(core.NoticeAgentFailed, fmt.Sprintf("Automatic resume of agent %q failed after its stale session stopped. Check the session.", n))
		default:
			deadline, seen := waiting[n]
			if !seen {
				waiting[n] = time.Now().Add(time.Minute)
				continue
			}
			if deadline.IsZero() || time.Now().Before(deadline) {
				continue
			}
			waiting[n] = time.Time{} // Already notified.
			slog.Info("automatic resume deferred", "agent", n, "error", err)
			a.tell(core.NoticeRestartPending, fmt.Sprintf("Agent %q still has a stale tool connection. Waiting for a safe point and a resumable conversation.", n))
		}
	}
}
