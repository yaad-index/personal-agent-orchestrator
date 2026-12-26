package task

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

// toolReach says which tools are proxied, and which agents reach each.
type toolReach map[string][]string

func (r toolReach) Proxied(tool string) bool { _, ok := r[tool]; return ok }

// Carried reads an entry "#tag" as the tag carrying the tool.
func (r toolReach) Carried(tags []string, tool string) bool {
	for _, t := range tags {
		for _, a := range r[tool] {
			if a == "#"+t {
				return true
			}
		}
	}
	return false
}

func (r toolReach) Reaches(agent, tool string) bool {
	for _, a := range r[tool] {
		if a == agent {
			return true
		}
	}
	return false
}

// TestASecretTaskRoutesByItsTagsLikeAnyTask pins ADR-0109 point 2: a task
// naming a secret goes to a free running agent carrying its tags and one of
// the secret's, told the variable its placeholder is in; a one-off only when
// none does.
func TestASecretTaskRoutesByItsTagsLikeAnyTask(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Profile: "writer", Name: "a-plain", Tags: []string{"r"}, Account: "sub", Running: true},
		{Profile: "writer", Name: "b-vault", Tags: []string{"r", "vault"}, Account: "sub", Running: true},
	}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r", "vault"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r", "vault"), fleet, headroomOf{"sub": true}, o)
	d.Injected = func(string) (string, []string, bool) { return "ACME_TOKEN", []string{"api.acme.example"}, true }
	s.SecretTags = func(string) []string { return []string{"vault"} }
	n := newTask("r", "vault")
	n.Attachments.Secret = "report-api"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	d.Pass(context.Background())
	assert.Equal(t, "b-vault", get(t, s, tk.ID).Assignee, "the running agent carrying its tags")
	require.Len(t, fleet.sent("b-vault"), 1)
	assert.Contains(t, fleet.sent("b-vault")[0], "Use $ACME_TOKEN as the credential in your requests to api.acme.example")
	spawned, _ := o.snapshot()
	assert.Empty(t, spawned, "no one-off for a task a running agent can take")

	// The secret's tags change after the task was made: no running agent
	// carries one now, so a one-off from a profile that does takes the next.
	s.SecretTags = func(string) []string { return []string{"other"} }
	o.profiles = []Profile{{Name: "writer", Tags: []string{"r", "vault", "other"}, Account: "sub"}}
	next, err := s.Create(context.Background(), access.Operator, func() New { n := newTask("r", "vault", "other"); n.Attachments.Secret = "report-api"; return n }())
	require.NoError(t, err)
	fleet.candidates = append(fleet.candidates, Candidate{Profile: "writer", Name: "c-free", Tags: []string{"r", "vault"}, Account: "sub", Running: true})
	passUntil(t, d, func() bool { return get(t, s, next.ID).Assignee != "" })
	assert.Equal(t, "writer-a", get(t, s, next.ID).Assignee)
}

func TestABriefNamesTheFileOfASecretThatNamesNoHosts(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	d.SecretPath = func(agent, secret string) (string, error) { return "/run-secrets/" + agent + "/" + secret, nil }
	s.SecretTags = func(string) []string { return []string{"r"} }
	n := newTask("r")
	n.Attachments.Secret = "report-api"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	require.Eventually(t, func() bool { return len(fleet.sent("writer-a")) == 1 }, 5*time.Second, 10*time.Millisecond)
	assert.Contains(t, fleet.sent("writer-a")[0], "the file /run-secrets/writer-a/report-api", "the agent's own file")
}

func TestAOneOffsBriefNamesThePlaceholderOfAnInjectedSecret(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	s.SecretTags = func(string) []string { return []string{"r"} }
	d.Injected = func(secret string) (string, []string, bool) {
		return "ACME_TOKEN", []string{"api.acme.example", "acme.example"}, secret == "report-api"
	}
	n := newTask("r")
	n.Attachments.Secret = "report-api"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	require.Eventually(t, func() bool { return len(fleet.sent("writer-a")) == 1 }, 5*time.Second, 10*time.Millisecond)
	brief := fleet.sent("writer-a")[0]
	assert.Contains(t, brief, "Use $ACME_TOKEN as the credential in your requests to api.acme.example, acme.example")
	assert.NotContains(t, brief, "file-reading tool")
}

// TestASecretTaskNoAgentCarriesTheSecretsTagOfWaits: with no agent carrying
// one of the secret's tags and no profile, the task waits as any task does.
func TestASecretTaskNoAgentCarriesTheSecretsTagOfWaits(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	n := newTask("r")
	n.Attachments.Secret = "report-api"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	s.SecretTags = func(string) []string { return []string{"vault"} }
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status)
	assert.Equal(t, "waiting: no agent its owner may reach, and that reaches its tools, carries every tag of r and one of its secret report-api's, vault", got.Log[len(got.Log)-1].Text)

	s.SecretTags = func(string) []string { return nil }
	d.Pass(context.Background())
	got = get(t, s, tk.ID)
	assert.Empty(t, got.Assignee, "a secret with no tags reaches no agent")
	assert.Equal(t, "waiting: its secret report-api lists no tags, so no agent is given it: give the secret a tag its agents carry", got.Log[len(got.Log)-1].Text)
}

