package access

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTheOperatorHoldsEveryTag(t *testing.T) {
	h := Holder{Auth: Matrix{Grants: grantList{}}}
	assert.True(t, h.Holds(Operator, Spawn, "anything"), "holding is about giving: the operator holds every tag with no grant")
	assert.True(t, h.Holds(Operator, Route, "ha"))
	assert.False(t, Allowed(h.Auth, Operator, Route, AgentResource("", []string{"ha"})), "while reaching stays by grant")
}

func TestAnAgentHoldsATagOnlyWhenItCarriesItAndIsGrantedIt(t *testing.T) {
	carries := map[string][]string{"a": {"ha", "opus"}}
	gs := grantList{
		{Subject: Agent("a"), Kind: ResourceAgent, Tag: "ha"},
		{Subject: Agent("a"), Kind: ResourceAgent, Tag: "deploy"},
	}
	h := Holder{Auth: Matrix{Grants: gs}, Carries: func(n string) []string { return carries[n] }}

	assert.True(t, h.Holds(Agent("a"), Spawn, "ha"), "carried and granted")
	assert.False(t, h.Holds(Agent("a"), Spawn, "opus"), "carried but not granted: it may use it, not give it")
	assert.False(t, h.Holds(Agent("a"), Spawn, "deploy"), "granted but not carried: never wider than its own tags")
	assert.False(t, h.Holds(Agent("b"), Spawn, "ha"), "an agent that carries nothing holds nothing")

	tag, missing := h.Unheld(Agent("a"), Spawn, []string{"ha", "opus"})
	assert.True(t, missing, "one held tag never stands in for the others")
	assert.Equal(t, "opus", tag)
	_, missing = h.Unheld(Agent("a"), Spawn, []string{"ha"})
	assert.False(t, missing)

	assert.False(t, Holder{Auth: Matrix{Grants: gs}}.Holds(Agent("a"), Spawn, "ha"), "no carried tags known: closed")
	assert.False(t, h.Holds(Subject{}, Spawn, "ha"), "nobody holds nothing")
}

func TestPeopleHoldOnlyTheirTagsUnlessAdmin(t *testing.T) {
	h := Holder{Policy: TagPolicy{Person: func(name string) (bool, []string) { return name == "admin", []string{"books"} }}}
	assert.True(t, h.Holds(Person("admin"), Spawn, "other"))
	assert.True(t, h.Holds(Person("reader"), Spawn, "books"))
	assert.False(t, h.Holds(Person("reader"), Route, "other"))
}
