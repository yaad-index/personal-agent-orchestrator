package comm

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// permissionSetup is a layer with three channels on the provider tg: alice's
// private chat, alice's group team (-5) and bob's private bobdm. alice is an
// operator, as sender op; bob is not, as sender pb. Agent a is alice's and b
// is bob's; neither has a stderr binding.
func permissionSetup(t *testing.T) (*Layer, *fakeIdentity, map[string]*convChannel) {
	t.Helper()
	l, r, id, _ := chanSetup(t)
	r.agents["b"] = []string{"b"}
	r.agents["c"] = []string{"c"} // of no user
	r.users = map[string]string{"a": "alice", "b": "bob"}
	id.bound = map[string]string{"tg\x00op": "alice", "tg\x00pb": "bob"}
	id.permission = map[string]string{}
	l.SetProviders(map[string]string{"chat": "tg", "team": "tg", "bobdm": "tg"})
	l.SetScopes(map[string]Scope{"chat": {Owner: "alice"}, "team": {Owner: "alice", Conversation: "-5"}, "bobdm": {Owner: "bob"}})
	l.SetGroups(map[string]map[string]Group{"team": {"-5": {Name: "team", Policy: PolicyOperators}}})
	l.SetDefaults(mapDefaults{"chat": "a", "bobdm": "b"})
	chs := map[string]*convChannel{}
	for _, n := range []string{"chat", "team", "bobdm"} {
		chs[n] = &convChannel{name: n, l: l, got: map[string][]string{}}
		l.AddChannel(chs[n])
	}
	return l, id, chs
}

func taken(chs map[string]*convChannel) map[string]map[string][]string {
	out := map[string]map[string][]string{}
	for n, c := range chs {
		if got := c.take(); len(got) > 0 {
			out[n] = got
		}
	}
	return out
}

func TestAnAgentsQuestionGoesToItsUsersPrivateConversationOnceByDefault(t *testing.T) {
	l, _, chs := permissionSetup(t)
	_, err := l.AskAgent(context.Background(), "a", question)
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"allow?"}}}, taken(chs),
		"alice's private conversation, once though two of her channels are on tg; not her group, not bob")
}

func TestAnAgentsQuestionGoesToTheChannelItsUserSet(t *testing.T) {
	l, id, chs := permissionSetup(t)
	id.permission["alice"] = "team"
	_, err := l.AskAgent(context.Background(), "a", question)
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"team": {"-5": {"allow?"}}}, taken(chs), "her group, and not privately")

	id.permission["alice"] = "chat"
	_, err = l.AskAgent(context.Background(), "a", question)
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"allow?"}}}, taken(chs))
}

func TestAPermissionChannelThatIsNotTheUsersOwnIsNotUsed(t *testing.T) {
	l, id, chs := permissionSetup(t)
	for _, ch := range []string{"bobdm", "gone"} {
		id.permission["alice"] = ch
		_, err := l.AskAgent(context.Background(), "a", question)
		require.NoError(t, err)
		assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"allow?"}}}, taken(chs), "%s: her private conversation instead", ch)
	}
}

func TestAQuestionAboutAnAgentOfANonOperatorStillReachesTheOperator(t *testing.T) {
	l, _, chs := permissionSetup(t)
	_, err := l.AskAgent(context.Background(), "b", question)
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"allow?"}}}, taken(chs),
		"the operator, who answers it, privately and once; never bob, who may not answer it")
}

// twoProviders is permissionSetup with a second provider, dc, that carries
// alice's private channel dcdm too: she is reached through two services.
func twoProviders(t *testing.T) (*Layer, *fakeIdentity, map[string]*convChannel) {
	t.Helper()
	l, id, chs := permissionSetup(t)
	id.bound["dc\x00od"] = "alice"
	l.SetProviders(map[string]string{"chat": "tg", "team": "tg", "bobdm": "tg", "dcdm": "dc"})
	l.SetScopes(map[string]Scope{"chat": {Owner: "alice"}, "team": {Owner: "alice", Conversation: "-5"}, "bobdm": {Owner: "bob"}, "dcdm": {Owner: "alice"}})
	chs["dcdm"] = &convChannel{name: "dcdm", l: l, got: map[string][]string{}}
	l.AddChannel(chs["dcdm"])
	return l, id, chs
}

func TestAPersonOnTwoServicesIsReachedOnceOnTheFirstOfTheirs(t *testing.T) {
	l, _, chs := twoProviders(t)
	_, err := l.AskAgent(context.Background(), "a", question)
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"allow?"}}}, taken(chs),
		"once, on the first of her channels in order; not again on the other service (ADR-0081)")

	_, err = l.NotifyOperators(context.Background(), core.Message{Sender: "pao", Text: "task done"})
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"task done"}}}, taken(chs), "a node message too")

	_, err = l.AskAgent(context.Background(), "b", question)
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"allow?"}}}, taken(chs), "and the operator's copy of another user's question")

	ch, set, ok := l.Reaches("alice")
	assert.Equal(t, "chat", ch)
	assert.False(t, set)
	assert.True(t, ok)
}

