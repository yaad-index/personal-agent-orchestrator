package trigger

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
)

// fakeGate answers every question with d, and keeps what it was asked; during,
// when set, runs while the question is open.
type fakeGate struct {
	d      gate.Decision
	asked  []gate.Request
	during func()
}

func (g *fakeGate) Decide(_ context.Context, req gate.Request) gate.Decision {
	g.asked = append(g.asked, req)
	if g.during != nil {
		g.during()
	}
	return g.d
}

func (g *fakeGate) input(t *testing.T, i int) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(g.asked[i].Input, &m))
	return m
}

var (
	answered = gate.Decision{Allow: true, Via: "operator", Reason: "approved by the operator"}
	byRule   = gate.Decision{Allow: true, Via: "rule", Reason: "allowed by policy"}
	clerk    = access.Subject{Kind: access.KindAgent, Name: "clerk"}
)

func adminEngine(t *testing.T, d gate.Decision) (*Engine, *fakeTasks, *fakeGate, *[]string) {
	t.Helper()
	e, ft, _, warned := engine(t)
	ft.admins = []string{"clerk"}
	ft.admin = []string{"task-admin"}
	g := &fakeGate{d: d}
	e.Gate = g
	return e, ft, g, warned
}

func TestATaskAdminAgentSetsTheOperatorsTriggerAndTheOperatorsAnswerAcceptsIt(t *testing.T) {
	e, _, g, warned := adminEngine(t, answered)
	asked := report("sweep", Signal{Kind: SignalManual})
	// what pao sets is not the agent's to write
	asked.Owner, asked.State, asked.KeyHash, asked.Maker, asked.Unaccepted = "agent:clerk", Paused, "abc", "agent:other", false
	got, err := e.SetForOperator(context.Background(), clerk, asked)
	require.NoError(t, err)
	assert.Equal(t, "operator", got.Owner, "the operator's, though the agent need not hold its tags")
	assert.Equal(t, "agent:clerk", got.Maker)
	assert.False(t, got.Unaccepted, "the operator answered for it")
	assert.Equal(t, Active, got.State)
	assert.Empty(t, got.KeyHash)
	require.Len(t, g.asked, 1)
	assert.Equal(t, ActionSetForOperator, g.asked[0].Tool)
	assert.Equal(t, "clerk", g.asked[0].Agent)
	in := g.input(t, 0)
	assert.Equal(t, false, in["replaces"])
	assert.Equal(t, "Write it.", in["task"].(map[string]any)["description"], "the whole task is shown")
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "made by agent:clerk for the operator, approved by the operator")
	assert.Empty(t, *warned, "the operator saw it")

	stored, err := e.Store.Get("sweep")
	require.NoError(t, err)
	assert.Equal(t, got, stored)
}

func TestATriggerARuleAllowedIsUnacceptedAndSoIsEveryTaskItFires(t *testing.T) {
	e, ft, _, warned := adminEngine(t, byRule)
	got, err := e.SetForOperator(context.Background(), clerk, report("sweep", Signal{Kind: SignalManual}))
	require.NoError(t, err)
	assert.True(t, got.Unaccepted)
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "allowed by rule without asking")
	require.Len(t, *warned, 1, "the operator is told of what nobody saw")
	assert.Contains(t, (*warned)[0], "pao triggers accept sweep")
	assert.Contains(t, (*warned)[0], "Write it.")

	made, err := e.Fire(context.Background(), "sweep", FireInput{})
	require.NoError(t, err)
	assert.True(t, made.Unaccepted, "a task is as accepted as its trigger")
	ft.finish(made.ID)

	acc, err := e.Accept("sweep")
	require.NoError(t, err)
	assert.False(t, acc.Unaccepted)
	assert.Equal(t, "agent:clerk", acc.Maker, "accepting keeps who made it")
	made, err = e.Fire(context.Background(), "sweep", FireInput{})
	require.NoError(t, err)
	assert.False(t, made.Unaccepted)

	_, err = e.Accept("sweep")
	assert.ErrorIs(t, err, ErrInvalid, "nothing left to accept")
}

