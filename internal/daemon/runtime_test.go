package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
)

// runtimeProbe observes both sides of the session without a live CLI.
type runtimeProbe struct {
	paneTerm
	events []string
	live   bool
}

func (r *runtimeProbe) Follow(p core.Profile)                            { r.events = append(r.events, "follow "+p.Name) }
func (r *runtimeProbe) Stop(name string)                                 { r.events = append(r.events, "detach "+name) }
func (r *runtimeProbe) HasSession(context.Context, string) (bool, error) { return r.live, nil }
func (r *runtimeProbe) NewSession(_ context.Context, name, dir, cmd string, env []string) error {
	r.events = append(r.events, cmd+" "+name)
	r.live = true
	return nil
}
func (r *runtimeProbe) KillSession(_ context.Context, name string) error {
	r.events = append(r.events, "kill "+name)
	r.live = false
	return nil
}
func (r *runtimeProbe) Paste(_ context.Context, name, text string) error {
	r.events = append(r.events, name+" "+text)
	return nil
}

func TestRuntimeLaunchAndAdoption(t *testing.T) {
	ctx := t.Context()
	probe := &runtimeProbe{paneTerm: paneTerm{pane: "ready"}}
	var rt core.AgentRuntime = &nodeRuntime{
		Plane: control.New(probe, control.WithCommand(func(p core.Profile) (string, []string, error) {
			return "start " + p.Backend, nil, nil
		})),
		sessions: func(context.Context) ([]string, error) { return []string{"a"}, nil },
		output:   probe,
		skills:   func(_ context.Context, p core.Profile) { probe.events = append(probe.events, "skills "+p.Name) },
	}
	p := core.Profile{Name: "a", Backend: "test", Startup: core.Startup{ReadyPattern: "ready", ReadyTimeout: time.Second}}
	p.Transcript.Format = "missing"
	require.ErrorContains(t, rt.Launch(ctx, p), "unknown transcript format")
	require.Empty(t, probe.events)
	p.Transcript.Format = "claude-code"
	require.NoError(t, rt.Launch(ctx, p))
	require.True(t, rt.Alive(ctx, p.Name))
	require.Equal(t, []string{"follow a", "skills a", "start test a"}, probe.events)

	probe.events = nil
	release := rt.Hold(p.Name)
	require.NoError(t, rt.Deliver(ctx, p, core.Message{Text: "task"}))
	require.NoError(t, rt.Type(ctx, p.Name, "/compact"))
	release()
	require.Equal(t, []string{"a /compact", "a task"}, probe.events)

	rt.Output().Stop(p.Name)
	require.True(t, rt.Alive(ctx, p.Name))
	probe.events = nil
	found, err := adopter{
		sessions: rt.Sessions,
		follow:   rt.Output(),
		files:    egress.AgentTokenFiles{Dir: t.TempDir()},
		running:  func(string) error { return nil },
	}.adopt(ctx, []core.Profile{p})
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, found.adopted)
	require.Equal(t, []string{"follow a"}, probe.events)
	require.NoError(t, rt.Kill(ctx, p))
	rt.Output().Stop(p.Name)
	require.True(t, rt.Gone(ctx, p.Name))
	require.Equal(t, []string{"follow a", "kill a", "detach a"}, probe.events)
}
