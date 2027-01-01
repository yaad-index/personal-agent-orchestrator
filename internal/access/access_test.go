package access

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var allActions = []Action{List, ListLaunchProfiles, Route, Spawn, Kill, ReadHarvest, Watch, Lifecycle}

func TestOperatorOnlyAllowsTheOperatorAndNoOneElse(t *testing.T) {
	var a Authorizer = OperatorOnly{}
	r := AgentResource("t", []string{"x"})
	for _, act := range allActions {
		assert.True(t, a.Allow(Operator, act, r), "operator %s", act)
		assert.False(t, a.Allow(Agent("other"), act, r), "agent %s", act)
		assert.False(t, a.Allow(Agent("t"), act, r), "an agent on itself %s", act)
	}
}

func TestTheZeroSubjectIsNobody(t *testing.T) {
	assert.False(t, OperatorOnly{}.Allow(Subject{}, Kill, Resource{}))
	assert.False(t, OperatorOnly{}.Allow(Subject{Name: "operator"}, Kill, Resource{}), "a name does not make an operator")
	assert.False(t, Matrix{Grants: grantList{{Subject: Subject{}, Kind: ResourceAgent, Tag: "x"}}}.Allow(Subject{}, Kill, AgentResource("a", []string{"x"})))
}

func TestNilAuthorizerIsClosed(t *testing.T) {
	assert.True(t, Allowed(nil, Operator, Kill, Resource{}))
	assert.False(t, Allowed(nil, Agent("a"), Kill, Resource{}), "no authorizer means agents are denied, not allowed")
}

type allowAll struct{}

func (allowAll) Allow(Subject, Action, Resource) bool { return true }

func TestAllowedUsesTheGivenAuthorizer(t *testing.T) {
	assert.True(t, Allowed(allowAll{}, Agent("a"), ReadHarvest, Resource{}))
}

type grantList []Grant

func (l grantList) Of(s Subject) []Grant {
	var out []Grant
	for _, g := range l {
		if g.Subject == s {
			out = append(out, g)
		}
	}
	return out
}

func TestAnAgentReachesOnlyWhatACellOrATagScopeGrantsIt(t *testing.T) {
	m := Matrix{Grants: grantList{
		{Subject: Agent("a"), Kind: ResourceAgent, Name: "b"},
		{Subject: Agent("a"), Kind: ResourceAgent, Tag: "team"},
		{Subject: Agent("z"), Kind: ResourceAgent, Name: "secret"},
	}}
	for _, act := range allActions {
		assert.True(t, m.Allow(Agent("a"), act, AgentResource("b", nil)), "a cell, %s", act)
		assert.True(t, m.Allow(Agent("a"), act, AgentResource("c", []string{"x", "team"})), "a tag scope, %s", act)
		assert.False(t, m.Allow(Agent("a"), act, AgentResource("d", []string{"x"})), "nothing grants d, %s", act)
		assert.False(t, m.Allow(Agent("a"), act, AgentResource("secret", nil)), "another subject's grant is not a's, %s", act)
		assert.False(t, m.Allow(Agent("a"), act, AgentResource("a", nil)), "not even itself without a grant, %s", act)
		assert.False(t, m.Allow(Agent("b"), act, AgentResource("b", nil)), "a grant is one way, %s", act)
	}
}

func TestACellNeedsANamedResourceAndAKindMatches(t *testing.T) {
	m := Matrix{Grants: grantList{
		{Subject: Agent("a"), Kind: ResourceAgent, Name: "b"},
		{Subject: Agent("a"), Kind: "tool", Tag: "team"},
	}}
	assert.False(t, m.Allow(Agent("a"), ListLaunchProfiles, AgentResource("", []string{"team"})), "a cell does not cover an unnamed resource, and a tool scope is not an agent scope")
	assert.False(t, m.Allow(Agent("a"), Route, Resource{Kind: "tool", Name: "b"}), "an agent cell is not a tool cell")
}

func TestWithoutGrantsNobodyIsAllowedTheOperatorIncluded(t *testing.T) {
	for _, m := range []Matrix{{}, {Grants: grantList{}}} {
		for _, act := range allActions {
			assert.False(t, m.Allow(Agent("a"), act, AgentResource("b", []string{"t"})))
			assert.False(t, m.Allow(Operator, act, AgentResource("b", []string{"t"})), "no blanket access, the operator included (ADR-0012 point 2)")
		}
	}
}

func TestTheOperatorReachesWhatItsGrantsCover(t *testing.T) {
	m := Matrix{Grants: grantList{
		{Subject: Operator, Kind: ResourceAgent, Tag: "home"},
		{Subject: Operator, Kind: ResourceAgent, Name: "solo"},
		{Subject: Agent("a"), Kind: ResourceAgent, Name: "private"},
	}}
	for _, act := range allActions {
		assert.True(t, m.Allow(Operator, act, AgentResource("x", []string{"home"})), "tag scope, %s", act)
		assert.True(t, m.Allow(Operator, act, AgentResource("solo", nil)), "cell, %s", act)
		assert.False(t, m.Allow(Operator, act, AgentResource("private", nil)), "an agent's grant is not the operator's, %s", act)
	}
}

func TestSubjectsRoundTripAndBadOnesAreRefused(t *testing.T) {
	for _, s := range []Subject{Operator, Agent("bee")} {
		got, err := ParseSubject(s.String())
		require.NoError(t, err)
		assert.Equal(t, s, got)
	}
	for _, bad := range []string{"", "agent:", "bee", "agent:a b", "agent:a:b", "Operator"} {
		_, err := ParseSubject(bad)
		assert.Error(t, err, bad)
	}
}

