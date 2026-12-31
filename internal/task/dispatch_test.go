package task

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/budget"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

type fakeFleet struct {
	mu         sync.Mutex
	candidates []Candidate
	delivered  map[string][]string
	// owners is the owner each delivery to an agent was for, in order.
	owners map[string][]string
	fail   map[string]error
}

// sent is what agent has been delivered, read under the fleet's lock: a
// one-off is told of its task beside the pass.
func (f *fakeFleet) sent(agent string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.delivered[agent]...)
}

// ownersOf is the owner each delivery to agent was for, read under the
// fleet's lock.
func (f *fakeFleet) ownersOf(agent string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.owners[agent]...)
}

func (f *fakeFleet) Candidates() []Candidate { f.mu.Lock(); defer f.mu.Unlock(); return f.candidates }
func (f *fakeFleet) Deliver(_ context.Context, agent, owner, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail[agent]; err != nil {
		return err
	}
	if f.delivered == nil {
		f.delivered = map[string][]string{}
		f.owners = map[string][]string{}
	}
	f.delivered[agent] = append(f.delivered[agent], text)
	f.owners[agent] = append(f.owners[agent], owner)
	return nil
}

// headroomOf gives headroom to the accounts listed, judged by a floor the
// rule must stay under: a rule with a floor above 50 sees none.
type headroomOf map[string]bool

func (h headroomOf) Headroom(account string, rule core.BudgetRule) bool {
	return h[account] && rule.Floor <= 50
}

func (h headroomOf) Admit(account string, rule core.BudgetRule) core.BudgetAdmission {
	return core.BudgetAdmission{Allowed: h.Headroom(account, rule)}
}

// unknownFigure is a headroom whose accounts in unknown have no figure known:
// each lets one dispatch ahead, which takes it (ADR-0110 point 6). rules
// records the rule each was taken under.
type unknownFigure struct {
	headroomOf
	unknown map[string]bool
	rules   map[string]core.BudgetRule
}

func (u unknownFigure) Headroom(account string, rule core.BudgetRule) bool {
	return u.unknown[account] || u.headroomOf.Headroom(account, rule)
}

func (u unknownFigure) Admit(account string, rule core.BudgetRule) core.BudgetAdmission {
	if !u.unknown[account] {
		return u.headroomOf.Admit(account, rule)
	}
	u.unknown[account] = false
	u.rules[account] = rule
	return core.BudgetAdmission{Allowed: true, Bootstrap: true}
}

