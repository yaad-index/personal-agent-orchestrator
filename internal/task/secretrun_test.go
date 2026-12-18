package task

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

// fakeSecrets puts secrets into running agents' calls: ready names the agents
// that can be given one.
type fakeSecrets struct {
	mu        sync.Mutex
	ready     map[string]bool
	attachErr error
	in        map[string]string // agent -> secret
	log       []string
}

func (f *fakeSecrets) Ready(agent, _ string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ready[agent]
}

func (f *fakeSecrets) Attach(agent, secret string) (string, []string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.attachErr != nil {
		return "", nil, f.attachErr
	}
	if f.in == nil {
		f.in = map[string]string{}
	}
	f.in[agent] = secret
	f.log = append(f.log, "attach "+agent+" "+secret)
	return "pao-placeholder-x", []string{"api.example.org"}, nil
}

func (f *fakeSecrets) Detach(agent, secret string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.in, agent)
	f.log = append(f.log, "detach "+agent+" "+secret)
	return nil
}

func (f *fakeSecrets) events() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.log...)
}

func secretTask(t *testing.T, s *Service, tags ...string) Task {
	t.Helper()
	n := newTask(tags...)
	n.Attachments.Secret = "report-api"
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	return tk
}

// TestASecretTaskGoesToARunningAgentCarryingItsTags pins ADR-0109 point 1: a
// task naming a secret is delivered to a free running agent that carries its
// tags and the secret's, with the secret put into its calls, and no one-off
// is started.
func TestASecretTaskGoesToARunningAgentCarryingItsTags(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Name: "a-busy", Tags: []string{"r", "vault"}, Account: "sub", Running: true},
		{Name: "b-free", Tags: []string{"r", "vault"}, Account: "sub", Running: true},
		{Name: "c-free", Tags: []string{"r", "vault"}, Account: "sub", Running: true},
	}}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r", "vault"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r", "vault"), fleet, headroomOf{"sub": true}, o)
	sec := &fakeSecrets{ready: map[string]bool{"a-busy": true, "b-free": true, "c-free": true}}
	d.Secrets = sec
	s.SecretTags = func(string) []string { return []string{"vault"} }
	busy := create(t, s, access.Operator, "r", "vault")
	d.Pass(context.Background())
	require.Equal(t, "a-busy", get(t, s, busy.ID).Assignee)

	tk := secretTask(t, s, "r", "vault")
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, "b-free", got.Assignee, "the first free matching agent")
	assert.False(t, got.OneOff)
	spawned, _ := o.snapshot()
	assert.Empty(t, spawned, "no one-off for a task a running agent can take")
	require.Len(t, fleet.sent("b-free"), 1)
	brief := fleet.sent("b-free")[0]
	assert.Contains(t, brief, "Secret: report-api. Use pao-placeholder-x as the credential in your requests to api.example.org")
	assert.Equal(t, []string{"attach b-free report-api"}, sec.events())

	_, err := s.Cancel(context.Background(), access.Operator, tk.ID, "")
	require.NoError(t, err)
	d.Pass(context.Background())
	assert.Equal(t, []string{"attach b-free report-api", "detach b-free report-api"}, sec.events(), "taken out of its calls once the task is over")
	_, killed := o.snapshot()
	assert.Empty(t, killed, "a running agent is never torn down for it (ADR-0109 point 3)")
	d.Pass(context.Background())
	assert.Len(t, sec.events(), 2, "taken out once")
}

// TestASecretTaskFallsToAOneOffWhenNoRunningAgentCanTakeIt pins ADR-0109
// point 3: the one-off is the fallback.
func TestASecretTaskFallsToAOneOffWhenNoRunningAgentCanTakeIt(t *testing.T) {
	for name, c := range map[string]struct {
		cand  Candidate
		ready bool
		// after are the secret's tags once the task is made, when they change.
		after []string
	}{
		"it carries none of the secret's tags": {Candidate{Name: "bee", Tags: []string{"r", "vault"}, Account: "sub", Running: true}, true, []string{"other"}},
		"it is not running":                    {Candidate{Name: "bee", Tags: []string{"r", "vault"}, Account: "sub"}, true, nil},
		"it cannot be given it":                {Candidate{Name: "bee", Tags: []string{"r", "vault"}, Account: "sub", Running: true}, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			fleet := &fakeFleet{candidates: []Candidate{c.cand}}
			o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r", "vault", "other"}, Account: "sub"}}}
			d, s := oneOffDispatcher(t, opGrants("r", "vault", "other"), fleet, headroomOf{"sub": true}, o)
			sec := &fakeSecrets{ready: map[string]bool{"bee": c.ready}}
			d.Secrets = sec
			s.SecretTags = func(string) []string { return []string{"vault"} }
			tk := secretTask(t, s, "r", "vault")
			if c.after != nil {
				s.SecretTags = func(string) []string { return c.after }
			}
			passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
			assert.Equal(t, "writer-a", get(t, s, tk.ID).Assignee)
			spawned, _ := o.snapshot()
			assert.Equal(t, []string{"operator writer -> writer-a with report-api"}, spawned)
			assert.Empty(t, fleet.sent("bee"))
			assert.Empty(t, sec.events())
		})
	}
}

// TestAnUntaggedSecretNeedsNoTagOnTheRunningAgent: a secret that lists no
// tags excludes no agent (ADR-0044 point 2, ADR-0107 point 3).
func TestAnUntaggedSecretNeedsNoTagOnTheRunningAgent(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	d.Secrets = &fakeSecrets{ready: map[string]bool{"bee": true}}
	tk := secretTask(t, s, "r")
	d.Pass(context.Background())
	assert.Equal(t, "bee", get(t, s, tk.ID).Assignee)
}

// TestWithoutSecretsASecretTaskStillRunsOnlyOnAOneOff: a node that cannot put
// a secret into a running agent's calls keeps ADR-0037's rule.
func TestWithoutSecretsASecretTaskStillRunsOnlyOnAOneOff(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	tk := secretTask(t, s, "r")
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Empty(t, got.Assignee)
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "it names a secret, so it runs only on an agent started for it")
}

// TestASecretThatCannotBeAttachedTakesTheTaskBack: the agent is not told of a
// task whose secret it could not be given.
func TestASecretThatCannotBeAttachedTakesTheTaskBack(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	d.Secrets = &fakeSecrets{ready: map[string]bool{"bee": true}, attachErr: errors.New("proxy gone")}
	tk := secretTask(t, s, "r")
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Empty(t, got.Assignee)
	assert.Equal(t, Open, got.Status)
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "its secret could not be put into its calls: proxy gone")
	assert.Empty(t, fleet.sent("bee"))
}

// TestASecretIsTakenOutWhenTheAgentCannotBeTold: a delivery that fails takes
// the secret back out.
func TestASecretIsTakenOutWhenTheAgentCannotBeTold(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}, fail: map[string]error{"bee": errors.New("not ready")}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	sec := &fakeSecrets{ready: map[string]bool{"bee": true}}
	d.Secrets = sec
	tk := secretTask(t, s, "r")
	d.Pass(context.Background())
	assert.Empty(t, get(t, s, tk.ID).Assignee)
	assert.Equal(t, []string{"attach bee report-api", "detach bee report-api"}, sec.events())
}