func TestAnAttachedProxiedToolNarrowsTheAgentsAndGrantsNothing(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Profile: "writer", Name: "a-without", Tags: []string{"r"}, Account: "sub", Running: true},
		{Profile: "writer", Name: "b-with", Tags: []string{"r"}, Account: "sub"},
	}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	d.Tools = toolReach{"search__query": {"b-with"}}
	n := newTask("r")
	n.Attachments.Tools = []string{"search__query", "Read"}
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	d.Pass(context.Background())
	assert.Equal(t, "b-with", get(t, s, tk.ID).Assignee, "only an agent whose own access reaches the proxied tool; Read is not proxied and narrows nothing")
}

func TestAProxiedToolNoAgentReachesKeepsTheTaskWaitingAndOffOneOffs(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	d.Tools = toolReach{"search__query": nil}
	n := newTask("r")
	n.Attachments.Tools = []string{"search__query"}
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status)
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "its tags do not reach the attached tool search__query")
	spawned, _ := o.snapshot()
	assert.Empty(t, spawned)
}

func TestAOneOffIsStartedForAProxiedToolItsTasksTagsCarry(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	d.Tools = toolReach{"search__query": {"#r"}}
	n := newTask("r")
	n.Attachments.Tools = []string{"search__query"}
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	// Wait for the assignment, the spawn's last write: returning at the spawn
	// left it racing the test's cleanup of the task directory.
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	spawned, _ := o.snapshot()
	assert.Len(t, spawned, 1, "the one-off carries r, which carries the tool (ADR-0065 point 8)")
}

// TestAOneOffReachesAToolItsLaunchProfilesTagCarries pins ADR-0068 point 6: a one-off
// carries its profile's tags as well as its task's, so a profile whose own tag
// carries the attached tool may start it, once it carries the task's too
// (ADR-0107).
func TestAOneOffReachesAToolItsLaunchProfilesTagCarries(t *testing.T) {
	o := &fakeOneOffs{profiles: []Profile{{Name: "a-plain", Tags: []string{"r"}, Account: "sub"}, {Name: "b-search", Tags: []string{"r", "search"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r", "search"), &fakeFleet{}, headroomOf{"sub": true}, o)
	d.Tools = toolReach{"search__query": {"#search"}}
	n := newTask("r", "search")
	n.Profile = "b-search"
	n.Attachments.Tools = []string{"search__query"}
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	spawned, _ := o.snapshot()
	assert.Equal(t, []string{"operator b-search -> b-search-a"}, spawned, "a-plain carries less beside the task's tags but reaches no search tool")
}

// TestATaskWithASecretAndAProxiedToolIsMade: a secret no longer sends a task
// to a new agent alone (ADR-0109), so it may attach a proxied tool, and goes
// to an agent that reaches it.
func TestATaskWithASecretAndAProxiedToolIsMade(t *testing.T) {
	s, _ := service(t, grants{"operator": {tagGrant("operator", "r")}})
	n := newTask("r")
	n.Attachments.Secret = "report-api"
	n.Attachments.Tools = []string{"Read", "search__query"}
	_, err := s.Create(context.Background(), access.Operator, n)
	assert.NoError(t, err)
}

func secretOneOff(t *testing.T, o *fakeOneOffs) (*Dispatcher, *Service, Task, *[]string) {
	t.Helper()
	fleet := &fakeFleet{}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	s.SecretTags = func(string) []string { return []string{"r"} }
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }
	n := newTask("r")
	n.Attachments.Secret = "report-api"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	return d, s, get(t, s, tk.ID), &warned
}

func TestASecretOneOffsTranscriptIsRecordedAndRemovedWithIt(t *testing.T) {
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s, tk, warned := secretOneOff(t, o)
	assert.Equal(t, "/transcripts/writer-a", tk.Transcript, "where its backend keeps the transcript is in the task")
	_, err := s.Report(context.Background(), access.Agent("writer-a"), tk.ID, Report{Status: Done})
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Removed })
	o.mu.Lock()
	forgot := append([]string(nil), o.forgot...)
	o.mu.Unlock()
	assert.Equal(t, []string{"writer-a /transcripts/writer-a"}, forgot)
	got := get(t, s, tk.ID)
	assert.Equal(t, "one-off writer-a removed; its outputs are in harvest h-1; its transcript was removed", got.Log[len(got.Log)-1].Text)
	assert.Empty(t, o.retained, "a run with a secret keeps no transcript")
	assert.Empty(t, *warned)
}

func TestATranscriptThatCannotBeRemovedIsLoggedAndToldToTheOperator(t *testing.T) {
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}, forgetErr: errors.New("no transcript at /x")}
	d, s, tk, warned := secretOneOff(t, o)
	_, err := s.Cancel(context.Background(), access.Operator, tk.ID, "")
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Removed })
	got := get(t, s, tk.ID)
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "its transcript could NOT be removed: no transcript at /x")
	require.Len(t, *warned, 1)
	assert.Contains(t, (*warned)[0], "could not be removed: no transcript at /x. The secret's value may still be in it.")
}