// A dispatch that goes ahead with its account's figure unknown says so in the
// task's log, a running agent's and a one-off's alike, and takes the account's
// one dispatch: the next task for it waits (ADR-0110 point 6).
func TestADispatchWithTheFigureUnknownSaysSoAndTakesTheBootstrap(t *testing.T) {
	rule := core.BudgetRule{Floor: 7}
	h := unknownFigure{headroomOf{"other": true}, map[string]bool{"sub": true}, map[string]core.BudgetRule{}}
	fleet := &fakeFleet{candidates: []Candidate{
		{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Budget: rule, Running: true},
		{Profile: "writer", Name: "ant", Tags: []string{"r"}, Account: "sub", Budget: rule, Running: true},
		{Profile: "writer", Name: "wasp", Tags: []string{"s"}, Account: "other", Running: true},
	}}
	d, s := dispatcher(t, opGrants("r", "s"), fleet, h)
	one, other, plain := create(t, s, access.Operator, "r"), create(t, s, access.Operator, "r"), create(t, s, access.Operator, "s")
	d.Pass(context.Background())
	// Which of the two goes first is the pass's order, not this test's: two
	// tasks made in the same instant are ordered by their ids.
	ahead, waits := get(t, s, one.ID), get(t, s, other.ID)
	if ahead.Assignee == "" {
		ahead, waits = waits, ahead
	}
	assert.Equal(t, "assigned to ant, bootstrap to refresh account sub's unknown budget figure", last(ahead).Text)
	assert.Equal(t, rule, h.rules["sub"], "taken under the agent's own rule")
	assert.Empty(t, waits.Assignee, "the bootstrap is taken: the next waits, though bee is free")
	assert.Equal(t, "waiting: held: no agent that could run it has budget headroom", last(waits).Text)
	assert.Equal(t, "assigned to wasp", last(get(t, s, plain.ID)).Text, "an account with a known figure takes none")

	profileRule := core.BudgetRule{Floor: 3}
	h = unknownFigure{headroomOf{}, map[string]bool{"sub": true}, map[string]core.BudgetRule{}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub", Budget: profileRule}}}
	d, s = oneOffDispatcher(t, opGrants("q"), &fakeFleet{}, h, o)
	tk := create(t, s, access.Operator, "q")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Equal(t, "assigned to writer-a, a one-off from profile writer, bootstrap to refresh account sub's unknown budget figure", last(get(t, s, tk.ID)).Text)
	assert.Equal(t, profileRule, h.rules["sub"])
}

func last(tk Task) LogEntry { return tk.Log[len(tk.Log)-1] }

func dispatcher(t *testing.T, g grants, fleet *fakeFleet, h Headroom) (*Dispatcher, *Service) {
	t.Helper()
	s, _ := service(t, g)
	return NewDispatcher(s, fleet, h), s
}

func create(t *testing.T, s *Service, who access.Subject, tags ...string) Task {
	t.Helper()
	tk, err := s.Create(context.Background(), who, newTask(tags...))
	require.NoError(t, err)
	return tk
}

func get(t *testing.T, s *Service, id string) Task {
	t.Helper()
	e, err := s.Get(context.Background(), access.Operator, id)
	require.NoError(t, err)
	return e.Task
}

func opGrants(tags ...string) grants {
	var gs []access.Grant
	for _, tag := range tags {
		gs = append(gs, tagGrant("operator", tag))
	}
	return grants{"operator": gs}
}

func TestAnOpenTaskGoesToAFreeAgentCarryingItsTagsWithHeadroom(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r", "x"}, Account: "sub", Running: true}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())

	got := get(t, s, tk.ID)
	assert.Equal(t, Assigned, got.Status)
	assert.Equal(t, "bee", got.Assignee)
	assert.Equal(t, LogEntry{At: at, By: Pao, Kind: EntryStatus, Status: Assigned, Text: "assigned to bee"}, got.Log[len(got.Log)-1])
	require.Len(t, fleet.sent("bee"), 1)
	brief := fleet.sent("bee")[0]
	assert.Contains(t, brief, "You are assigned task "+tk.ID+": Weekly report")
	assert.Contains(t, brief, "Done when: The report is posted.")
	assert.Contains(t, brief, "report_task tool, id "+tk.ID)

	d.Pass(context.Background())
	assert.Len(t, fleet.sent("bee"), 1, "an assigned task is not dispatched again")
}

// Every message pao sends an agent about a task is for the task's owner, who
// what the agent says to it goes to (ADR-0088), whoever acted on the task.
func TestEveryMessageAboutATaskIsForItsOwner(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	d, s := dispatcher(t, grants{"operator": {tagGrant("operator", "r")}, "agent:boss": {tagGrant("agent:boss", "r")}}, fleet, headroomOf{"sub": true})
	s.Tell = fleet.Deliver
	tk := create(t, s, access.Agent("boss"), "r")
	d.Pass(context.Background())
	require.Len(t, fleet.sent("bee"), 1)
	_, err := s.Cancel(context.Background(), access.Operator, tk.ID, "not needed")
	require.NoError(t, err)
	require.Len(t, fleet.sent("bee"), 2)
	assert.Equal(t, []string{"agent:boss", "agent:boss"}, fleet.ownersOf("bee"), "the brief, and the operator's cancel")
}

func TestAnAgentMustCarryEveryTagAndBeReachableByTheOwner(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Profile: "writer", Name: "half", Tags: []string{"r"}, Account: "sub", Running: true},
		{Profile: "writer", Name: "far", Tags: []string{"r", "x"}, Account: "sub"},
	}}
	// The owner reaches tags r and x, but "far" carries them and is still
	// reached by tag; take its reach away by name-only grants.
	g := grants{"operator": {tagGrant("operator", "r"), tagGrant("operator", "x")}, "agent:boss": {
		tagGrant("agent:boss", "r"), tagGrant("agent:boss", "x"),
	}}
	d, s := dispatcher(t, g, fleet, headroomOf{"sub": true})
	both := create(t, s, access.Operator, "r", "x")
	d.Pass(context.Background())
	assert.Equal(t, "far", get(t, s, both.ID).Assignee, "the agent carrying only r is not given a task tagged r and x, though it runs and would be preferred")

	// An owner that reaches one agent by name holds none of its tags: its task
	// is paused, not sent on (ADR-0060 point 3).
	fleet.candidates = []Candidate{{Profile: "writer", Name: "other", Tags: []string{"r", "x"}, Account: "sub"}}
	g["agent:boss"] = []access.Grant{{Subject: access.Agent("boss"), Kind: access.ResourceAgent, Name: "far"}}
	tk, err := s.Create(context.Background(), access.Operator, newTask("r"))
	require.NoError(t, err)
	tk.Owner = "agent:boss"
	tk.Grantor = "" // legacy record
	require.NoError(t, s.Store.Put(FolderOpen, tk))
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, Paused, got.Status)
	assert.Empty(t, fleet.sent("other"))
}

