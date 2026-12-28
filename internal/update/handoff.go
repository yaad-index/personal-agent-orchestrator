package update

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
)

// HandoffEnv names the variable a build started by a Supervisor finds its
// handoff in: the descriptors it says it serves on and waits on before it
// reports the update.
const HandoffEnv = "PAO_UPDATE_HANDOFF"

// SupervisorEnv names the variable a Supervisor says, beside the handoff,
// what it does with what a build hands back. A supervisor from a release
// before #952 does not set it: it installs only an agent's update, so a
// release the node staged of itself would never be installed under it.
const SupervisorEnv = "PAO_UPDATE_SUPERVISOR"

// installsStaged is what a Supervisor says in SupervisorEnv: it installs a
// release the node staged of its own build.
const installsStaged = "staged"

// handoffFDs are the descriptors a Supervisor hands a build: the first to say
// it serves (and where it keeps an update it hands back), the second closed
// once the update's outcome is recorded.
const handoffFDs = "3,4"

// Handoff is the side of a supervised start the started build holds. A nil
// Handoff is a start no Supervisor made, and Serving does nothing.
type Handoff struct {
	ready, proceed *os.File
	record         string
	// staged says the supervisor installs a release the node staged of its
	// own build (SupervisorEnv).
	staged bool
}

// servingLine starts what a build says on the first descriptor once it
// serves; the rest, when given, is the path of its update record.
const servingLine = "serving"

// InstallsStaged says a release the node stages of its own build would be
// installed: by the Supervisor this build serves under, when it says so, or
// by this process itself when no supervisor started it. A build serving
// under a supervisor from an earlier release must not stage one: it would
// hand it back, be started again as it was, and stage it again.
func (h *Handoff) InstallsStaged() bool {
	return h == nil || h.staged
}

// UpdateAt names record as where this build keeps an update it hands back
// to its Supervisor, which Serving passes on: the build's own state
// directory, which may not be the one the supervisor started with.
func (h *Handoff) UpdateAt(record string) {
	if h != nil {
		h.record = record
	}
}

// TakeHandoff takes the handoff a Supervisor gave this process, nil when none
// did, and returns env without it (and without what the supervisor said it
// does, SupervisorEnv), so a build that starts itself again later does not
// take it a second time.
func TakeHandoff(env []string) (*Handoff, []string) {
	var h *Handoff
	staged := false
	kept := make([]string, 0, len(env))
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, SupervisorEnv+"="); ok {
			staged = slices.Contains(strings.Split(v, ","), installsStaged)
			continue
		}
		v, ok := strings.CutPrefix(kv, HandoffEnv+"=")
		if !ok {
			kept = append(kept, kv)
			continue
		}
		if v == handoffFDs && h == nil {
			syscall.CloseOnExec(3)
			syscall.CloseOnExec(4)
			h = &Handoff{ready: os.NewFile(3, "update-ready"), proceed: os.NewFile(4, "update-proceed")}
		}
	}
	_ = os.Unsetenv(HandoffEnv)
	_ = os.Unsetenv(SupervisorEnv)
	if h != nil {
		h.staged = staged
	}
	return h, kept
}

// Serving tells the Supervisor this build serves, and where it keeps an
// update it hands back (UpdateAt), then waits until it has
// recorded the update's outcome (or is gone, or ctx ends), so what the build
// reports next is that outcome.
func (h *Handoff) Serving(ctx context.Context) {
	if h == nil {
		return
	}
	line := servingLine
	if h.record != "" {
		line += " " + h.record
	}
	_, _ = fmt.Fprintln(h.ready, line)
	_ = h.ready.Close()
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, h.proceed)
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	_ = h.proceed.Close()
}
