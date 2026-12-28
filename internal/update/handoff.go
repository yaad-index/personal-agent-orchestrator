package update

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
)

// HandoffEnv names the variable a build started by a Supervisor finds its
// handoff in: the descriptors it says it serves on and waits on before it
// reports the update.
const HandoffEnv = "PAO_UPDATE_HANDOFF"

// handoffFDs are the descriptors a Supervisor hands a build: the first to say
// it serves (and where it keeps an update it hands back), the second closed
// once the update's outcome is recorded.
const handoffFDs = "3,4"

// Handoff is the side of a supervised start the started build holds. A nil
// Handoff is a start no Supervisor made, and Serving does nothing.
type Handoff struct {
	ready, proceed *os.File
	record         string
}

// servingLine starts what a build says on the first descriptor once it
// serves; the rest, when given, is the path of its update record.
const servingLine = "serving"

// UpdateAt names record as where this build keeps an update it hands back
// to its Supervisor, which Serving passes on: the build's own state
// directory, which may not be the one the supervisor started with.
func (h *Handoff) UpdateAt(record string) {
	if h != nil {
		h.record = record
	}
}

// TakeHandoff takes the handoff a Supervisor gave this process, nil when none
// did, and returns env without it, so a build that starts itself again later
// does not take it a second time.
func TakeHandoff(env []string) (*Handoff, []string) {
	var h *Handoff
	kept := make([]string, 0, len(env))
	for _, kv := range env {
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