func TestATaskWhoseOwnerLostATagIsPausedShownAndNotRunUntilResumed(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r", "x"}, Account: "sub", Running: true}}}
	g := grants{"agent:boss": {tagGrant("agent:boss", "r"), tagGrant("agent:boss", "x")}, "operator": {tagGrant("operator", "r")}}
	d, s := dispatcher(t, g, fleet, headroomOf{"sub": true})
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }
	tk := create(t, s, access.Agent("boss"), "r", "x")

	g["agent:boss"] = []access.Grant{tagGrant("agent:boss", "r")} // x taken away after creation
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, Paused, got.Status)
	assert.Empty(t, got.Assignee)
	assert.Empty(t, fleet.sent("bee"), "never run with a tag its owner lost")
	assert.Equal(t, LogEntry{At: at, By: Pao, Kind: EntryStatus, Status: Paused, Text: `paused: its owner agent:boss no longer holds tag "x"`}, got.Log[len(got.Log)-1])
	require.Len(t, warned, 1)
	assert.Contains(t, warned[0], `Task `+tk.ID+` (Weekly report) is paused: its owner agent:boss no longer holds tag "x"`)
	assert.Contains(t, warned[0], "pao tasks resume "+tk.ID)

	d.Pass(context.Background())
	assert.Len(t, warned, 1, "told once, not on every pass")
	assert.Empty(t, fleet.sent("bee"))

	_, err := s.Resume(context.Background(), access.Operator, tk.ID)
	assert.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, `still does not hold tag "x"`)
	_, err = s.Resume(context.Background(), access.Agent("bee"), tk.ID)
	assert.ErrorIs(t, err, ErrDenied, "the operator's act alone")

	g["agent:boss"] = []access.Grant{tagGrant("agent:boss", "r"), tagGrant("agent:boss", "x")}
	resumed, err := s.Resume(context.Background(), access.Operator, tk.ID)
	require.NoError(t, err)
	assert.Equal(t, Open, resumed.Status)
	d.Pass(context.Background())
	assert.Equal(t, "bee", get(t, s, tk.ID).Assignee, "runs once its owner holds the tag again")
	_, err = s.Resume(context.Background(), access.Operator, tk.ID)
	assert.ErrorContains(t, err, "not paused")
}

func TestAPausedTaskCanBeCanceled(t *testing.T) {
	g := grants{"agent:boss": {tagGrant("agent:boss", "r")}, "operator": {tagGrant("operator", "r")}}
	d, s := dispatcher(t, g, &fakeFleet{}, nil)
	tk := create(t, s, access.Agent("boss"), "r")
	g["agent:boss"] = nil
	d.Pass(context.Background())
	require.Equal(t, Paused, get(t, s, tk.ID).Status)
	got, err := s.Cancel(context.Background(), access.Operator, tk.ID, "retired")
	require.NoError(t, err)
	assert.Equal(t, Canceled, got.Status)
}