func TestAOneOffWithoutASecretKeepsItsTranscript(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Equal(t, "/transcripts/writer-a", get(t, s, tk.ID).Transcript, "recorded for every one-off, to be kept with its harvest")
	_, err := s.Report(context.Background(), access.Agent("writer-a"), tk.ID, Report{Status: Done})
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Removed })
	o.mu.Lock()
	defer o.mu.Unlock()
	assert.Empty(t, o.forgot)
	assert.Equal(t, []string{"/transcripts/writer-a"}, o.retained, "its transcript goes with the kill, to be kept with the harvest")
	assert.Contains(t, get(t, s, tk.ID).Log[len(get(t, s, tk.ID).Log)-1].Text, "its transcript is kept with it for audit")
}

func TestATaskWithACheckoutRunsOnlyOnAOneOffFromALaunchProfileThatChecksOut(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	o := &fakeOneOffs{profiles: []Profile{
		{Name: "aaa-files", Tags: []string{"r"}, Account: "sub"},
		{Name: "reviewer", Tags: []string{"r"}, Account: "sub", Checkouts: true},
	}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	n := newTask("r")
	n.Profile = "reviewer"
	n.Attachments.Checkout = "pull/7/head"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Equal(t, "reviewer-a", get(t, s, tk.ID).Assignee, "the free running agent is passed over, and so is the profile with no git source")
	spawned, _ := o.snapshot()
	assert.Equal(t, []string{"operator reviewer -> reviewer-a at pull/7/head"}, spawned)
	assert.Empty(t, fleet.sent("bee"))
}

func TestATaskWithACheckoutWaitsWhereNoLaunchProfileChecksOut(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	n := newTask("r")
	n.Attachments.Checkout = "pull/7/head"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Empty(t, got.Assignee)
	spawned, _ := o.snapshot()
	assert.Empty(t, spawned)
	require.NotEmpty(t, got.Log)
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "it checks out pull/7/head, so it runs only on an agent started for it; the selected profile has no git source with a dir")
}

func TestATaskChecksOutOnlyARef(t *testing.T) {
	s, _ := service(t, grants{"operator": {tagGrant("operator", "r")}})
	for _, bad := range []string{"a:b", "--upload-pack=x", "main..dev", "a b"} {
		n := newTask("r")
		n.Attachments.Checkout = bad
		_, err := s.Create(context.Background(), access.Operator, n)
		assert.Error(t, err, bad)
	}
}

// TestARunningAgentThatLacksASecretsPlaceholderIsNotGivenItsTask pins that a
// task whose secret is put into calls goes to a running agent only if its
// process holds the placeholder: one that came to carry the secret's tag after
// it started waits for its next start, and a stopped one starts with it.
func TestARunningAgentThatLacksASecretsPlaceholderIsNotGivenItsTask(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Profile: "writer", Name: "a-late", Tags: []string{"r", "vault"}, Account: "sub", Running: true},
	}}
	d, s := oneOffDispatcher(t, opGrants("r", "vault"), fleet, headroomOf{"sub": true}, &fakeOneOffs{})
	d.Injected = func(string) (string, []string, bool) { return "ACME_TOKEN", []string{"api.acme.example"}, true }
	held := map[string]bool{}
	d.Holds = func(agent, secret string) bool { return held[agent] && secret == "report-api" }
	s.SecretTags = func(string) []string { return []string{"vault"} }
	n := newTask("r", "vault")
	n.Attachments.Secret = "report-api"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)

	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Empty(t, got.Assignee, "a-late carries vault but started before it did")
	assert.Equal(t, "waiting: every agent that could run it came to carry a tag of its secret report-api after it started, so none holds its placeholder: it runs on one once that one starts again; the selected profile is unavailable", got.Log[len(got.Log)-1].Text)

	fleet.candidates = append(fleet.candidates, Candidate{Profile: "writer", Name: "b-stopped", Tags: []string{"r", "vault"}, Account: "sub"})
	d.Pass(context.Background())
	assert.Equal(t, "b-stopped", get(t, s, tk.ID).Assignee, "a stopped agent is given its placeholder as it starts")
}

// TestAHeldPlaceholderLetsARunningAgentTakeTheTask pins the other side: the
// running agent whose process holds the placeholder takes the task.
func TestAHeldPlaceholderLetsARunningAgentTakeTheTask(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "a", Tags: []string{"r", "vault"}, Account: "sub", Running: true}}}
	d, s := oneOffDispatcher(t, opGrants("r", "vault"), fleet, headroomOf{"sub": true}, &fakeOneOffs{})
	d.Injected = func(string) (string, []string, bool) { return "ACME_TOKEN", []string{"api.acme.example"}, true }
	d.Holds = func(agent, secret string) bool { return agent == "a" && secret == "report-api" }
	s.SecretTags = func(string) []string { return []string{"vault"} }
	n := newTask("r", "vault")
	n.Attachments.Secret = "report-api"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	d.Pass(context.Background())
	assert.Equal(t, "a", get(t, s, tk.ID).Assignee)
}
