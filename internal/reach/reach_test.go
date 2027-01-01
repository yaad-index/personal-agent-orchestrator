package reach

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

type allowEvery struct{}

func (allowEvery) Allow(access.Subject, access.Action, access.Resource) bool { return true }

// A person reaches only their own agents, whatever the matrix allows; the
// admin reaches what the matrix allows; and what no one owns no person reaches.
func TestAPersonReachesOnlyTheirOwnAgents(t *testing.T) {
	agents := map[string]core.Profile{
		"ant":    {Name: "ant", User: "alice", Tags: []string{"shared"}},
		"wasp":   {Name: "wasp", User: "bob", Tags: []string{"shared"}},
		"orphan": {Name: "orphan"},
	}
	a := Agents{Auth: allowEvery{}, Lookup: func(n string) (core.Profile, core.State, bool) {
		p, ok := agents[n]
		return p, core.Running, ok
	}}
	for _, tc := range []struct {
		who   Caller
		agent string
		ok    bool
	}{
		{Person("alice"), "ant", true},
		{Person("alice"), "wasp", false},
		{Person("alice"), "orphan", false},
		{Person(""), "orphan", false},
		{Caller{Person: "alice", Operator: true}, "wasp", true},
		{Admin, "orphan", true},
		{Admin, "ghost", false},
	} {
		_, ok := a.Profile(tc.who.Subject(), access.Route, tc.agent)
		assert.Equal(t, tc.ok, ok, "%+v on %s", tc.who, tc.agent)
	}
	err := a.Agent(Person("alice").Subject(), access.Watch, "wasp")
	require.ErrorIs(t, err, apitypes.ErrNotFound)
	assert.Equal(t, `no agent "wasp"`, err.Error(), "out of reach reads as absent")

	a.Auth = nil
	_, ok := a.Profile(Admin.Subject(), access.Route, "wasp")
	assert.True(t, ok, "no matrix is the operator-only fallback")
	_, ok = a.Profile(Person("alice").Subject(), access.Route, "ant")
	assert.False(t, ok, "which a person does not pass")
}

func TestTheNodesSurfaceActsForTheNodesOwner(t *testing.T) {
	o := Owners{Node: "alice", Channels: []config.Channel{{Name: "chat", Owner: "bob"}}}
	assert.Equal(t, Caller{Person: "alice", Operator: true}, o.Resolve(Admin))
	assert.Equal(t, Person("bob"), o.Resolve(Person("bob")))
	owner, ok := o.Channel("local")
	assert.True(t, ok)
	assert.Equal(t, "alice", owner)
	unknown := apitypes.ErrNotFound
	require.ErrorIs(t, Steers(Caller{Operator: true}, "alice", true, unknown), ErrNoPerson)
	require.ErrorIs(t, Steers(Person("alice"), "bob", true, unknown), unknown)
	require.NoError(t, Steers(Person("bob"), "bob", true, unknown))
}
