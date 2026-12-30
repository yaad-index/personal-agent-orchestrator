package comm

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

type fakeIdentity struct {
	bound     map[string]string // channel NUL sender -> subject
	operators map[string]bool
	// permission holds each subject's permission channel
	permission, notifications, asks map[string]string
	secret                          string
	registers                       int
}

func (f *fakeIdentity) Resolve(ch, snd string) (string, bool) {
	s, ok := f.bound[ch+"\x00"+snd]
	return s, ok
}
func (f *fakeIdentity) Register(ch, snd, secret string) (string, bool) {
	f.registers++
	if secret != f.secret {
		return "", false
	}
	f.bound[ch+"\x00"+snd] = "alice"
	return "alice", true
}
func (f *fakeIdentity) IsOperator(s string) bool { return f.operators[s] }
func (f *fakeIdentity) Channels(s string) (string, string, string) {
	return f.permission[s], f.notifications[s], f.asks[s]
}
func (f *fakeIdentity) Senders(subject, ch string) []string {
	var out []string
	for k, subj := range f.bound {
		if c, snd, _ := strings.Cut(k, "\x00"); c == ch && subj == subject {
			out = append(out, snd)
		}
	}
	return out
}

func (f *fakeIdentity) Operators(ch string) []string {
	var out []string
	for k, subj := range f.bound {
		if c, snd, _ := strings.Cut(k, "\x00"); c == ch && f.operators[subj] {
			out = append(out, snd)
		}
	}
	return out
}

func (f *fakeIdentity) OperatorSubjects() []string {
	var out []string
	for s, op := range f.operators {
		if op {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

type rec struct{ channel, sender, kind, reason, payload string }

type fakeRecorder struct {
	got   []rec
	names []string
	err   error
}

func (f *fakeRecorder) Record(ch, snd, name, kind, reason, payload string) error {
	f.got = append(f.got, rec{ch, snd, kind, reason, payload})
	f.names = append(f.names, name)
	return f.err
}

func chanSetup(t *testing.T) (*Layer, *fakeRouter, *fakeIdentity, *fakeRecorder) {
	t.Helper()
	l, r, _ := setup(t)
	id := &fakeIdentity{bound: map[string]string{"chat\x00op": "alice", "chat\x00plain": "bob"}, operators: map[string]bool{"alice": true}, secret: "SEC"}
	rc := &fakeRecorder{}
	l.SetIdentity(id, rc)
	l.SetScopes(map[string]Scope{"chat": {Owner: "alice"}})
	// the channel is agent a's, as every channel is one agent's (ADR-0058 point 4)
	l.SetDefaults(mapDefaults{"chat": "a"})
	return l, r, id, rc
}

func TestAnOperatorSubjectIsRoutedAsItselfAndAttributedUnderItsName(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "hi", Target: byName("a")})
	require.NoError(t, err)
	require.NotNil(t, res.Delivery)
	assert.Empty(t, res.Reply)
	require.Len(t, r.routed, 1)
	assert.Equal(t, "[alice]: hi", r.routed[0].Line(), "the agent reads the subject, not the external id")
	assert.Empty(t, rc.got, "nothing rejected")
}

func TestASubjectThatIsNotTheOwnerIsRecordedNotAnsweredAndNeverRouted(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "plain", Text: "hi", Target: byName("a"), Raw: "RAW"})
	require.NoError(t, err)
	assert.Equal(t, ChannelResult{}, res, "a bound subject who is not the owner is told nothing")
	assert.Empty(t, r.routed)
	assert.Equal(t, []rec{{"chat", "plain", RecordMessage, "not the channel's owner", "RAW"}}, rc.got)
}

