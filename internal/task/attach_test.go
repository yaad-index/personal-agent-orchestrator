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

func TestATaskWithASecretRunsOnlyOnAOneOffStartedWithIt(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	n := newTask("r")
	n.Attachments.Secret = "report-api"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Equal(t, "writer-a", get(t, s, tk.ID).Assignee, "the free running agent is passed over")
	spawned, _ := o.snapshot()
	assert.Equal(t, []string{"operator writer -> writer-a with report-api"}, spawned)
	assert.Empty(t, fleet.sent("bee"))
}

func TestAOneOffsBriefNamesTheFileItsSecretIsIn(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	d.SecretPath = func(agent, secret string) (string, error) { return "/run-secrets/" + agent + "/" + secret, nil }
	n := newTask("r")
	n.Attachments.Secret = "report-api"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	require.Eventually(t, func() bool { return len(fleet.sent("writer-a")) == 1 }, 5*time.Second, 10*time.Millisecond)
	assert.Contains(t, fleet.sent("writer-a")[0], "the file /run-secrets/writer-a/report-api")
}

func TestAOneOffsBriefNamesThePlaceholderOfAnInjectedSecret(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	d.SecretPath = func(agent, secret string) (string, error) { return "/run-secrets/" + agent + "/" + secret, nil }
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
	assert.NotContains(t, brief, "/run-secrets/", "an injected secret has no file to name")
	assert.NotContains(t, brief, "file-reading tool")
}

func TestASecretTaskWithNoRecipeWaitsAndSaysWhy(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	n := newTask("r")
	n.Attachments.Secret = "report-api"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status)
	assert.Equal(t, "waiting: it names a secret, so it runs only on an agent started for it", got.Log[len(got.Log)-1].Text)
}

func TestAnAttachedProxiedToolNarrowsTheAgentsAndGrantsNothing(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Name: "a-without", Tags: []string{"r"}, Account: "sub", Running: true},
		{Name: "b-with", Tags: []string{"r"}, Account: "sub"},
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
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	d.Tools = toolReach{"search__query": nil}
	n := newTask("r")
	n.Attachments.Tools = []string{"search__query"}
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status)
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "every recipe that carries its tags is excluded: none reaches the attached tool search__query")
	spawned, _ := o.snapshot()
	assert.Empty(t, spawned)
}

func TestAOneOffIsStartedForAProxiedToolItsTasksTagsCarry(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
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

// TestAOneOffReachesAToolItsRecipesTagCarries pins ADR-0068 point 6: a one-off
// carries its recipe's tags as well as its task's, so a recipe whose own tag
// carries the attached tool may start it, once it carries the task's too
// (ADR-0107).
func TestAOneOffReachesAToolItsRecipesTagCarries(t *testing.T) {
	o := &fakeOneOffs{recipes: []Recipe{{Name: "a-plain", Tags: []string{"r"}, Account: "sub"}, {Name: "b-search", Tags: []string{"r", "search"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r", "search"), &fakeFleet{}, headroomOf{"sub": true}, o)
	d.Tools = toolReach{"search__query": {"#search"}}
	n := newTask("r")
	n.Attachments.Tools = []string{"search__query"}
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	spawned, _ := o.snapshot()
	assert.Equal(t, []string{"operator b-search -> b-search-a"}, spawned, "a-plain carries less beside the task's tags but reaches no search tool")
}

func TestATaskWithASecretAndAProxiedToolIsRefusedAtCreate(t *testing.T) {
	s, _ := service(t, grants{"operator": {tagGrant("operator", "r")}})
	s.Proxied = func(tool string) bool { return tool == "search__query" }
	n := newTask("r")
	n.Attachments.Secret = "report-api"
	n.Attachments.Tools = []string{"Read", "search__query"}
	_, err := s.Create(context.Background(), access.Operator, n)
	require.ErrorIs(t, err, ErrBadRequest)
	assert.Contains(t, err.Error(), "cannot reach the proxied tool search__query")

	n.Attachments.Tools = []string{"Read"}
	_, err = s.Create(context.Background(), access.Operator, n)
	assert.NoError(t, err, "a secret with tools pao does not proxy is fine")
	n.Attachments.Secret, n.Attachments.Tools = "", []string{"search__query"}
	_, err = s.Create(context.Background(), access.Operator, n)
	assert.NoError(t, err, "and so is a proxied tool without a secret")
}

func secretOneOff(t *testing.T, o *fakeOneOffs) (*Dispatcher, *Service, Task, *[]string) {
	t.Helper()
	fleet := &fakeFleet{}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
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
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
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
	assert.Empty(t, *warned)
}

func TestATranscriptThatCannotBeRemovedIsLoggedAndToldToTheOperator(t *testing.T) {
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}, forgetErr: errors.New("no transcript at /x")}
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
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Empty(t, get(t, s, tk.ID).Transcript, "recorded only for a run with a secret")
	_, err := s.Report(context.Background(), access.Agent("writer-a"), tk.ID, Report{Status: Done})
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Removed })
	o.mu.Lock()
	defer o.mu.Unlock()
	assert.Empty(t, o.forgot)
}

func TestATaskWithACheckoutRunsOnlyOnAOneOffFromARecipeThatChecksOut(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	o := &fakeOneOffs{recipes: []Recipe{
		{Name: "aaa-files", Tags: []string{"r"}, Account: "sub"},
		{Name: "reviewer", Tags: []string{"r"}, Account: "sub", Checkouts: true},
	}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	n := newTask("r")
	n.Attachments.Checkout = "pull/7/head"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Equal(t, "reviewer-a", get(t, s, tk.ID).Assignee, "the free running agent is passed over, and so is the recipe with no git source")
	spawned, _ := o.snapshot()
	assert.Equal(t, []string{"operator reviewer -> reviewer-a at pull/7/head"}, spawned)
	assert.Empty(t, fleet.sent("bee"))
}

func TestATaskWithACheckoutWaitsWhereNoRecipeChecksOut(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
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
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "it checks out pull/7/head, so it runs only on an agent started for it; every recipe that carries its tags is excluded: none can check out pull/7/head: none has a git source with a dir")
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