// TestATaskTheOperatorOwnsIsNeverPausedForATag pins ADR-0068 point 4: the
// operator holds every tag, so its task is never paused for one, granted or
// not. The worker must belong to the node owner.
func TestATaskTheOperatorOwnsIsNeverPausedForATag(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r", "x"}, Account: "sub", Running: true}}}
	g := opGrants("r")
	d, s := dispatcher(t, g, fleet, headroomOf{"sub": true})
	d.NodeOwner = "root"
	user := "other"
	d.UserOf = func(string) string { return user }
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }
	tk := create(t, s, access.Operator, "r", "x")
	g["operator"] = nil
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status, "not paused")
	assert.Empty(t, warned)
	assert.Empty(t, got.Assignee)
	assert.Contains(t, last(got).Text, "no matching agent belongs")
	user = "root"
	d.Pass(context.Background())
	assert.Equal(t, "bee", get(t, s, tk.ID).Assignee, "runs with the node owner")
}

func TestAnAgentHoldsOneTaskAtATime(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	first := create(t, s, access.Operator, "r")
	s.Now = func() time.Time { return at.Add(time.Minute) }
	second := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	assert.Equal(t, "bee", get(t, s, first.ID).Assignee, "the oldest goes first")
	waiting := get(t, s, second.ID)
	assert.Equal(t, Open, waiting.Status)
	assert.Equal(t, "waiting: every agent that could run it holds another task", waiting.Log[len(waiting.Log)-1].Text)

	// bee finishes: the next pass gives it the second.
	_, err := s.Report(context.Background(), access.Agent("bee"), first.ID, Report{Status: Done})
	require.NoError(t, err)
	d.Pass(context.Background())
	assert.Equal(t, "bee", get(t, s, second.ID).Assignee)
}

func TestATaskWaitsForHeadroomAndSaysSoOncePerReason(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	h := headroomOf{"sub": false}
	d, s := dispatcher(t, opGrants("r"), fleet, h)
	tk := create(t, s, access.Operator, "r")
	for range 3 {
		d.Pass(context.Background())
	}
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status)
	var waits []string
	for _, e := range got.Log {
		if e.By == Pao {
			waits = append(waits, e.Text)
		}
	}
	assert.Equal(t, []string{"waiting: held: no agent that could run it has budget headroom"}, waits, "said once, not every pass")

	h["sub"] = true
	d.Pass(context.Background())
	assert.Equal(t, "bee", get(t, s, tk.ID).Assignee)
}

func TestHeadroomIsJudgedByEachAgentsOwnRule(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Profile: "writer", Name: "strict", Tags: []string{"r"}, Account: "sub", Budget: core.BudgetRule{Floor: 90}, Running: true},
		{Profile: "writer", Name: "lax", Tags: []string{"r"}, Account: "sub"},
	}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	assert.Equal(t, "lax", get(t, s, tk.ID).Assignee, "the running agent's own rule sees no headroom")
}

func TestARunningAgentIsPreferred(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Profile: "writer", Name: "a-stopped", Tags: []string{"r"}, Account: "sub"},
		{Profile: "writer", Name: "z-running", Tags: []string{"r"}, Account: "sub", Running: true},
	}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	assert.Equal(t, "z-running", get(t, s, tk.ID).Assignee)
}

func TestAFailedDeliveryTakesTheAssignmentBack(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}, fail: map[string]error{"bee": errors.New("not ready")}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status)
	assert.Empty(t, got.Assignee)
	last := got.Log[len(got.Log)-1]
	assert.Equal(t, Open, last.Status)
	assert.Equal(t, "bee could not be told of it: not ready", last.Text)

	fleet.mu.Lock()
	fleet.fail = nil
	fleet.mu.Unlock()
	d.Pass(context.Background())
	assert.Equal(t, "bee", get(t, s, tk.ID).Assignee, "the next pass tries again")
}

func TestNoCandidateHasNoHeadroomInterfaceToAsk(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}}}}
	d, s := dispatcher(t, opGrants("r"), fleet, nil)
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	assert.Equal(t, Open, get(t, s, tk.ID).Status, "with no budget to ask, nothing has headroom")
}