func TestAnOwnerThatIsNotFlaggedIsRoutedWithinTheirOwnReach(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	l.SetScopes(map[string]Scope{"chat": {Owner: "bob"}})
	in := ChannelInbound{Channel: "chat", Sender: "plain", Text: "hi", Target: byName("a"), Raw: "RAW"}

	// granted nothing, bob reaches nothing: not the operator's reach
	res, err := l.ReceiveFromChannel(context.Background(), in)
	require.Error(t, err)
	assert.Nil(t, res.Delivery)
	assert.Empty(t, r.routed)

	var asked []string
	l.SetPersonAccess(func(person string, p core.Profile) bool {
		asked = append(asked, person)
		return person == "bob" && p.Name == "a"
	})
	res, err = l.ReceiveFromChannel(context.Background(), in)
	require.NoError(t, err)
	require.NotNil(t, res.Delivery)
	require.Len(t, r.routed, 1)
	assert.Equal(t, "[bob]: hi", r.routed[0].Line(), "the owner is attributed under their own name")
	assert.Contains(t, asked, "bob", "the owner's own reach is asked")
	assert.Empty(t, rc.got, "nothing rejected")
}

func TestAGroupMessageIsRecordedAndNeverRoutedWhoeverSendsIt(t *testing.T) {
	l, r, id, rc := chanSetup(t)
	for _, sender := range []string{"op", "plain", "stranger"} {
		res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: sender, Text: "hi", Target: byName("a"), Raw: "RAW", Group: true})
		require.NoError(t, err)
		assert.Equal(t, ChannelResult{}, res, sender)
	}
	assert.Empty(t, r.routed, "a flagged subject's group message is not routed")
	why := "not the channel's conversation: unknown"
	assert.Equal(t, []rec{{"chat", "op", RecordMessage, why, "RAW"}, {"chat", "plain", RecordMessage, why, "RAW"}, {"chat", "stranger", RecordMessage, why, "RAW"}}, rc.got)

	// A group never registers, even with the right secret.
	res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "new", Text: "SEC", Registration: true, Group: true})
	require.NoError(t, err)
	assert.Equal(t, ChannelResult{}, res)
	_, bound := id.bound["chat\x00new"]
	assert.False(t, bound)
}

func TestAnUnboundSenderIsRecordedAnsweredWithNothingAndNeverRouted(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "stranger", Text: "hi", Target: byName("a"), Raw: "RAW"})
	require.NoError(t, err)
	assert.Equal(t, ChannelResult{}, res)
	assert.Empty(t, r.routed)
	assert.Equal(t, []rec{{"chat", "stranger", RecordMessage, "no subject", "RAW"}}, rc.got)
}

func TestTheSameIdOnAnotherChannelIsUnbound(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	l.SetScopes(map[string]Scope{"chat": {Owner: "alice"}, "other": {Owner: "alice"}})
	_, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "other", Sender: "op", Text: "hi", Target: byName("a")})
	require.NoError(t, err)
	assert.Empty(t, r.routed)
	require.Len(t, rc.got, 1)
	assert.Equal(t, "no subject", rc.got[0].reason)
}

func TestTheOperatorFlagIsReadAtEachMessage(t *testing.T) {
	l, r, id, _ := chanSetup(t)
	in := ChannelInbound{Channel: "chat", Sender: "op", Text: "hi", Target: byName("a")}
	_, err := l.ReceiveFromChannel(context.Background(), in)
	require.NoError(t, err)
	require.Len(t, r.routed, 1)

	// cleared, alice still owns the channel, and reaches only what she is
	// granted as a person: nothing here
	id.operators["alice"] = false
	res, err := l.ReceiveFromChannel(context.Background(), in)
	require.Error(t, err)
	assert.Nil(t, res.Delivery, "cleared, the operator's reach stops at once")
	assert.Len(t, r.routed, 1)

	delete(id.bound, "chat\x00op")
	id.operators["alice"] = true
	res, err = l.ReceiveFromChannel(context.Background(), in)
	require.NoError(t, err)
	assert.Nil(t, res.Delivery, "and so does a revoked binding")
	assert.Len(t, r.routed, 1)
}