func TestAPersonIsReachedOnlyOnTheChannelTheyChose(t *testing.T) {
	l, id, chs := twoProviders(t)
	id.permission["alice"] = "dcdm"
	_, err := l.AskAgent(context.Background(), "a", question)
	require.NoError(t, err)
	_, err = l.NotifyOperators(context.Background(), core.Message{Sender: "pao", Text: "task done"})
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"dcdm": {"od": {"allow?", "task done"}}}, taken(chs), "her question and the node's message, on the service she chose alone")

	id.permission["alice"] = "team"
	_, err = l.NotifyOperators(context.Background(), core.Message{Sender: "pao", Text: "task done"})
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"team": {"-5": {"task done"}}}, taken(chs), "a group she chose is where she is reached")
}

func TestAnOperatorWithNoChannelIsToldOnTheChannelsNoOneOwns(t *testing.T) {
	l, id, chs := permissionSetup(t)
	r := l.router.(*fakeRouter)
	r.agents["d"] = []string{"d"}
	r.users["d"] = "olive"
	id.operators["olive"] = true
	local := &recChannel{name: "local"}
	l.AddChannel(local)
	took := func() []string {
		local.mu.Lock()
		defer local.mu.Unlock()
		var out []string
		for _, m := range local.got {
			out = append(out, m.Text)
		}
		local.got = nil
		return out
	}

	_, err := l.NotifyAgent(context.Background(), "d", question)
	require.NoError(t, err, "an operator no channel of theirs reaches is still asked")
	assert.Equal(t, []string{"allow?"}, took(), "on the channel no one owns, where the node's operator reads")
	assert.Empty(t, taken(chs), "and on no person's channel")

	_, err = l.AskAgent(context.Background(), "a", question)
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"allow?"}}}, taken(chs),
		"an operator with a channel of theirs is reached there")
	assert.Empty(t, took(), "and not also on the local channel")

	id.operators["olive"] = false
	_, err = l.NotifyAgent(context.Background(), "d", question)
	require.NoError(t, err)
	assert.Equal(t, []string{"allow?"}, took(), "a person who is no operator: the operators' copy goes there, as before")
}

func TestDeliveryChannelsFollowLivePreferences(t *testing.T) {
	l, id, chs := twoProviders(t)
	ctx := context.Background()
	id.permission["alice"] = "team"
	id.notifications = map[string]string{"alice": "chat"}
	id.asks = map[string]string{"alice": "dcdm"}
	send := func() {
		t.Helper()
		_, err := l.AskAgent(ctx, "a", question)
		require.NoError(t, err)
		_, err = l.NotifyAgent(ctx, "a", core.Message{Sender: core.Pao, Text: "notice"})
		require.NoError(t, err)
		_, err = l.NotifyOperators(ctx, core.Message{Sender: core.Pao, Text: "task"})
		require.NoError(t, err)
	}
	send()
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"notice", "task"}}, "dcdm": {"od": {"allow?"}}}, taken(chs))
	id.notifications["alice"] = "dcdm"
	send()
	assert.Equal(t, map[string]map[string][]string{"dcdm": {"od": {"allow?", "notice", "task"}}}, taken(chs))
	id.notifications["alice"] = ""
	id.asks["alice"] = "bobdm"
	send()
	assert.Equal(t, map[string]map[string][]string{"team": {"-5": {"allow?", "notice", "task"}}}, taken(chs))
	id.permission["alice"] = "chat"
	id.asks["alice"] = ""
	send()
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"allow?", "notice", "task"}}}, taken(chs))
}

func TestOperatorCopyUsesTheOperatorsAskChannel(t *testing.T) {
	l, id, chs := twoProviders(t)
	id.asks = map[string]string{"alice": "dcdm", "bob": "bobdm"}
	_, err := l.AskAgent(context.Background(), "b", question)
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"dcdm": {"od": {"allow?"}}}, taken(chs))
}

func TestPersonalApprovalUsesOnlyPermissionChannel(t *testing.T) {
	l, id, chs := permissionSetup(t)
	l.SetScopes(map[string]Scope{"chat": {Owner: "bob"}, "bobdm": {Owner: "bob"}})
	id.asks = map[string]string{"bob": "bobdm"}
	_, err := l.AskPerson(t.Context(), "bob", "b", question)
	require.NoError(t, err)
	require.Equal(t, map[string]map[string][]string{"bobdm": {"pb": {"allow?"}}}, taken(chs))
	ops := &cmdOps{}
	l.SetCommands(ops)
	for _, decision := range []string{"allow", "always", "deny"} {
		ops.calls = nil
		for _, ch := range []string{"chat", "bobdm"} {
			_, err := l.ReceiveFromChannel(t.Context(), ChannelInbound{Channel: ch, Sender: "pb", Text: "/pao " + decision + " q1"})
			require.NoError(t, err)
			if ch == "chat" {
				require.Empty(t, ops.calls)
			}
		}
		require.Equal(t, []string{decision + " q1"}, ops.calls)
	}
}