func TestAGrantNamesOneResourceOrOneTag(t *testing.T) {
	for _, ok := range []Grant{
		{Subject: Agent("a"), Kind: ResourceAgent, Name: "b"},
		{Subject: Agent("a"), Kind: ResourceTool, Name: "search__query"},
		{Subject: Operator, Kind: ResourceTool, Tag: "research"},
	} {
		assert.NoError(t, ok.Validate())
	}
	for name, g := range map[string]Grant{
		"both":       {Subject: Agent("a"), Kind: ResourceAgent, Name: "b", Tag: "t"},
		"neither":    {Subject: Agent("a"), Kind: ResourceAgent},
		"no subject": {Kind: ResourceAgent, Name: "b"},
		"no name":    {Subject: Agent(""), Kind: ResourceAgent, Name: "b"},
		"other kind": {Subject: Agent("a"), Kind: "channel", Name: "b"},
		"space":      {Subject: Agent("a"), Kind: ResourceAgent, Tag: "a b"},
	} {
		assert.Error(t, g.Validate(), name)
	}
}

func TestAToolGrantReachesToolsAndAnAgentGrantReachesAgents(t *testing.T) {
	m := Matrix{Grants: grantList{
		{Subject: Agent("a"), Kind: ResourceTool, Tag: "research"},
		{Subject: Agent("a"), Kind: ResourceTool, Name: "files__read"},
		{Subject: Agent("a"), Kind: ResourceAgent, Name: "files__read"},
	}}
	assert.True(t, m.Allow(Agent("a"), Route, ToolResource("search__query", []string{"research"})))
	assert.True(t, m.Allow(Agent("a"), Route, ToolResource("files__read", nil)))
	assert.False(t, m.Allow(Agent("a"), Route, ToolResource("files__write", nil)))
	assert.False(t, m.Allow(Agent("a"), Route, AgentResource("x", []string{"research"})), "a tool scope is not an agent scope")
	assert.False(t, m.Allow(Agent("b"), Route, ToolResource("files__read", nil)))
}

func TestTheSubjectThatLaunchedAnAgentReachesItAndNothingElseByThat(t *testing.T) {
	launched := map[string]Subject{"tmp-a": Operator, "tmp-b": Agent("boss")}
	m := Matrix{Grants: grantList{}, Launched: func(s Subject, agent string) bool { return launched[agent] == s }}
	for _, act := range []Action{Route, Kill, Watch, List} {
		assert.True(t, m.Allow(Operator, act, AgentResource("tmp-a", []string{"x"})), act)
		assert.True(t, m.Allow(Agent("boss"), act, AgentResource("tmp-b", nil)), act)
	}
	assert.False(t, m.Allow(Operator, Route, AgentResource("tmp-b", nil)), "another launcher's agent")
	assert.False(t, m.Allow(Agent("boss"), Route, AgentResource("tmp-a", nil)))
	assert.False(t, m.Allow(Operator, Route, AgentResource("configured", nil)), "no grant, not launched: still no blanket access")
	assert.False(t, m.Allow(Operator, CallTool, ToolResource("tmp-a", nil)), "a tool of the same name is not the agent")
	delete(launched, "tmp-a")
	assert.False(t, m.Allow(Operator, Route, AgentResource("tmp-a", nil)), "gone with the agent")
}

func TestPersonReachUsesOnlyCurrentTags(t *testing.T) {
	p := Person("p")
	tags := []string{"team", "root"}
	m := Matrix{Policy: TagPolicy{Person: func(string) (bool, []string) { return false, tags }, AdminOnly: func(tag string) bool { return tag == "root" }},
		Grants:   grantList{{Subject: p, Kind: ResourceAgent, Name: "a"}, {Subject: p, Kind: ResourceTool, Name: "read"}},
		Launched: func(Subject, string) bool { return true }}
	m.AgentUser = func(name string) string {
		if name == "a" {
			return "p"
		}
		return "other"
	}
	m.ProfileTag = func(name string) bool { return name != "plain" }
	for _, name := range []string{"team", "plain"} {
		assert.True(t, m.Allow(p, ListLaunchProfiles, AgentResource(name, nil)))
	}
	for _, name := range []string{"root", "private", ""} {
		assert.False(t, m.Allow(p, ListLaunchProfiles, AgentResource(name, nil)))
	}
	for _, act := range []Action{List, Route, Watch, Kill, Lifecycle, ReadHarvest} {
		assert.False(t, m.Allow(p, act, AgentResource("other", tags)))
		assert.True(t, m.Allow(p, act, AgentResource("a", tags)))
	}
	assert.False(t, m.Allow(p, Route, AgentResource("a", nil)))
	for _, act := range []Action{Kill, Lifecycle, ReadHarvest} {
		assert.False(t, m.Allow(p, act, AgentResource("a", []string{"private"})))
	}
	for _, act := range []Action{CallTool, Spawn} {
		assert.False(t, m.Allow(p, act, AgentResource("a", []string{"team"})))
	}
	{
		r := ToolResource("read", []string{"team"})
		assert.True(t, m.Allow(p, List, r))
		r.Tags = []string{"root"}
		assert.False(t, m.Allow(p, List, r))
		r.Tags = nil
		assert.False(t, m.Allow(p, List, r))
	}
	assert.Equal(t, []string{"team"}, VisibleTags(m, p, []string{"team", "root", "private"}))
	tags = nil
	assert.True(t, m.Allow(p, List, AgentResource("a", nil)))
	assert.False(t, m.Allow(p, Route, AgentResource("a", []string{"team"})))
	assert.False(t, m.Allow(p, ListLaunchProfiles, AgentResource("plain", nil)))
	assert.False(t, m.Allow(p, CallTool, ToolResource("read", []string{"team"})))
}