func TestARegistrationGetsOneOfTwoFixedRepliesAndIsRecordedWithoutItsSecret(t *testing.T) {
	l, r, id, rc := chanSetup(t)
	ctx := context.Background()

	res, err := l.ReceiveFromChannel(ctx, ChannelInbound{Channel: "chat", Sender: "new", Registration: true, Text: "WRONG", Raw: "WRONG"})
	require.NoError(t, err)
	assert.Equal(t, ReplyRefused, res.Reply)

	res, err = l.ReceiveFromChannel(ctx, ChannelInbound{Channel: "chat", Sender: "new", Registration: true, Text: "SEC", Raw: "SEC"})
	require.NoError(t, err)
	assert.Equal(t, ReplyRegistered, res.Reply)

	assert.Equal(t, []rec{
		{"chat", "new", RecordRegistration, "not accepted", ""},
		{"chat", "new", RecordRegistration, "registered", ""},
	}, rc.got, "what was presented is never handed to the record")
	assert.Equal(t, 2, id.registers)
	assert.Empty(t, r.routed, "a registration is never routed to an agent")
}

func TestARegistrationFromABoundOrUnboundSenderIsAnsweredTheSameWay(t *testing.T) {
	l, _, _, _ := chanSetup(t)
	ctx := context.Background()
	bound, err := l.ReceiveFromChannel(ctx, ChannelInbound{Channel: "chat", Sender: "op", Registration: true, Text: "WRONG"})
	require.NoError(t, err)
	unbound, err := l.ReceiveFromChannel(ctx, ChannelInbound{Channel: "chat", Sender: "nobody", Registration: true, Text: "WRONG"})
	require.NoError(t, err)
	assert.Equal(t, bound, unbound)
}

func TestWithoutAnIdentityStoreNothingIsAccepted(t *testing.T) {
	l, r, _ := setup(t)
	_, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "hi", Target: byName("a")})
	assert.ErrorIs(t, err, ErrNoIdentity)
	assert.Empty(t, r.routed)
}

func TestAFailureToRecordIsReturnedAndNeverSentToTheSender(t *testing.T) {
	l, _, _, rc := chanSetup(t)
	rc.err = errors.New("disk full")
	res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "stranger", Text: "hi", Target: byName("a")})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "disk full")
	assert.ErrorIs(t, err, ErrRecord, "so the adapter can tell it from an error for the operator")
	assert.Empty(t, res.Reply, "the sender is told nothing of it")
}

func TestAnOperatorMessageToNoAgentIsAnErrorForTheAdapter(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	// routing precedence, beneath the rule that a channel reaches only its agent
	l.unscoped = true
	l.SetDefaults(mapDefaults{})
	_, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "hi", Target: byName("nobody")})
	require.Error(t, err)
	assert.Empty(t, r.routed)
	assert.Empty(t, rc.got, "it is not a rejection: the sender is allowed, the target is not there")
}

func TestAChannelsInboundRunsThatChannelsPreprocessorAndKeepsItsReplyReference(t *testing.T) {
	l, r, _, _ := chanSetup(t)
	l.Preprocess("chat", upper{})
	first, err := l.Send(context.Background(), "a", core.Message{Sender: "a", Text: "question?"})
	require.NoError(t, err)

	res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "yes", Target: byName("a"), Reply: first.ID})
	require.NoError(t, err)
	require.NotNil(t, res.Delivery)
	assert.Equal(t, "voice: yes", res.Delivery.Message.Text, "the source is the channel, so its preprocessor ran")
	assert.Equal(t, first.ID, res.Delivery.Message.Reply)
	require.Len(t, r.routed, 1)

	res, err = l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "yes", Target: byName("a"), ReplyQuote: "question?"})
	require.NoError(t, err)
	assert.Equal(t, first.ID, res.Delivery.Message.Reply, "a quote resolves too")
}