func TestAKickWakesRun(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	g := opGrants("r", "nobody-has-it")
	d, s := dispatcher(t, g, fleet, headroomOf{"sub": true})
	s.Changed = d.Kick
	// A task no agent can run marks when Run's first pass is over.
	marker := create(t, s, access.Operator, "nobody-has-it")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { d.Run(ctx, time.Hour); close(done) }()
	require.Eventually(t, func() bool { return len(get(t, s, marker.ID).Log) > 0 }, 5*time.Second, 10*time.Millisecond)

	tk := create(t, s, access.Operator, "r")
	require.Eventually(t, func() bool { return get(t, s, tk.ID).Assignee == "bee" }, 5*time.Second, 10*time.Millisecond, "a create kicks a pass long before the hour")
	cancel()
	<-done
}

func TestATaskTakenMeanwhileIsNotAssignedAgain(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	tk := create(t, s, access.Operator, "r")
	// Between a pass listing the task and assigning it, another took it.
	taken := get(t, s, tk.ID)
	taken.Assignee, taken.Status = "wasp", Assigned
	require.NoError(t, s.Store.Put(FolderOpen, taken))
	assert.False(t, d.assign(context.Background(), tk.ID, "bee", ""))
	assert.Equal(t, "wasp", get(t, s, tk.ID).Assignee)
	assert.Empty(t, fleet.sent("bee"))
}

func TestTheBriefNamesTheSecretButNeverItsValue(t *testing.T) {
	tk := Task{ID: "t-20261121-183000-abcdef", Title: "T", Description: "D", Done: "X", How: "skill: s", Parent: "t-20261121-000000-000000",
		Attachments: Attachments{Tools: []string{"Read"}, Scripts: []string{"run.sh"}, Secret: "report-api"}}
	b := BriefInjected(tk, "REPORT_TOKEN", []string{"api.report.example"})
	for _, want := range []string{"How: skill: s", "Tools: Read", "Scripts: run.sh", "Secret: report-api. Use $REPORT_TOKEN as the credential in your requests to api.report.example: it holds a placeholder", "Created from task: t-20261121-000000-000000"} {
		assert.Contains(t, b, want)
	}
	assert.False(t, strings.Contains(Brief(Task{ID: tk.ID}), "Secret:"), "no secret, no line")
	assert.Contains(t, Brief(tk), "Secret: report-api. Its value is in the file whose path is in $PAO_SECRET_REPORT_API. Read it with a file-reading tool. Never print, log, commit or copy the value anywhere.", "a secret that names no hosts is a file")
	assert.Contains(t, BriefWith(tk, "/run/secrets/a/report-api"), "Its value is in the file /run/secrets/a/report-api (its path is also in $PAO_SECRET_REPORT_API)", "a shell-less agent is told the file itself")
}

// Selection saw room, but an account update or another reservation wins
// before the dispatch commits.
type changingBudget struct {
	headroomOf
	hold bool
}

func (b *changingBudget) Admit(account string, rule core.BudgetRule) core.BudgetAdmission {
	if b.hold {
		return core.BudgetAdmission{}
	}
	return b.headroomOf.Admit(account, rule)
}

func TestAdmissionRechecksBudgetBeforeAssignmentAndSpawn(t *testing.T) {
	for _, oneOff := range []bool{false, true} {
		b := &changingBudget{headroomOf{"sub": true}, true}
		f := &fakeFleet{}
		o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
		if !oneOff {
			f.candidates = []Candidate{{Profile: "writer", Name: "agent", Tags: []string{"code"}, Account: "sub", Running: true}}
		}
		d, s := oneOffDispatcher(t, opGrants("code"), f, b, o)
		job := create(t, s, access.Operator, "code")
		d.Pass(t.Context())
		d.Wait()
		held := get(t, s, job.ID)
		require.Empty(t, held.Assignee)
		require.Contains(t, last(held).Text, "could not admit")
		require.Empty(t, f.sent("agent"))
		spawned, _ := o.snapshot()
		require.Empty(t, spawned)
		b.hold = false
		d.Pass(t.Context())
		d.Wait()
		want := "agent"
		if oneOff {
			want = "writer-a"
		}
		require.Equal(t, want, get(t, s, job.ID).Assignee)
		require.Len(t, f.sent(want), 1)
	}
}

