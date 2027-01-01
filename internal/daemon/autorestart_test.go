package daemon

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/claudecode"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/codex"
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
	p := core.Profile{Name: "agent", TemplateName: "writer"}
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{Profile: "writer"}))
	require.NoError(t, reg.Adopt(p.Name))
	reg.MarkStale(p.Name)
	reg.Recovered(p.Name, nil, time.Now())
	probe := &restartProbe{}
	cfg := config.Orchestrator{}
	idle := true
	var notices []string
	announced := make(chan struct{})
	gates := gate.NewPending(gate.NotifyFunc(func(context.Context, string) error {
		close(announced)
		return nil
	}))
	a := autoRestart{execs: &execer{}, life: lifecycle{reg: reg, plane: probe, router: route.New(reg, probe, nil)},
		env:   compactEnv{reg: reg, gates: gates, menus: prompt.NewPending(nil), work: &sync.Map{}},
		tasks: &task.Service{Store: &task.Store{Root: t.TempDir()}},
		orch:  func() config.Orchestrator { return cfg }, tell: func(_, s string) { notices = append(notices, s) },
		idle: func(context.Context, core.Profile) bool { return idle }}
	waiting := map[string]time.Time{}
	pass := func() { a.pass(t.Context(), waiting) }
	resume := func(core.Profile) (string, error) { return "conversation", nil }
	a.life.session = resume
	pass()
	cfg.AutoRestart = config.AutoRestart{Enabled: true, Profiles: map[string]bool{"writer": false}}
	pass()
	require.Empty(t, notices)
	cfg.AutoRestart.Enabled = false
	cfg.AutoRestart.Profiles["writer"] = true
	a.life.session = nil
	pass()
	require.True(t, reg.Stale("agent"))
	require.Empty(t, notices)
	waiting["agent"] = time.Now().Add(-time.Second)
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
	settled := make(chan struct{})
	go func() {
		defer close(settled)
		_, _ = gates.Ask(ctx, gate.Request{Agent: "agent", Tool: "tool"}, "{}")
	}()
	// Ask increments Waiting before publishing the question to List, which
	// GateAsked reads. Announcement happens after publication.
	<-announced
	require.Equal(t, 1, gates.Waiting())
	pass()
	cancel()
	<-settled
	require.Zero(t, gates.Waiting())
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

// A task's one-off is never resumed automatically: it has end only (ADR-0121
// point 3), whatever its profile's switch says.
func TestAutomaticResumeSkipsAOneOff(t *testing.T) {
	reg := registry.New()
	p := core.Profile{Name: "task-1", TemplateName: "writer"}
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{Profile: "writer", OneOff: true}))
	require.NoError(t, reg.Adopt(p.Name))
	reg.MarkStale(p.Name)
	reg.Recovered(p.Name, nil, time.Now())
	probe := &restartProbe{}
	cfg := config.Orchestrator{AutoRestart: config.AutoRestart{Enabled: true, Profiles: map[string]bool{"writer": true}}}
	var notices []string
	gates := gate.NewPending(gate.NotifyFunc(func(context.Context, string) error { return nil }))
	a := autoRestart{execs: &execer{}, life: lifecycle{reg: reg, plane: probe, router: route.New(reg, probe, nil)},
		env:   compactEnv{reg: reg, gates: gates, menus: prompt.NewPending(nil), work: &sync.Map{}},
		tasks: &task.Service{Store: &task.Store{Root: t.TempDir()}},
		orch:  func() config.Orchestrator { return cfg }, tell: func(_, s string) { notices = append(notices, s) },
		idle: func(context.Context, core.Profile) bool { return true }}
	a.life.session = func(core.Profile) (string, error) { return "conversation", nil }
	waiting := map[string]time.Time{p.Name: time.Now().Add(-time.Second)}
	for range 3 {
		a.pass(t.Context(), waiting)
	}
	assert.Empty(t, probe.events)
	assert.Empty(t, notices)
}

func TestRestartTranscriptTail(t *testing.T) {
	path := t.TempDir() + "/record"
	check := func(reader core.ContextReader, body string, want bool) {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte(body), 0600))
		require.Equal(t, want, endedTurn(path, reader, time.Time{}))
	}
	const end = `{"type":"assistant","message":{"stop_reason":"end_turn","usage":{"input_tokens":42}}}
`
	const tail = `{"type":"system","subtype":"turn_duration","durationMs":100}
{"type":"system","subtype":"stop_hook_summary","hookCount":1,"preventedContinuation":false,"hasBlockingError":false}
{"type":"attachment","attachment":{"type":"hook_success","hookEvent":"Stop"}}
`
	reader := claudecode.ContextReader{}
	check(reader, end+tail, true)
	check(reader, tail, false)
	const blocked = `{"type":"system","subtype":"stop_hook_summary","preventedContinuation":false,"hasBlockingError":true}`
	for _, suffix := range []string{
		`{"type":"file-history-snapshot"}`,
		`{"type":"attachment","attachment":{"type":"queued_command"}}`,
		`{"type":"attachment","attachment":{"type":"hook_success","hookEvent":"PreToolUse"}}`,
		`{"type":"stop_hook_summary","preventedContinuation":true,"hasBlockingError":false}`,
		`{"type":"system","subtype":"stop_hook_summary"}`,
		blocked,
		blocked + "\n" + `{"type":"attachment","attachment":{"type":"hook_blocking_error"}}`,
	} {
		check(reader, end+suffix+"\n", false)
	}
	for _, line := range []string{`{"type":"user","message":{"content":[{"type":"tool_result"}]}}`, `{"type":"user"}`, `{"type":"unknown"}`, `{"type":"system","subtype":"unknown"}`, `{"type":"assistant","message":{"stop_reason":"tool_use","usage":{"input_tokens":1}}}`, `{`, strings.Repeat(" ", 1<<20) + `{"type":"attachment"}`} {
		check(reader, end+line+"\n"+tail, false)
	}
	const complete = `{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn"}}
`
	check(codex.Reader{}, complete, true)
	check(codex.Reader{}, complete+`{"type":"event_msg","payload":{"type":"task_started"}}
`, false)
}