func TestAnOwnerWhoIsNotTheOperatorIsShownTheirAgentsWordsAndNotPaosOwn(t *testing.T) {
	l, _, _, _ := chanSetup(t)
	l.SetScopes(map[string]Scope{"chat": {Owner: "bob"}})
	output := core.Message{Sender: "a", Kind: core.MessageContent, Text: "done"}
	notice := core.Message{Sender: "pao", Kind: core.MessageSystemEvent, Text: "hello"}
	question := core.Message{Sender: "pao", Kind: core.MessageSystemEvent, Text: "allow?", Actions: []core.Action{{Label: "allow", Command: "/pao allow x"}}}

	assert.Empty(t, l.Destinations("chat", output), "granted nothing, bob is shown nothing")
	l.SetPersonAccess(func(person string, p core.Profile) bool { return person == "bob" && p.Name == "a" })
	assert.Equal(t, []string{"plain"}, l.Destinations("chat", output), "an agent bob reaches: his private conversation")
	assert.Empty(t, l.Destinations("chat", notice), "pao's own messages are the operator's")
	assert.Empty(t, l.Destinations("chat", question), "and a gate question never reaches him")
}

func TestARejectionWithNoRecorderIsStillSilentAndSafe(t *testing.T) {
	l, r, id, _ := chanSetup(t)
	l.SetIdentity(id, nil)
	res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "stranger", Text: "hi", Target: byName("a")})
	require.NoError(t, err)
	assert.Equal(t, ChannelResult{}, res)
	assert.Empty(t, r.routed)
}

func TestOnAPrivateChannelTheDestinationsAreTheOwnersSendersOnTheChannel(t *testing.T) {
	l, _, id, _ := chanSetup(t)
	id.bound["other\x00op2"] = "alice"
	id.bound["chat\x00op3"] = "carol"
	id.operators["carol"] = true
	l.SetScopes(map[string]Scope{"chat": {Owner: "alice"}, "other": {Owner: "alice"}})
	notice := core.Message{Sender: "pao", Kind: core.MessageSystemEvent, Text: "hello"}
	assert.Equal(t, []string{"op"}, l.Destinations("chat", notice), "bob is not flagged and carol, flagged, is not the owner: nothing is sent either")
	assert.Equal(t, []string{"op2"}, l.Destinations("other", notice))
	assert.Empty(t, l.Destinations("none", notice))
	l.SetScopes(map[string]Scope{"chat": {Owner: "alice"}})
	assert.Empty(t, l.Destinations("other", notice), "a channel with no owner and conversation shows nothing")

	bare, _, _ := setup(t)
	assert.Empty(t, bare.Destinations("chat", notice), "no identity store, no destinations")
}

func TestAReplyWithNoAddressGoesToTheAgentThatWroteTheMessage(t *testing.T) {
	l, r, _, _ := chanSetup(t)
	q, err := l.Send(context.Background(), "a", core.Message{Sender: "a", Text: "question?"})
	require.NoError(t, err)

	res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "yes", Reply: q.ID})
	require.NoError(t, err)
	require.NotNil(t, res.Delivery)
	assert.Equal(t, [][]string{{"a"}}, r.to)

}

func TestAnUnaddressedMessageThatIsNotAReplyIsNotRouted(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	// routing precedence, beneath the rule that a channel reaches only its agent
	l.unscoped = true
	l.SetDefaults(mapDefaults{})
	_, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "hi"})
	require.Error(t, err)
	assert.Empty(t, r.routed)
	assert.Empty(t, rc.got)

	own, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "first", Target: byName("a")})
	require.NoError(t, err)
	_, err = l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "re", Reply: own.Delivery.Message.ID})
	require.Error(t, err, "a reply to one's own message names no agent")
	assert.Equal(t, "", r.resolved[len(r.resolved)-1], "and nothing was guessed from the subject's name")
}

func TestAnAddressedReplyGoesWhereItWasAddressedNotToTheAuthor(t *testing.T) {
	l, r, _, _ := chanSetup(t)
	r.agents["b"] = []string{"b"}
	m, err := l.store.Add(core.Message{Sender: "b", Text: "from b"}, "a", "b")
	require.NoError(t, err)
	_, err = l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "re", Reply: m.ID, Target: byName("a")})
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"a"}}, r.to)
}

type mapDefaults map[string]string

func (m mapDefaults) Get(channel string) (string, bool) { a, ok := m[channel]; return a, ok }

