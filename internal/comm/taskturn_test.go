package comm

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// teamSetup is permissionSetup with agent a on alice's group team as well,
// and no agent on bob's channel, so it may show a's words.
func teamSetup(t *testing.T) (*Layer, *fakeIdentity, map[string]*convChannel) {
	t.Helper()
	l, id, chs := permissionSetup(t)
	l.SetDefaults(mapDefaults{"chat": "a", "team": "a"})
	return l, id, chs
}

// inTeam is alice's message to agent a in her group: it makes the group the
// origin of a's turn.
func inTeam(t *testing.T, l *Layer, text string) {
	t.Helper()
	fromChat(t, l, ChannelInbound{Channel: "team", Group: true, Conversation: "-5", Sender: "op", Text: text, Raw: text, Target: byName("a")})
}

func forTask(t *testing.T, l *Layer, agent string, owner access.Subject) {
	t.Helper()
	for _, r := range l.DeliverForTask(context.Background(), core.Profile{Name: agent}, core.Message{Sender: "pao", Text: "your task"}, owner) {
		require.NoError(t, r.Err)
	}
}

func sayAs(t *testing.T, l *Layer, agent, text string) {
	t.Helper()
	_, err := l.Send(context.Background(), agent, core.Message{Sender: agent, Kind: core.MessageContent, Text: text})
	require.NoError(t, err)
}

// What an agent says in a task's turn goes to the task's owner, not into the
// conversation that last spoke to the agent, though that is a group (ADR-0088).
func TestATaskTurnAnswersItsOwnerNotTheConversationThatSpokeLast(t *testing.T) {
	l, _, chs := teamSetup(t)
	local := &recChannel{name: "local"}
	l.AddChannel(local)

	inTeam(t, l, "hi")
	sayAs(t, l, "a", "hello group")
	assert.Equal(t, map[string]map[string][]string{"team": {"-5": {"hello group"}}}, taken(chs), "a reply goes to the group it was asked in")
	assert.Empty(t, local.texts())

	forTask(t, l, "a", access.Operator)
	sayAs(t, l, "a", "the task's result")
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"the task's result"}}}, taken(chs),
		"the operator's one channel, privately; never the group that spoke last")
	assert.Equal(t, []string{"the task's result"}, local.texts(), "and the channel no one owns, the node's own record")

	inTeam(t, l, "again")
	sayAs(t, l, "a", "back in the group")
	assert.Equal(t, map[string]map[string][]string{"team": {"-5": {"back in the group"}}}, taken(chs), "a message from a channel ends the task's turn")
}

// A task an agent owns is for the user that agent belongs to, alone; a task
// of an agent of no user is the operators'.
func TestATaskTurnIsForTheUserOfTheAgentThatOwnsTheTask(t *testing.T) {
	l, id, chs := permissionSetup(t)
	l.SetDefaults(mapDefaults{"chat": "a"})
	r := l.router.(*fakeRouter)
	r.agents["c"] = []string{"c"}

	forTask(t, l, "c", access.Agent("b"))
	sayAs(t, l, "c", "not shown")
	assert.Empty(t, taken(chs), "bob is no operator, so his conversation is not shown an agent's words; and the operators are not who it is for")

	id.operators["bob"] = true
	forTask(t, l, "c", access.Agent("b"))
	sayAs(t, l, "c", "for bob")
	assert.Equal(t, map[string]map[string][]string{"bobdm": {"pb": {"for bob"}}}, taken(chs),
		"bob's channel alone: not alice's")
	id.operators["bob"] = false

	forTask(t, l, "c", access.Agent("c"))
	sayAs(t, l, "c", "for the operators")
	assert.Equal(t, map[string]map[string][]string{"team": {"-5": {"for the operators"}}}, taken(chs),
		"an agent of no user: the operator alice, in the first of her channels that shows c's words")

	forTask(t, l, "c", access.Subject{})
	sayAs(t, l, "c", "no one's")
	assert.Equal(t, map[string]map[string][]string{"team": {"-5": {"no one's"}}}, taken(chs), "an owner that is no subject is the operators'")
}

// Where the person a task is for has no channel that shows the agent's words,
// they go to no one else's.
func TestATaskTurnGoesToNoOneElseWhereItsPersonHasNoChannelForIt(t *testing.T) {
	l, _, chs := permissionSetup(t)
	forTask(t, l, "a", access.Agent("b"))
	sayAs(t, l, "a", "nowhere")
	assert.Empty(t, taken(chs), "bob's only channel is b's, which never shows a's words; and alice is not who it is for")
}