func TestAFailedOrCanceledTaskIsRetriedToOpenByTheOperatorAndRunsAgain(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	g := grants{"operator": {tagGrant("operator", "r")}}
	d, s := dispatcher(t, g, fleet, headroomOf{"sub": true})
	ctx := context.Background()
	tk := create(t, s, access.Operator, "r")

	_, err := s.Retry(ctx, access.Operator, tk.ID)
	assert.ErrorIs(t, err, ErrBadRequest, "an open task is not retried")
	assert.ErrorContains(t, err, "not failed or canceled")

	stored := get(t, s, tk.ID)
	stored.Status, stored.Attempts = Failed, d.MaxAttempts
	require.NoError(t, s.Store.Put(FolderArchive, stored))

	_, err = s.Retry(ctx, access.Agent("bee"), tk.ID)
	assert.ErrorIs(t, err, ErrDenied, "the operator's act alone")

	got, err := s.Retry(ctx, access.Operator, tk.ID)
	require.NoError(t, err)
	assert.Equal(t, Open, got.Status)
	assert.Zero(t, got.Attempts)
	_, folder, err := s.Store.Get(tk.ID)
	require.NoError(t, err)
	assert.Equal(t, FolderOpen, folder)

	d.Pass(ctx)
	assert.Equal(t, "bee", get(t, s, tk.ID).Assignee, "handed out again")
}

func TestAnOperatorLaunchedAgentsFailedOrCanceledTaskIsRetriedThoughItsAssigneeStaysRecorded(t *testing.T) {
	for _, end := range []string{"failed", "canceled"} {
		t.Run(end, func(t *testing.T) {
			fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
			d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
			ctx := context.Background()
			tk := create(t, s, access.Operator, "r")
			d.Pass(ctx)
			require.Equal(t, "bee", get(t, s, tk.ID).Assignee)
			var err error
			if end == "failed" {
				_, err = s.Report(ctx, access.Agent("bee"), tk.ID, Report{Status: Failed})
			} else {
				_, err = s.Cancel(ctx, access.Operator, tk.ID, "stop")
			}
			require.NoError(t, err)
			d.Pass(ctx)
			require.Equal(t, "bee", get(t, s, tk.ID).Assignee, "an operator-launched assignee stays recorded")

			got, err := s.Retry(ctx, access.Operator, tk.ID)
			require.NoError(t, err)
			assert.Equal(t, Open, got.Status)
			assert.Empty(t, got.Assignee)
		})
	}
}

func TestTheOperatorDismissesTasksNeedingAttentionWithoutChangingTheirState(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	_, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	ctx := context.Background()
	tk := create(t, s, access.Operator, "r")

	_, err := s.Dismiss(ctx, access.Operator, tk.ID, nil)
	assert.ErrorIs(t, err, ErrBadRequest, "an open task is not dismissed")
	assert.ErrorContains(t, err, "does not need attention")

	stored := get(t, s, tk.ID)
	stored.Status = Failed
	require.NoError(t, s.Store.Put(FolderArchive, stored))

	_, err = s.Dismiss(ctx, access.Agent("bee"), tk.ID, nil)
	assert.ErrorIs(t, err, ErrDenied, "the operator's act alone")
	assert.False(t, get(t, s, tk.ID).Dismissed)

	got, err := s.Dismiss(ctx, access.Operator, tk.ID, nil)
	require.NoError(t, err)
	assert.Equal(t, Failed, got.Status, "it stays failed")
	assert.True(t, got.Dismissed)
	again, folder, err := s.Store.Get(tk.ID)
	require.NoError(t, err)
	assert.Equal(t, FolderArchive, folder)
	assert.True(t, again.Dismissed, "kept")
	assert.Equal(t, "dismissed: acknowledged as failed", again.Log[len(again.Log)-1].Text)

	_, err = s.Dismiss(ctx, access.Operator, tk.ID, nil)
	assert.ErrorContains(t, err, "already dismissed")

	retried, err := s.Retry(ctx, access.Operator, tk.ID)
	require.NoError(t, err)
	assert.False(t, retried.Dismissed, "a retried task is no longer dismissed")

	for _, status := range []Status{Canceled, Blocked, Assigned, Running} {
		t.Run(string(status), func(t *testing.T) {
			item := create(t, s, access.Operator, "r")
			item.Status, item.Assignee = status, "bee"
			folder := FolderOpen
			if status == Canceled {
				folder = FolderArchive
			}
			require.NoError(t, s.Store.Put(folder, item))
			if status == Assigned || status == Running {
				_, err := s.Dismiss(ctx, access.Operator, item.ID, quiet{})
				assert.ErrorIs(t, err, ErrBadRequest)
			}
			_, err := s.Dismiss(ctx, access.Operator, item.ID, quiet{"bee": true})
			require.NoError(t, err)
			saved, where, err := s.Store.Get(item.ID)
			require.NoError(t, err)
			assert.True(t, saved.Dismissed)
			assert.Equal(t, status, saved.Status)
			assert.Equal(t, folder, where)
			assert.Equal(t, item.Assignee, saved.Assignee)
			if status == Canceled {
				retried, err := s.Retry(ctx, access.Operator, item.ID)
				require.NoError(t, err)
				assert.False(t, retried.Dismissed)
			}
		})
	}
}