func TestAMessageNamingNoAgentGoesToTheChannelsDefaultLast(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	// routing precedence, beneath the rule that a channel reaches only its agent
	l.unscoped = true
	l.SetDefaults(mapDefaults{})
	r.agents["b"] = []string{"b"}
	l.SetDefaults(mapDefaults{"chat": "b"})

	_, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "hi"})
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"b"}}, r.to, "no target, no reply: the default")

	_, err = l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "to a", Target: byName("a")})
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, r.to[len(r.to)-1], "an address (explicit or sticky) comes before the default")

	q, err := l.Send(context.Background(), "a", core.Message{Sender: "a", Text: "question?"})
	require.NoError(t, err)
	_, err = l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "yes", Reply: q.ID})
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, r.to[len(r.to)-1], "a reply to an agent comes before the default")

	assert.Empty(t, rc.got)
}

func TestADefaultIsPerChannelAndOneThatIsGoneIsAnErrorNotAGuess(t *testing.T) {
	l, r, id, _ := chanSetup(t)
	// routing precedence, beneath the rule that a channel reaches only its agent
	l.unscoped = true
	l.SetDefaults(mapDefaults{})
	id.bound["other\x00op"] = "alice"
	l.SetScopes(map[string]Scope{"chat": {Owner: "alice"}, "other": {Owner: "alice"}})
	l.SetDefaults(mapDefaults{"chat": "gone"})

	_, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "other", Sender: "op", Text: "hi"})
	require.Error(t, err, "another channel's default does not answer here")
	_, err = l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "hi"})
	require.Error(t, err, "a default agent that does not exist is not replaced by any other")
	assert.Empty(t, r.routed)

	a, ok := l.DefaultAgent("chat")
	assert.True(t, ok)
	assert.Equal(t, "gone", a)
	_, ok = l.DefaultAgent("other")
	assert.False(t, ok)
}

func TestTheOperatorsChannelMessagesAreBoundedByWhatTheOperatorMayReach(t *testing.T) {
	l, r, _, _ := chanSetup(t)
	// routing precedence, beneath the rule that a channel reaches only its agent
	l.unscoped = true
	l.SetDefaults(mapDefaults{})
	r.agents["b"] = []string{"b"}
	l.SetDefaults(mapDefaults{"chat": "b"})
	l.SetOperatorAccess(func(p core.Profile) bool { return p.Name == "a" })

	_, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "hi", Target: byName("b")})
	require.Error(t, err, "an address out of reach is no agent")
	_, err = l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "hi"})
	require.Error(t, err, "and so is a default out of reach")
	assert.Empty(t, r.routed)

	_, err = l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Text: "hi", Target: byName("a")})
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"a"}}, r.to)
}

func TestAnAdmittedMediaInboundIsRefusedWithTheReasonAndNeverRouted(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	ops := &cmdOps{}
	l.SetCommands(ops)
	res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: "op", Media: "voice note", Text: "/pao agents", Raw: "[voice note] /pao agents", Target: byName("a")})
	require.NoError(t, err)
	assert.Equal(t, fmt.Sprintf(ReplyNoPreprocessor, "voice note"), res.Reply, "told, not dropped unseen")
	assert.Nil(t, res.Delivery)
	assert.Empty(t, r.routed, "never delivered raw")
	assert.Empty(t, ops.calls, "a caption is never run as a command")
	assert.Equal(t, []rec{{"chat", "op", RecordMessage, "no preprocessor for a voice note", "[voice note] /pao agents"}}, rc.got)
}

func TestAMediaInboundFromSomeoneNotAdmittedIsOnlyRecorded(t *testing.T) {
	l, r, _, rc := chanSetup(t)
	for _, sender := range []string{"stranger", "plain"} {
		res, err := l.ReceiveFromChannel(context.Background(), ChannelInbound{Channel: "chat", Sender: sender, Media: "photo", Raw: "[photo] ", Target: byName("a")})
		require.NoError(t, err)
		assert.Empty(t, r.routed, sender)
		assert.NotContains(t, res.Reply, "cannot take", "%s: refused for who they are, not for the media", sender)
	}
	require.Len(t, rc.got, 2)
	assert.Equal(t, "no subject", rc.got[0].reason)
	assert.Equal(t, "not the channel's owner", rc.got[1].reason)
}
