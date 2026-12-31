package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// fakeRuns is one run, and the tags its owner no longer holds.
type fakeRuns struct {
	run    task.Task
	has    bool
	lost   string
	lookup int
}

func (f *fakeRuns) RunOf(agent string) (task.Task, bool) {
	f.lookup++
	if !f.has || f.run.Assignee != agent {
		return task.Task{}, false
	}
	return f.run, true
}

func (f *fakeRuns) Unauthorized(task.Task) (string, bool) { return f.lost, f.lost != "" }

type pauses []string

func (p *pauses) pause(_ context.Context, id, tag string) { *p = append(*p, id+" "+tag) }

func haRun() task.Task {
	return task.Task{ID: "t-1", Owner: "operator", Tags: []string{"ha"}, Assignee: "writer-a", OneOff: true, Status: task.Running,
		Attachments: task.Attachments{Tools: []string{"Write", "pao.create_task", "mcp__other__tool"}}}
}

var haTools = []upstream.Tool{
	{Name: "ha__HassTurnOn", Tags: []string{"ha"}},
	{Name: "mail__send", Tags: []string{"mail"}},
}

func TestAnOperatorsOptedInRunCoversItsOwnScopeAlone(t *testing.T) {
	var p pauses
	s := newStanding(&fakeRuns{run: haRun(), has: true}, p.pause, []string{"ha"}, haTools)
	for tool, want := range map[string]gate.Coverage{
		"pao.ha__HassTurnOn": gate.Covered,    // a proxied tool its tag grants
		"pao.mail__send":     gate.NotCovered, // a proxied tool another tag grants
		"Write":              gate.Covered,    // a backend tool it declares
		"Edit":               gate.NotCovered, // one it does not
		"Bash":               gate.NotCovered, // the shell, never
		"pao.create_task":    gate.NotCovered, // pao's own action, declared or not
		"mcp__other__tool":   gate.NotCovered, // another server's tool, declared or not
	} {
		got, why := s.Covers(context.Background(), "writer-a", tool)
		assert.Equal(t, want, got, tool)
		if want == gate.Covered {
			assert.Equal(t, "in the scope of task t-1", why, tool)
		}
	}
	got, _ := s.Covers(context.Background(), "someone-else", "Write")
	assert.Equal(t, gate.NotCovered, got, "another agent's call is not the run's")
	assert.Empty(t, p)
}

// TestARunOfATaskSomeoneElseWroteIntoIsNotCovered pins ADR-0072 point 6: a
// task the operator has not accepted since another commented on or edited it
// runs under the gate, whichever run it is.
func TestARunOfATaskSomeoneElseWroteIntoIsNotCovered(t *testing.T) {
	run := haRun()
	run.Unaccepted = true
	var p pauses
	s := newStanding(&fakeRuns{run: run, has: true}, p.pause, []string{"ha"}, haTools)
	for _, tool := range []string{"pao.ha__HassTurnOn", "Write"} {
		got, _ := s.Covers(context.Background(), "writer-a", tool)
		assert.Equal(t, gate.NotCovered, got, tool)
	}
	run.Unaccepted = false
	s = newStanding(&fakeRuns{run: run, has: true}, p.pause, []string{"ha"}, haTools)
	got, _ := s.Covers(context.Background(), "writer-a", "Write")
	assert.Equal(t, gate.Covered, got, "accepted, it is covered again")
}

func TestTheShellIsNeverInScopeDeclaredOrImplied(t *testing.T) {
	run := haRun()
	run.Attachments = task.Attachments{Tools: []string{"Bash", "Write"}, Scripts: []string{"sweep.sh"}}
	var p pauses
	s := newStanding(&fakeRuns{run: run, has: true}, p.pause, []string{"ha"}, haTools)
	got, _ := s.Covers(context.Background(), "writer-a", "Bash")
	assert.Equal(t, gate.NotCovered, got, "a command runs through a grant, so the shell call goes to the gate")
	got, _ = s.Covers(context.Background(), "writer-a", "Write")
	assert.Equal(t, gate.Covered, got, "the other declared tools still are")
}

