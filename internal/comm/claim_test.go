package comm

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeClaimer struct {
	got []Claim
	err error
}

func (f *fakeClaimer) Claim(_ context.Context, c Claim) (string, error) {
	f.got = append(f.got, c)
	return "team", f.err
}

func TestAClaimIsPassedOnWithItsConversationAndPersonAndKeptInNoRecord(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	l.SetProviders(map[string]string{"chat": "tg"})
	l.identity.(*fakeIdentity).bound["tg\x00op"] = "alice"
	cl := &fakeClaimer{}
	l.SetClaimer(cl)
	ctx := context.Background()

	res, err := l.ReceiveFromChannel(ctx, ChannelInbound{Provider: "tg", Sender: "op", Group: true, Conversation: "-9/4", Claim: true, Text: "TOKEN"})
	require.NoError(t, err)
	assert.Equal(t, `pao: this conversation is channel "team" now. It applies when pao next starts.`, res.Reply)
	assert.Nil(t, res.Delivery, "a claim reaches no agent")
	assert.Empty(t, r.routed, "and nothing is routed")
	assert.Equal(t, []Claim{{Provider: "tg", Conversation: "-9/4", Subject: "alice", Token: "TOKEN"}}, cl.got,
		"in a conversation that is no channel, by the person the sender is")
	require.Len(t, rc.got, 1)
	assert.Equal(t, RecordClaim, rc.got[0].kind)
	assert.Empty(t, rc.got[0].payload)

	res, err = l.ReceiveFromChannel(ctx, ChannelInbound{Provider: "tg", Sender: "op", Claim: true, Text: "TOKEN"})
	require.NoError(t, err)
	assert.Empty(t, cl.got[1].Conversation, "privately, no conversation")
	assert.Contains(t, res.Reply, "channel")

	cl.err = errors.New("the token for channel \"team\" was issued for another conversation")
	res, err = l.ReceiveFromChannel(ctx, ChannelInbound{Channel: "chat", Sender: "op", Claim: true, Text: "TOKEN"})
	require.NoError(t, err)
	assert.Equal(t, ReplyClaimRefused, res.Reply, "the sender is told nothing of why")
	assert.Contains(t, rc.got[len(rc.got)-1].reason, "issued for another conversation", "the operator's record says why")
}

func TestAClaimFromNoPersonOrWithNoTokenGoesNoFurther(t *testing.T) {
	l, _, _, rc := chanSetup(t)
	cl := &fakeClaimer{}
	l.SetClaimer(cl)
	ctx := context.Background()
	for name, in := range map[string]ChannelInbound{
		"a stranger": {Channel: "chat", Sender: "nobody", Claim: true, Text: "TOKEN", Group: true, Conversation: "-9"},
		"no token":   {Channel: "chat", Sender: "op", Claim: true},
	} {
		res, err := l.ReceiveFromChannel(ctx, in)
		require.NoError(t, err, name)
		assert.Equal(t, ReplyClaimRefused, res.Reply, name)
	}
	assert.Empty(t, cl.got)
	assert.Len(t, rc.got, 2)

	l.SetClaimer(nil)
	res, err := l.ReceiveFromChannel(ctx, ChannelInbound{Channel: "chat", Sender: "op", Claim: true, Text: "TOKEN"})
	require.NoError(t, err)
	assert.Equal(t, ReplyClaimRefused, res.Reply, "a node that takes no claims refuses them")
}
