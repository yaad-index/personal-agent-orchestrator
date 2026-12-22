//go:build contract

package codex

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/compact"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
)

type compactTrial struct {
	triggers, continued atomic.Int32
}

func (c *compactTrial) respond(t *testing.T, w http.ResponseWriter, r *http.Request) bool {
	body := modelRequest(t, r)
	if strings.Contains(body, "continue-work") {
		if !strings.Contains(body, "pao-checkpoint-662") {
			t.Error("continued without the compacted context")
		}
		c.continued.Add(1)
	}
	// The custom API provider uses a local summary request. Native
	// subscription requests use the Responses compaction item.
	if strings.Contains(body, "CONTEXT CHECKPOINT COMPACTION") {
		c.triggers.Add(1)
		writeFixtureReply(w, "pao-checkpoint-662")
		return true
	}
	if !strings.Contains(body, `"type":"compaction_trigger"`) {
		return false
	}
	c.triggers.Add(1)
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprint(w, `event: response.created
data: {"type":"response.created","response":{"id":"resp_compact"}}

event: response.output_item.done
data: {"type":"response.output_item.done","item":{"type":"compaction","encrypted_content":"pao-checkpoint-662"}}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_compact","object":"response","status":"completed"}}

`)

	return true
}

// Use the same terminal and delivery hold as the daemon. Queue a normal
// message during Send so that only release can deliver it.
type compactTrialEnv struct {
	*control.Plane
	gauge   compact.Gauge
	profile core.Profile
}

func (e *compactTrialEnv) Usage(agent string) (compact.Usage, bool) { return e.gauge.Latest(agent) }
func (*compactTrialEnv) Quiet(string) bool                          { return false }
func (*compactTrialEnv) GateAsked(string) bool                      { return false }
func (*compactTrialEnv) MenuAsked(string) bool                      { return false }
func (*compactTrialEnv) Blocked(context.Context, string) bool       { return false }
func (*compactTrialEnv) Notice(context.Context, string, string) error {
	return fmt.Errorf("unexpected prep")
}
func (e *compactTrialEnv) Send(ctx context.Context, agent, command string) error {
	if err := e.Type(ctx, agent, command); err != nil {
		return err
	}
	return e.Deliver(ctx, e.profile, core.Message{Text: "continue-work"})
}

func (c *compactTrial) run(t *testing.T, ctx context.Context, p core.Profile, plane *control.Plane) {
	t.Helper()
	// The tiny fixture window makes both the first 45 tokens and the
	// CLI's post-compaction estimate exceed the threshold.
	p.Compact = core.CompactHowTo{Reader: Name, Window: 50, Command: "/compact"}
	p.CompactPolicy = core.CompactPolicy{OK: 50, Must: 80}
	env := &compactTrialEnv{Plane: plane, profile: p}
	watcher, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	tapped := compact.Tap(Reader{}, Reader{}, func(r core.ContextReading) { env.gauge.Record(p.Name, p.Compact.Window, r) })
	follower := mirror.Mirror{Reader: tapped, Poll: 20 * time.Millisecond}
	go func() {
		defer close(done)
		_ = follower.Follow(watcher, p.Transcript.Path, mirror.FromStart, func(core.Entry) {})
	}()
	defer func() { stop(); <-done }()
	var record compact.Record
	policy := compact.Compactor{Env: env, Every: 250 * time.Millisecond, CompactTimeout: 5 * time.Second, Log: func(r compact.Record) { record = r; stop() }}
	policy.Watch(watcher, p)
	require.True(t, record.Done)
	require.Equal(t, compact.Due, record.Trigger)
	require.Equal(t, 90.0, record.Before)
	require.Eventually(t, func() bool {
		entries, err := mirror.Replay(p.Transcript.Path, Reader{})
		return err == nil && len(entries) == 4 && entries[0].Text == "ping" && entries[1].Text == "pong" && entries[2].Text == "continue-work" && entries[3].Text == "pong"
	}, 5*time.Second, 50*time.Millisecond)
	require.Equal(t, int32(1), c.triggers.Load())
	require.Equal(t, int32(1), c.continued.Load())
}