func TestOnlyAnOperatorsRunWhoseEveryTagIsOptedInIsCovered(t *testing.T) {
	agentOwned := haRun()
	agentOwned.Owner = "agent:boss"
	wider := haRun()
	wider.Tags = []string{"ha", "mail"}
	watched := haRun()
	watched.StillAsk = true
	for name, c := range map[string]struct {
		runs       *fakeRuns
		unattended []string
	}{
		"agent-owned":      {&fakeRuns{run: agentOwned, has: true}, []string{"ha"}},
		"still asks":       {&fakeRuns{run: watched, has: true}, []string{"ha"}},
		"a tag not opted":  {&fakeRuns{run: wider, has: true}, []string{"ha"}},
		"no run":           {&fakeRuns{}, []string{"ha"}},
		"nothing opted in": {&fakeRuns{run: haRun(), has: true}, nil},
	} {
		var p pauses
		s := newStanding(c.runs, p.pause, c.unattended, haTools)
		got, _ := s.Covers(context.Background(), "writer-a", "pao.ha__HassTurnOn")
		assert.Equal(t, gate.NotCovered, got, name)
		assert.Empty(t, p, name)
	}
}

func TestWithNothingOptedInNoRunIsLookedUp(t *testing.T) {
	runs := &fakeRuns{run: haRun(), has: true}
	var p pauses
	s := newStanding(runs, p.pause, nil, haTools)
	_, _ = s.Covers(context.Background(), "writer-a", "Write")
	assert.Zero(t, runs.lookup, "the gate's every call is not a scan of the tasks")
}

func TestALostTagRefusesTheCallAndPausesTheRun(t *testing.T) {
	var p pauses
	s := newStanding(&fakeRuns{run: haRun(), has: true, lost: "ha"}, p.pause, []string{"ha"}, haTools)
	got, why := s.Covers(context.Background(), "writer-a", "Edit")
	assert.Equal(t, gate.Refused, got, "refused even for a call outside its scope: the run is over")
	assert.Equal(t, `task t-1 is paused: its owner operator no longer holds tag "ha"`, why)
	require.Equal(t, pauses{"t-1 ha"}, p)
}

// askCount answers every question no, counting them.
type askCount struct{ n int }

func (a *askCount) Ask(context.Context, gate.Request, string) (gate.Answer, error) {
	a.n++
	return gate.Answer{Reason: "no one is here"}, nil
}

// TestARunsCallIsUnaskedAndStaysSoWhenTheOperatorLosesAGrant pins ADR-0068
// point 4 against ADR-0062 point 4: the operator holds every tag, so taking a
// grant from it does not stop its run. A lost tag still stops a run
// (TestALostTagRefusesTheCallAndPausesTheRun, through a fake).
func TestARunsCallIsUnaskedAndStaysSoWhenTheOperatorLosesAGrant(t *testing.T) {
	ctx := context.Background()
	gs := grantsOf{"operator": {{Subject: access.Operator, Kind: access.ResourceAgent, Tag: "ha"}}}
	svc := &task.Service{Store: &task.Store{Root: t.TempDir()}, Auth: access.Matrix{Grants: gs}}
	tk, err := svc.Create(ctx, access.Operator, task.New{Profile: "writer", Title: "Lights", Description: "Turn the lights off at night.", Done: "They are off.", Tags: []string{"ha"}})
	require.NoError(t, err)
	tk.Status, tk.Assignee, tk.OneOff = task.Running, "writer-a", true // as dispatch leaves a one-off's run
	require.NoError(t, svc.Store.Put(task.FolderOpen, tk))
	d := task.NewDispatcher(svc, nil, nil)
	pol, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy.json"))
	require.NoError(t, err)
	asker := &askCount{}
	g := &gate.Gate{Policy: pol, Asker: asker, AskTimeout: time.Second, Standing: newStanding(svc, d.PauseRun, []string{"ha"}, haTools)}
	call := gate.Request{Agent: "writer-a", Tool: "pao.ha__HassTurnOn", Input: json.RawMessage(`{"name":"kitchen"}`)}

	dec := g.Decide(ctx, call)
	assert.True(t, dec.Allow)
	assert.Equal(t, "standing", dec.Via)
	assert.Zero(t, asker.n, "no one is asked")

	gs["operator"] = nil
	dec = g.Decide(ctx, call)
	assert.True(t, dec.Allow)
	assert.Equal(t, "standing", dec.Via)
	assert.Zero(t, asker.n)
	got, _, err := svc.Store.Get(tk.ID)
	require.NoError(t, err)
	assert.Equal(t, task.Running, got.Status, "the run goes on")
}