type idleSince struct{ last time.Time }

func (i idleSince) Stalled(string) (time.Time, bool) { return i.last, true }

func TestDismissalOnlyAcknowledgesTheCurrentProblem(t *testing.T) {
	_, s := dispatcher(t, opGrants("r"), &fakeFleet{}, headroomOf{"sub": true})
	ctx := context.Background()
	for _, status := range []Status{Blocked, Running} {
		t.Run(string(status), func(t *testing.T) {
			item := create(t, s, access.Operator, "r")
			item.Status, item.Assignee = status, "bee"
			require.NoError(t, s.Store.Put(FolderOpen, item))
			live := idleSince{time.Now()}
			_, err := s.Dismiss(ctx, access.Operator, item.ID, live)
			require.NoError(t, err)
			saved := get(t, s, item.ID)
			if status == Running {
				same, stalled := saved.WithLiveness(live)
				require.True(t, stalled && same.Dismissed)
				active, _ := saved.WithLiveness(quiet{})
				assert.False(t, active.Dismissed)
				live.last = live.last.Add(time.Minute)
				again, stalled := saved.WithLiveness(live)
				assert.True(t, stalled)
				assert.False(t, again.Dismissed)
				_, err = s.Dismiss(ctx, access.Operator, item.ID, live)
				require.NoError(t, err)
			}
			if status == Blocked {
				answered, err := s.Resume(ctx, access.Operator, item.ID)
				require.NoError(t, err)
				assert.False(t, answered.Dismissed)
				return
			}
			_, err = s.Report(ctx, access.Agent("bee"), item.ID, Report{Status: Failed})
			require.NoError(t, err)
			failed := get(t, s, item.ID)
			assert.Equal(t, Failed, failed.Status)
			assert.False(t, failed.Dismissed, "a new failure needs attention")
		})
	}
}

func TestReservedAgentCannotTakeWorkDuringRestart(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "agent", Tags: []string{"r"}, Account: "sub", Running: true}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	tk := create(t, s, access.Operator, "r")
	release, ok := s.ReserveRestart("agent")
	require.True(t, ok)
	d.Pass(t.Context())
	require.Empty(t, get(t, s, tk.ID).Assignee)
	release()
	d.Pass(t.Context())
	require.Equal(t, "agent", get(t, s, tk.ID).Assignee)
	_, ok = s.ReserveRestart("agent")
	require.False(t, ok)
}

func dispatchWithOldFigure(t *testing.T, left float64) (*Dispatcher, *Service, *fakeFleet, *budget.Book) {
	t.Helper()
	now := time.Now()
	yes := true
	book := budget.New([]config.Account{{Name: "sub", Metered: &yes, Reader: "fake"}}, func(config.Account) (budget.Reader, error) { return nil, budget.ErrReported }, budget.WithClock(func() time.Time { return now }), budget.WithFigures(t.TempDir()+"/figures"))
	f := budget.Figure{Week: budget.Window{Left: left}, FiveHour: budget.Window{Left: 95}}
	require.NoError(t, book.Report("sub", budget.Report{Called: true, Figure: &f}))
	now = now.Add(time.Hour)
	fleet := &fakeFleet{}
	for _, name := range []string{"ant", "bee"} {
		fleet.candidates = append(fleet.candidates, Candidate{Name: name, Profile: "writer", Tags: []string{"r"}, Account: "sub", Budget: core.BudgetRule{Floor: 10}, Running: true})
	}
	d, s := dispatcher(t, opGrants("r"), fleet, book)
	return d, s, fleet, book
}