// A delivery that fails starts no turn: the agent's turn is as it was, a
// task's or a conversation's.
func TestAFailedDeliveryLeavesTheTurnAsItWas(t *testing.T) {
	l, id, chs := teamSetup(t)
	id.operators["bob"] = true
	r := l.router.(*fakeRouter)

	inTeam(t, l, "hi")
	r.fail = map[string]error{"a": errors.New("down")}
	results := l.DeliverForTask(context.Background(), core.Profile{Name: "a"}, core.Message{Sender: "pao", Text: "your task"}, access.Operator)
	require.Len(t, results, 1)
	require.Error(t, results[0].Err)
	r.fail = nil
	sayAs(t, l, "a", "still the group")
	assert.Equal(t, map[string]map[string][]string{"team": {"-5": {"still the group"}}}, taken(chs), "the task's message was never read")

	forTask(t, l, "a", access.Agent("b"))
	r.fail = map[string]error{"a": errors.New("down")}
	_, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "team", Group: true, Conversation: "-5", Sender: "op", Text: "lost", Raw: "lost", Target: byName("a")})
	require.NoError(t, err)
	r.fail = nil
	sayAs(t, l, "a", "still the task's")
	assert.Equal(t, map[string]map[string][]string{"bobdm": {"pb": {"still the task's"}}}, taken(chs),
		"a message from a channel that was never read leaves the task's turn")

	forTask(t, l, "a", access.Operator)
	results = l.DeliverForTask(context.Background(), core.Profile{Name: "a"}, core.Message{Sender: "pao", Text: "another"}, access.Agent("b"))
	require.NoError(t, results[0].Err)
	inTeam(t, l, "now")
	r.fail = map[string]error{"a": errors.New("down")}
	results = l.DeliverForTask(context.Background(), core.Profile{Name: "a"}, core.Message{Sender: "pao", Text: "lost"}, access.Agent("b"))
	require.Error(t, results[0].Err)
	r.fail = nil
	sayAs(t, l, "a", "the group's")
	assert.Equal(t, map[string]map[string][]string{"team": {"-5": {"the group's"}}}, taken(chs), "a failed task's message leaves the conversation's turn")
}

// A task's turn has no one to propose to: a proposal is never put into the
// conversation that spoke to the agent before the task.
func TestATaskTurnHasNoOneToProposeTo(t *testing.T) {
	l, _, chs := teamSetup(t)
	inTeam(t, l, "hi")
	forTask(t, l, "a", access.Operator)
	_, err := l.Propose(context.Background(), "a", core.Message{Sender: "pao", Text: "remember this?"})
	require.Error(t, err)
	assert.Empty(t, taken(chs))
}

// A turn that moved while a delivery was on its way is left as it is when
// that delivery fails: a task's turn begun meanwhile by a failed message from
// a channel, and a conversation's begun meanwhile by a failed task message.
func TestAFailedDeliveryLeavesATurnBegunMeanwhile(t *testing.T) {
	l, id, chs := teamSetup(t)
	id.operators["bob"] = true
	r := l.router.(*fakeRouter)

	taskMeanwhile := func(core.Message) {
		l.mu.Lock()
		l.turnSeq++
		delete(l.origins, "a")
		l.tasked["a"] = taskTurn{people: []string{"bob"}, seq: l.turnSeq}
		l.mu.Unlock()
	}
	for _, source := range []string{"team", "b"} {
		inTeam(t, l, "hi")
		r.fail, r.atRoute = map[string]error{"a": errors.New("down")}, taskMeanwhile
		_, err := l.Receive(context.Background(), Inbound{Source: source, Conversation: "-5", Sender: "op", Text: "lost", Target: byName("a")})
		require.NoError(t, err)
		r.fail, r.atRoute = nil, nil
		sayAs(t, l, "a", "the task's")
		assert.Equal(t, map[string]map[string][]string{"bobdm": {"pb": {"the task's"}}}, taken(chs), "from %s: the task's turn begun meanwhile stands", source)
	}

	r.fail = map[string]error{"a": errors.New("down")}
	r.atRoute = func(core.Message) {
		l.mu.Lock()
		delete(l.tasked, "a")
		l.origins["a"] = turn{at: origin{channel: "team", conversation: "-5"}, requester: "alice"}
		l.mu.Unlock()
	}
	results := l.DeliverForTask(context.Background(), core.Profile{Name: "a"}, core.Message{Sender: "pao", Text: "lost"}, access.Operator)
	require.Error(t, results[0].Err)
	r.fail, r.atRoute = nil, nil
	sayAs(t, l, "a", "the group's")
	assert.Equal(t, map[string]map[string][]string{"team": {"-5": {"the group's"}}}, taken(chs), "the conversation's turn begun meanwhile stands")
}