func TestTheNodeRunsAnOptedInRunsDeclaredCallUnasked(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(goodProfileYAML("fake"), "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.UnattendedTags = []string{"ha"}
		require.NoError(t, os.MkdirAll(cfg.Orchestrator.StateDir, 0o700))
		gs, err := grants.Open(filepath.Join(cfg.Orchestrator.StateDir, grantsFile))
		require.NoError(t, err)
		_, err = gs.Add(access.Grant{Subject: access.Operator, Kind: access.ResourceAgent, Tag: "ha"})
		require.NoError(t, err)
	})
	// The run's agent is up, so its hook holds a token.
	_, err := n.client.Spawn(context.Background(), "fake", "writer-a", "")
	require.NoError(t, err)
	run := task.Task{ID: "t-20261128-120000-000001", Title: "Lights", Description: "Turn the lights off.", Done: "They are off.",
		Tags: []string{"ha"}, Owner: "operator", Grantor: "operator", Status: task.Running, Assignee: "writer-a", OneOff: true,
		Attachments: task.Attachments{Tools: []string{"Write"}}, Created: time.Now(), Updated: time.Now()}
	require.NoError(t, (&task.Store{Root: filepath.Join(n.stateDir, "tasks")}).Put(task.FolderOpen, run))
	d, err := gate.Ask(context.Background(), n.gateSock, gate.Call{Token: n.agentToken("writer-a"), Tool: "Write", Input: json.RawMessage(`{"file_path":"/tmp/x"}`)})
	require.NoError(t, err)
	assert.True(t, d.Allow, d.Reason)
	assert.Equal(t, "standing", d.Via)
}

func TestAnOperatorsRunCarryingATagWithAnExecBlockIsCoveredForTheExecTool(t *testing.T) {
	run := haRun()
	run.Tags = []string{"lab"}
	o := config.Orchestrator{UnattendedTags: []string{"lab", "ha"}, Tags: map[string]config.Bundle{
		"lab":  {Exec: &action.Scope{Hosts: []string{"deploy@web1"}}},
		"prod": {Exec: &action.Scope{Hosts: []string{"deploy@db1"}}},
		"ha":   {},
	}}
	var p pauses
	s := standingFor(o, &fakeRuns{run: run, has: true}, p.pause)
	got, _ := s.Covers(context.Background(), "writer-a", action.ExecAction)
	assert.Equal(t, gate.Covered, got, "the tool's use; what it runs, and where, is still the carried tags' to admit")
	run.Tags = []string{"ha"}
	s = standingFor(o, &fakeRuns{run: run, has: true}, p.pause)
	got, _ = s.Covers(context.Background(), "writer-a", action.ExecAction)
	assert.Equal(t, gate.NotCovered, got, "a run whose tags carry no exec block")
}

func TestAgentGrantorDoesNotBorrowStandingOperatorAccess(t *testing.T) {
	run := haRun()
	run.Grantor = "agent:bee"
	var p pauses
	s := newStanding(&fakeRuns{run: run, has: true}, p.pause, []string{"ha"}, haTools)
	got, _ := s.Covers(t.Context(), "writer-a", "Write")
	require.Equal(t, gate.NotCovered, got)
}