func TestOldFigureWith95PercentLeftKeepsDispatching(t *testing.T) {
	d, s, _, book := dispatchWithOldFigure(t, 95)
	for range 2 {
		job := create(t, s, access.Operator, "r")
		d.Pass(t.Context())
		require.Contains(t, last(get(t, s, job.ID)).Text, "old figure with room")
	}
	require.Zero(t, book.Status("sub").Bootstrap)
}

func TestOldFigureNearFloorAllowsOneBootstrap(t *testing.T) {
	d, s, _, _ := dispatchWithOldFigure(t, 15)
	first := create(t, s, access.Operator, "r")
	d.Pass(t.Context())
	require.Contains(t, last(get(t, s, first.ID)).Text, "bootstrap")
	next := create(t, s, access.Operator, "r")
	d.Pass(t.Context())
	require.Contains(t, last(get(t, s, next.ID)).Text, "held")
}

func TestFailedDeliveryImmediatelyReturnsBootstrap(t *testing.T) {
	d, s, fleet, book := dispatchWithOldFigure(t, 12)
	fleet.fail = map[string]error{"ant": errors.New("gone")}
	job := create(t, s, access.Operator, "r")
	d.Pass(t.Context())
	require.Zero(t, book.Status("sub").Bootstrap)
	require.Empty(t, get(t, s, job.ID).Assignee)
	fleet.fail = nil
	d.Pass(t.Context())
	require.Contains(t, last(get(t, s, job.ID)).Text, "bootstrap")
	require.NotZero(t, book.Status("sub").Bootstrap)
}

func TestDispatchMatchesTheOwningUser(t *testing.T) {
	d := Dispatcher{Budget: headroomOf{"": true}, Svc: &Service{}, NodeOwner: "root", UserOf: func(name string) string { return map[string]string{"bee": "pat", "ant": "root"}[name] }}
	candidates := []Candidate{{Name: "bee", Tags: []string{"r"}}, {Name: "ant", Tags: []string{"r"}}}
	for owner, want := range map[string]string{"operator": "ant", "person:pat": "bee", "person:other": ""} {
		got, why := d.pick(Task{Owner: owner, Tags: []string{"r"}}, candidates, nil)
		assert.Equal(t, want, got)
		if want == "" {
			assert.Contains(t, why, "no matching agent belongs")
		}
	}
}

func TestPersonDispatchWithoutNodeOwner(t *testing.T) {
	d := Dispatcher{UserOf: func(string) string { return "other" }}
	got, why := d.pick(Task{Owner: "person:pat", Tags: []string{"r"}}, []Candidate{{Name: "bee", Tags: []string{"r"}}}, nil)
	assert.Empty(t, got)
	assert.Contains(t, why, "no matching agent belongs")
}

func TestDispatchRequiresResolvedOwner(t *testing.T) {
	d := Dispatcher{Svc: &Service{}, Budget: headroomOf{"": true}, UserOf: func(name string) string {
		if name == "bee" {
			return "pat"
		}
		return ""
	}}
	for owner, message := range map[string]string{
		"operator":   "requires orchestrator.owner",
		"agent:boss": "requires a user configured for agent:boss",
	} {
		got, why := d.pick(Task{Owner: owner, Tags: []string{"r"}}, []Candidate{{Name: "bee", Tags: []string{"r"}}}, nil)
		assert.Empty(t, got)
		assert.Contains(t, why, message)
	}
}

func TestPersonCanUseOwnWorkerWithoutRouteGrant(t *testing.T) {
	d := Dispatcher{Svc: &Service{Auth: access.Matrix{Grants: grants{}}}, Budget: headroomOf{"": true}, UserOf: func(string) string { return "pat" }}
	got, _ := d.pick(Task{Owner: "person:pat", Tags: []string{"r"}}, []Candidate{{Name: "bee", Tags: []string{"r"}}}, nil)
	assert.Equal(t, "bee", got)
}
