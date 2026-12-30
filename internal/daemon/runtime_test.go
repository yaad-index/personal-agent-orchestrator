package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"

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
		nb: newNodeBackends(backend.Table{"test": injectedBackend{}}),
		Plane: control.New(probe, control.WithCommand(func(p core.Profile) (string, []string, error) {
			return "start " + p.Backend, nil, nil
		})),
		sessions: func(context.Context) ([]string, error) { return []string{"a"}, nil },
		output:   probe,
		skills:   func(_ context.Context, p core.Profile) { probe.events = append(probe.events, "skills "+p.Name) },
	}
	p := core.Profile{Name: "a", Backend: "test", Workdir: "/work/a", Startup: core.Startup{ReadyPattern: "ready", ReadyTimeout: time.Second}}
	p.Transcript.Format = "claude-code"
	require.ErrorContains(t, rt.Launch(ctx, p), "unknown transcript format")
	require.Empty(t, probe.events)
	p.Transcript.Format = "custom"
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
		temps:    fakeRecords{p.Name: p},
	}.adopt(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, found.adopted)
	require.Equal(t, []string{"follow a"}, probe.events)
	require.NoError(t, rt.Kill(ctx, p))
	rt.Output().Stop(p.Name)
	require.True(t, rt.Gone(ctx, p.Name))
	require.Equal(t, []string{"follow a", "kill a", "detach a"}, probe.events)
}

type injectedBackend struct{ backend.Adapter }

func (injectedBackend) TranscriptFormat() string { return "custom" }
func (injectedBackend) TranscriptReader() core.TranscriptReader {
	return compiledBackends().formats["claude-code"]
}
func (injectedBackend) TranscriptDir(string, core.Profile) string { return "/custom" }
func (injectedBackend) KeptDirs() []string                        { return []string{".custom"} }

func TestInjectedBackendPolicies(t *testing.T) {
	nb := newNodeBackends(backend.Table{"test": injectedBackend{}})
	dir, ok := nb.locate("custom", core.Profile{})
	require.True(t, ok)
	require.Equal(t, "/custom", dir)
	require.Equal(t, []string{".custom"}, nb.keptDirs)
	p := core.Profile{Name: "test", Workdir: workdirWith(t, map[string]string{".custom/a.md": "hidden", "a.md": "visible"})}
	require.Equal(t, []core.Action{{Label: "📎 a.md", Command: "/pao file test a.md"}}, nb.fileActions(p, "[hidden](.custom/a.md) [visible](a.md)"))
	require.NotContains(t, compiledBackends().formats, "custom")
	require.Empty(t, newNodeBackends(backend.Table{}).Drivers())
}
