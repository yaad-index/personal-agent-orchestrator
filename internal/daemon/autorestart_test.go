package daemon

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

type turnReader struct{}

func (turnReader) Format() string { return "test" }
func (turnReader) Read(b []byte) (core.ContextReading, bool) {
	return core.ContextReading{TurnEnded: string(b) == "end"}, true
}

func TestRestartRequiresFinalTurnEndAfterInput(t *testing.T) {
	path := t.TempDir() + "/record"
	for _, s := range []string{"end\nstart\n", "end\npartial", "end", "end\ncall\n"} {
		require.NoError(t, os.WriteFile(path, []byte(s), 0600))
		require.False(t, endedTurn(path, turnReader{}, time.Time{}))
	}
	require.NoError(t, os.WriteFile(path, []byte("start\nend\n"), 0600))
	require.True(t, endedTurn(path, turnReader{}, time.Time{}))
	require.False(t, endedTurn(path, turnReader{}, time.Now().Add(time.Hour)))
}

func TestAutomaticResume(t *testing.T) {
	reg := registry.New()
	p := core.Profile{Name: "agent"}
	require.NoError(t, reg.Add(p))
	require.NoError(t, reg.Adopt(p.Name))
	reg.MarkStale(p.Name)
	reg.Recovered(p.Name, nil, time.Now())
	probe := &restartProbe{}
	cfg := config.Orchestrator{}
	idle := true
	var notices []string
	gates := gate.NewPending(gate.NotifyFunc(func(context.Context, string) error { return nil }))
	a := autoRestart{execs: &execer{}, life: lifecycle{reg: reg, plane: probe, router: route.New(reg, probe, nil)},
		env:   compactEnv{reg: reg, gates: gates, menus: prompt.NewPending(nil), work: &sync.Map{}},
		tasks: &task.Service{Store: &task.Store{Root: t.TempDir()}},
		orch:  func() config.Orchestrator { return cfg }, tell: func(s string) { notices = append(notices, s) },
		idle: func(context.Context, core.Profile) bool { return idle }}
	waiting := map[string]bool{}
	pass := func() { a.pass(t.Context(), waiting) }
	resume := func(core.Profile) (string, error) { return "conversation", nil }
	a.life.session = resume
	pass()
	cfg.AutoRestart = config.AutoRestart{Enabled: true, Agents: map[string]bool{"agent": false}}
	pass()
	require.Empty(t, notices)
	cfg.AutoRestart.Enabled = false
	cfg.AutoRestart.Agents["agent"] = true
	a.life.session = nil
	pass()
	require.True(t, reg.Stale("agent"))
	a.life.session = resume
	idle = false
	pass()
	idle = true
	reg.CallStarted("agent", "call")
	pass()
	reg.CallEnded("agent", "call")
	cmd := a.execs.commandLock("agent")
	cmd.RLock()
	pass()
	cmd.RUnlock()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _, _ = gates.Ask(ctx, gate.Request{Agent: "agent", Tool: "tool"}, "{}") }()
	require.Eventually(t, func() bool { return gates.Waiting() == 1 }, time.Second, time.Millisecond)
	pass()
	cancel()
	require.Eventually(t, func() bool { return gates.Waiting() == 0 }, time.Second, time.Millisecond)
	id, err := task.NewID(time.Now())
	require.NoError(t, err)
	tk := task.Task{Tags: []string{"team"}, ID: id, Title: "test", Description: "test", Done: "test", Owner: "operator", Assignee: "agent"}
	for _, status := range []task.Status{task.Assigned, task.Running, task.Blocked, task.Paused, task.Done} {
		tk.Status = status
		require.NoError(t, a.tasks.Store.Put(task.FolderOpen, tk))
		if status != task.Done {
			pass()
		}
	}
	require.Empty(t, probe.events)
	require.Len(t, notices, 1)
	pass()
	pass()
	require.Equal(t, []string{"kill agent", "launch agent"}, probe.events)
	require.Equal(t, "conversation", probe.launched.ResumeID)
	require.Len(t, notices, 2)
}