func TestTheOperatorSettingATriggerWholeAcceptsIt(t *testing.T) {
	e, _, _, _ := adminEngine(t, byRule)
	_, err := e.SetForOperator(context.Background(), clerk, report("sweep", Signal{Kind: SignalManual}))
	require.NoError(t, err)
	got, _, err := e.Set(access.Operator, report("sweep", Signal{Kind: SignalManual}))
	require.NoError(t, err)
	assert.False(t, got.Unaccepted)
	assert.Empty(t, got.Maker)

	asked := report("other", Signal{Kind: SignalManual})
	asked.Maker, asked.Unaccepted = "agent:clerk", true
	got, _, err = e.Set(access.Operator, asked)
	require.NoError(t, err)
	assert.False(t, got.Unaccepted, "the operator's request cannot mark its own trigger unaccepted")
	assert.Empty(t, got.Maker)
}

func TestWhatIsNotTheAgentsToSetIsRefusedBeforeTheGate(t *testing.T) {
	e, ft, g, _ := adminEngine(t, answered)
	ft.held["operator"] = []string{"reports", "task-admin"}
	_, _, err := e.Set(access.Operator, report("hook", Signal{Kind: SignalCall}))
	require.NoError(t, err)
	key, err := e.RotateKey("hook")
	require.NoError(t, err)
	require.NotEmpty(t, key)
	agents := report("theirs", Signal{Kind: SignalManual})
	agents.Owner, agents.State = "agent:clerk", Active
	require.NoError(t, e.Store.Put(agents))

	for name, c := range map[string]struct {
		who  access.Subject
		tr   func() Trigger
		want error
	}{
		"not a task-admin agent": {access.Subject{Kind: access.KindAgent, Name: "other"}, func() Trigger { return report("sweep", Signal{Kind: SignalManual}) }, ErrForbidden},
		"the operator":           {access.Operator, func() Trigger { return report("sweep", Signal{Kind: SignalManual}) }, ErrForbidden},
		"a call trigger":         {clerk, func() Trigger { return report("sweep", Signal{Kind: SignalCall}) }, ErrInvalid},
		"replacing a call trigger": {clerk, func() Trigger {
			return report("hook", Signal{Kind: SignalTime, Every: "1h"})
		}, ErrForbidden},
		"replacing a trigger not the operator's": {clerk, func() Trigger { return report("theirs", Signal{Kind: SignalManual}) }, ErrForbidden},
		"a secret": {clerk, func() Trigger {
			tr := report("sweep", Signal{Kind: SignalManual})
			tr.Task.Attachments.Secret = "bank"
			return tr
		}, ErrInvalid},
		"a task-admin tag": {clerk, func() Trigger {
			tr := report("sweep", Signal{Kind: SignalManual})
			tr.Task.Tags = []string{"reports", "task-admin"}
			return tr
		}, ErrInvalid},
		"a tag the operator does not hold": {clerk, func() Trigger {
			tr := report("sweep", Signal{Kind: SignalManual})
			tr.Task.Tags = []string{"payroll"}
			return tr
		}, ErrForbidden},
		"not whole": {clerk, func() Trigger {
			tr := report("sweep", Signal{Kind: SignalManual})
			tr.Task.Done = ""
			return tr
		}, ErrInvalid},
	} {
		_, err := e.SetForOperator(context.Background(), c.who, c.tr())
		assert.ErrorIs(t, err, c.want, name)
	}
	assert.Empty(t, g.asked, "none reached the gate")
	hook, err := e.Store.Get("hook")
	require.NoError(t, err)
	assert.Equal(t, SignalCall, hook.Signal.Kind, "the call trigger and its key stand")
	assert.NotEmpty(t, hook.KeyHash)
	_, err = e.Store.Get("sweep")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestAReplaceShowsEachChangedPartWithItsEarlierValueAndTheLogKeepsIt(t *testing.T) {
	e, _, g, _ := adminEngine(t, answered)
	_, _, err := e.Set(access.Operator, report("weekly", Signal{Kind: SignalTime, Every: "1h"}))
	require.NoError(t, err)
	pause(t, e, "weekly")

	next := report("weekly", Signal{Kind: SignalTime, Weekly: "Sun 03:00"})
	next.Task.Description = "Write it short."
	got, err := e.SetForOperator(context.Background(), clerk, next)
	require.NoError(t, err)
	in := g.input(t, 0)
	assert.Equal(t, true, in["replaces"])
	changes := in["changes"].(map[string]any)
	assert.ElementsMatch(t, []string{"signal", "description"}, keys(changes), "only what changes")
	assert.Equal(t, "Write it.", changes["description"].(map[string]any)["was"])
	assert.Equal(t, "Write it short.", changes["description"].(map[string]any)["now"])
	assert.Equal(t, "1h", changes["signal"].(map[string]any)["was"].(map[string]any)["every"])

	assert.Equal(t, Paused, got.State, "a replace does not resume")
	last := got.Log[len(got.Log)-1].Text
	assert.Contains(t, last, "changed by agent:clerk for the operator, approved by the operator; it was: ")
	assert.Contains(t, last, `"every":"1h"`)
	assert.Contains(t, last, `"description":"Write it."`)
}

func TestAnActTheGateRefusesOrWhoseTriggerChangedWhileAskedDoesNothing(t *testing.T) {
	e, ft, g, _ := adminEngine(t, gate.Decision{Via: "closed", Reason: "no operator answer arrived in time"})
	_, err := e.SetForOperator(context.Background(), clerk, report("sweep", Signal{Kind: SignalManual}))
	assert.ErrorIs(t, err, ErrDenied)
	assert.ErrorContains(t, err, "no operator answer arrived in time")
	_, err = e.Store.Get("sweep")
	assert.ErrorIs(t, err, ErrNotFound)

	g.d = answered
	g.during = func() {
		_, _, err := e.Set(access.Operator, report("sweep", Signal{Kind: SignalTime, Every: "2h"}))
		require.NoError(t, err)
	}
	_, err = e.SetForOperator(context.Background(), clerk, report("sweep", Signal{Kind: SignalManual}))
	assert.ErrorIs(t, err, ErrChanged, "made while asked")
	got, err := e.Store.Get("sweep")
	require.NoError(t, err)
	assert.Equal(t, SignalTime, got.Signal.Kind, "the operator's stands")

	g.during = func() {
		_, _, err := e.Set(access.Operator, report("sweep", Signal{Kind: SignalTime, Every: "3h"}))
		require.NoError(t, err)
	}
	_, err = e.SetForOperator(context.Background(), clerk, report("sweep", Signal{Kind: SignalManual}))
	assert.ErrorIs(t, err, ErrChanged, "replaced while asked: not what the gate was shown")
	got, err = e.Store.Get("sweep")
	require.NoError(t, err)
	assert.Equal(t, "3h", got.Signal.Every, "the operator's stands")

	_, _, err = e.Set(access.Operator, report("now", Signal{Kind: SignalManual}))
	require.NoError(t, err)
	g.during = func() {
		changed := report("now", Signal{Kind: SignalManual})
		changed.Task.Tags = []string{"reports"}
		changed.Task.Title = "Another"
		_, _, err := e.Set(access.Operator, changed)
		require.NoError(t, err)
	}
	_, err = e.FireForOperator(context.Background(), clerk, "now", "")
	assert.ErrorIs(t, err, ErrChanged, "what was approved is not what would fire")
	assert.Empty(t, ft.made)
}

func TestATaskAdminAgentFiresTheOperatorsManualTrigger(t *testing.T) {
	e, ft, g, warned := adminEngine(t, answered)
	_, _, err := e.Set(access.Operator, report("now", Signal{Kind: SignalManual}))
	require.NoError(t, err)
	made, err := e.FireForOperator(context.Background(), clerk, "now", "for March")
	require.NoError(t, err)
	assert.Equal(t, "operator", made.Owner)
	assert.Equal(t, "agent:clerk", made.Maker)
	assert.False(t, made.Unaccepted)
	assert.Contains(t, ft.made[0].Description, "for March")
	require.Len(t, g.asked, 1)
	assert.Equal(t, ActionFireForOperator, g.asked[0].Tool)
	in := g.input(t, 0)
	assert.Equal(t, "now", in["name"])
	assert.Equal(t, "operator", in["owner"])
	assert.Equal(t, "Weekly report", in["title"])
	assert.Equal(t, []any{"reports"}, in["tags"])
	assert.Equal(t, "for March", in["payload"])
	tr, err := e.Store.Get("now")
	require.NoError(t, err)
	assert.Contains(t, tr.Log[len(tr.Log)-1].Text, "fired by a manual signal asked for by agent:clerk, approved by the operator")
	assert.Empty(t, *warned)

	ft.finish(made.ID)
	g.d = byRule
	made, err = e.FireForOperator(context.Background(), clerk, "now", "")
	require.NoError(t, err)
	require.Len(t, *warned, 1, "the operator is told of a firing nobody saw")
	assert.Contains(t, (*warned)[0], made.ID)
	assert.False(t, made.Unaccepted, "as accepted as its trigger, which the operator set")
}

func TestAnAgentFiresOnlyTheOperatorsActiveNonCallTrigger(t *testing.T) {
	e, ft, g, _ := adminEngine(t, answered)
	_, _, err := e.Set(access.Operator, report("weekly", Signal{Kind: SignalTime, Every: "1h"}))
	require.NoError(t, err)
	_, _, err = e.Set(access.Operator, report("scheduledhook", Signal{Kind: SignalCall, Daily: "07:30"}))
	require.NoError(t, err)
	_, _, err = e.Set(access.Operator, report("hook", Signal{Kind: SignalCall}))
	require.NoError(t, err)
	_, _, err = e.Set(access.Operator, report("held", Signal{Kind: SignalManual}))
	require.NoError(t, err)
	pause(t, e, "held")
	agents := report("theirs", Signal{Kind: SignalManual})
	agents.Owner, agents.State = "agent:clerk", Active
	require.NoError(t, e.Store.Put(agents))

	for name, want := range map[string]error{"scheduledhook": ErrInvalid, "hook": ErrInvalid, "held": ErrPaused, "theirs": ErrForbidden, "gone": ErrNotFound} {
		_, err := e.FireForOperator(context.Background(), clerk, name, "")
		assert.ErrorIs(t, err, want, name)
	}
	_, err = e.FireForOperator(context.Background(), access.Subject{Kind: access.KindAgent, Name: "other"}, "weekly", "")
	assert.ErrorIs(t, err, ErrForbidden)
	assert.Empty(t, g.asked)
	assert.Empty(t, ft.made)
}

func TestAnAgentFiresAScheduledTemplateByHand(t *testing.T) {
	e, ft, g, _ := adminEngine(t, answered)
	_, _, err := e.Set(access.Operator, report("weekly", Signal{Kind: SignalTime, Every: "1h"}))
	require.NoError(t, err)
	_, _, err = e.Set(access.Operator, report("daily", Signal{Kind: SignalManual, Daily: "07:30"}))
	require.NoError(t, err)
	for _, name := range []string{"weekly", "daily"} {
		made, err := e.FireForOperator(context.Background(), clerk, name, "")
		require.NoError(t, err, name)
		assert.Equal(t, name, made.Trigger)
	}
	assert.Len(t, g.asked, 2, "each firing still goes to the gate")
	assert.Len(t, ft.made, 2)
}

func keys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func pause(t *testing.T, e *Engine, name string) {
	t.Helper()
	tr, err := e.Store.Get(name)
	require.NoError(t, err)
	tr.State = Paused
	require.NoError(t, e.Store.Put(tr))
}

func TestNodeAdminOperatorTriggers(t *testing.T) {
	e, ft, g, _ := adminEngine(t, answered)
	ft.admins = nil
	tier := config.NodeAdmin
	e.NodeAdmin = &nodeadmin.Service{Gate: g, Carries: func(string) []string { return []string{"ops"} }, TierOf: func(tags []string) config.NodeTier {
		if len(tags) > 0 && tags[0] == "ops" {
			return tier
		}
		return config.NodeNone
	}}
	ctx := context.Background()
	hook := report("hook", Signal{Kind: SignalCall})
	hook.Task.Attachments.Secret = "bank"
	created, err := e.SetForOperator(ctx, clerk, hook)
	require.NoError(t, err)
	require.Empty(t, created.KeyHash)
	require.Equal(t, "bank", created.Task.Attachments.Secret)
	key, err := e.RotateKey("hook")
	require.NoError(t, err)
	tier = config.NodeRoot
	hook.Task.Title = "updated"
	updated, err := e.SetForOperator(ctx, clerk, hook)
	require.NoError(t, err)
	require.Equal(t, hashKey(key), updated.KeyHash)
	require.Len(t, g.asked, 2)
	for _, ask := range g.asked {
		require.Equal(t, "pao.node_admin.set_operator_trigger", ask.Tool)
	}
	made, err := e.FireWithInput(ctx, clerk, "hook", FireInput{Title: "manual run", Target: "one"})
	require.NoError(t, err)
	require.Equal(t, "manual run", made.Title)
	g.asked = nil
	tier = config.NodeAdmin
	tr := report("now", Signal{Kind: SignalManual})
	_, err = e.SetForOperator(ctx, clerk, tr)
	require.NoError(t, err)
	_, err = e.FireForOperator(ctx, clerk, "now", strings.Repeat("x", MaxPayload+1))
	require.NoError(t, err)
	require.Len(t, g.asked, 2)
	assert.Equal(t, "pao.node_admin.set_operator_trigger", g.asked[0].Tool)
	assert.Equal(t, "pao.node_admin.fire_trigger", g.asked[1].Tool)
	assert.Equal(t, strings.Repeat("x", MaxPayload), g.input(t, 1)["payload"])
	ft.admins = []string{clerk.Name}
	g.d = gate.Decision{Reason: "denied"}
	_, err = e.FireForOperator(ctx, clerk, "now", "again")
	require.ErrorIs(t, err, ErrDenied)
	require.Len(t, g.asked, 3)
	require.Equal(t, ActionFireForOperator, g.asked[2].Tool)
	_, err = e.FireForOperator(ctx, clerk, "hook", "")
	require.ErrorIs(t, err, ErrDenied)
	require.Equal(t, "pao.node_admin.fire_trigger", g.asked[3].Tool)
	ft.admins = nil
	g.d = answered
	g.during = func() { tier = config.NodeNone }
	tr.Task.Title = "replacement"
	_, err = e.SetForOperator(ctx, clerk, tr)
	require.ErrorIs(t, err, nodeadmin.ErrForbidden)
	got, ok, err := e.read("now")
	require.NoError(t, err)
	require.True(t, ok)
	assert.NotEqual(t, tr.Task.Title, got.Task.Title)
}

func TestAgentTriggersRejectNodeTagsBeforeApprovalAndAtExecution(t *testing.T) {
	e, ft, g, _ := adminEngine(t, answered)
	ft.admins = nil
	ft.held[access.Operator.String()] = []string{"reports", "ops", "keys"}
	cfg := config.Orchestrator{Tags: map[string]config.Bundle{"ops": {Node: "admin"}, "keys": {Node: "root"}}}
	e.NodeAdmin = &nodeadmin.Service{Gate: g, Carries: func(string) []string { return []string{"ops"} }, TierOf: cfg.NodeTierOf}
	ctx := context.Background()
	tr := report("now", Signal{Kind: SignalManual})
	for _, tag := range []string{"keys", "ops"} {
		tr.Task.Tags = []string{"reports", tag}
		_, err := e.SetForOperator(ctx, clerk, tr)
		require.ErrorIs(t, err, ErrForbidden)
		assert.ErrorContains(t, err, `tag "`+tag+`" grants node-`)
	}
	_, _, err := e.Set(access.Operator, tr)
	require.NoError(t, err)
	_, err = e.FireForOperator(ctx, clerk, tr.Name, "")
	require.ErrorIs(t, err, ErrForbidden)
	require.Empty(t, g.asked)
	tr.Task.Tags = []string{"reports"}
	_, err = e.SetForOperator(ctx, clerk, tr)
	require.ErrorIs(t, err, ErrForbidden)
	e.NodeAdmin.Carries = func(string) []string { return []string{"keys"} }
	_, err = e.SetForOperator(ctx, clerk, tr)
	require.NoError(t, err)
	assert.Equal(t, "pao.node_root.set_operator_trigger", g.asked[0].Tool)
	privileged := tr
	privileged.Name = "protected"
	privileged.Task.Tags = []string{"ops"}
	_, err = e.SetForOperator(ctx, clerk, privileged)
	require.NoError(t, err)
	assert.Equal(t, "pao.node_root.set_operator_trigger", g.asked[1].Tool)
	e.NodeAdmin.Carries = func(string) []string { return []string{"ops"} }
	promote := func() { cfg.Tags["reports"] = config.Bundle{Node: "root"} }
	g.during = promote
	_, err = e.SetForOperator(ctx, clerk, tr)
	require.ErrorIs(t, err, ErrForbidden)
	delete(cfg.Tags, "reports")
	g.during = nil
	_, err = e.SetForOperator(ctx, clerk, tr)
	require.NoError(t, err)
	g.during = promote
	_, err = e.FireForOperator(ctx, clerk, tr.Name, "")
	require.ErrorIs(t, err, ErrForbidden)
	_, err = e.Fire(ctx, tr.Name, FireInput{})
	require.ErrorIs(t, err, ErrForbidden)
}

func TestUnschedulingAnUnacceptedTriggerLeavesItUnaccepted(t *testing.T) {
	e, ft, _, _ := adminEngine(t, byRule)
	_, err := e.SetForOperator(context.Background(), clerk, report("sweep", Signal{Kind: SignalManual, Every: "1h"}))
	require.NoError(t, err)

	got, err := e.Unschedule("sweep")
	require.NoError(t, err)
	assert.False(t, got.Signal.Scheduled())
	assert.True(t, got.Unaccepted, "removing a schedule accepts nothing")
	assert.Equal(t, "agent:clerk", got.Maker)

	made, err := e.Fire(context.Background(), "sweep", FireInput{})
	require.NoError(t, err)
	assert.True(t, made.Unaccepted, "the next run still asks before each action")
	assert.Len(t, ft.made, 1)
}

func TestMakerDoesNotRestrictOwnTriggerToDelegatedTags(t *testing.T) {
	e, ft, _, _ := engine(t)
	ft.held["agent:bee"] = []string{"reports"}
	e.NodeAdmin = &nodeadmin.Service{TierOf: func([]string) config.NodeTier { return config.NodeAdmin }}
	tr, _, err := e.Set(access.Agent("bee"), report("own", Signal{Kind: SignalManual}))
	require.NoError(t, err)
	made, err := e.Fire(t.Context(), tr.Name, FireInput{})
	require.NoError(t, err)
	require.Equal(t, "agent:bee", made.Maker)
}

func TestOwnTriggerPersistsMakerInLiveStore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.Mkdir(filepath.Join(dir, "profiles"), 0700))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "people", "op"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "people", "op", "index.yaml"), []byte("operator: true\n"), 0600))
	require.NoError(t, os.WriteFile(path, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  reports: {}\n"), 0600))
	cfg, err := config.Load(path)
	require.NoError(t, err)
	e, ft, _, _ := engine(t)
	ft.held["agent:bee"] = []string{"reports"}
	e.Resolve = func(string) (string, string, string) { return "operator", "writer", "op" }
	e.Store.Live = config.NewLive(cfg)
	e.NodeAdmin = &nodeadmin.Service{Store: config.NewStore(path, config.Loader{}, e.Store.Live)}
	_, _, err = e.Set(access.Agent("bee"), report("daily", Signal{Kind: SignalManual}))
	require.NoError(t, err)
	got, err := e.Store.Get("daily")
	require.NoError(t, err)
	require.Equal(t, "agent:bee", got.Maker)
}
