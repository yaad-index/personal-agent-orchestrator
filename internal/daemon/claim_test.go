package daemon

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestATokenIsTakenOnceByItsOwnerInItsConversation(t *testing.T) {
	clk := &clock{time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)}
	c := newClaimTokens(clk.now)
	def := apitypes.ChannelConfigJSON{Name: "team", Provider: "tg", Owner: "alice", Target: "-5/7"}
	token, exp, err := c.issue(def, where{"tg", "-5/7", "alice"})
	require.NoError(t, err)
	assert.Regexp(t, `^[A-HJ-NP-Z2-9]{4}-[A-HJ-NP-Z2-9]{4}-[A-HJ-NP-Z2-9]{4}$`, token)
	assert.Equal(t, clk.t.Add(claimTTL), exp)

	for name, try := range map[string]struct{ provider, conv, subject string }{
		"another person":   {"tg", "-5/7", "bob"},
		"another topic":    {"tg", "-5/8", "alice"},
		"the group itself": {"tg", "-5", "alice"},
		"privately":        {"tg", "", "alice"},
		"another provider": {"dc", "-5/7", "alice"},
	} {
		_, err := c.take(try.provider, try.conv, try.subject, false, token)
		if assert.Error(t, err, name) {
			assert.NotContains(t, err.Error(), token, "%s: no error names the token", name)
		}
	}
	_, err = c.take("tg", "-5/7", "alice", false, "AAAA-AAAA-AAAA")
	assert.ErrorContains(t, err, "no token issued is that one")

	typed := " " + token[:4] + token[5:9] + " " + token[10:] + " "
	got, err := c.take("tg", "-5/7", "alice", false, typed)
	require.NoError(t, err, "the owner, in the topic, after every refused try: typed without dashes, with spaces, it is the token")
	assert.Equal(t, def, got.def)
	_, err = c.take("tg", "-5/7", "alice", false, token)
	assert.ErrorContains(t, err, "no token issued is that one", "used once")
}

func TestAPrivateTokenIsTakenOnlyInThePrivateConversation(t *testing.T) {
	c := newClaimTokens(time.Now)
	token, _, err := c.issue(apitypes.ChannelConfigJSON{Name: "dm"}, where{"tg", config.TargetPrivate, "alice"})
	require.NoError(t, err)
	_, err = c.take("tg", "-5", "alice", false, token)
	assert.Error(t, err, "in a group")
	_, err = c.take("tg", "", "alice", false, token)
	assert.NoError(t, err)
}

func TestATokenExpiresAndANewOneReplacesTheOneBefore(t *testing.T) {
	clk := &clock{time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)}
	c := newClaimTokens(clk.now)
	at := where{"tg", config.TargetPrivate, "alice"}
	def := apitypes.ChannelConfigJSON{Name: "dm"}

	token, _, err := c.issue(def, at)
	require.NoError(t, err)
	clk.t = clk.t.Add(claimTTL + time.Second)
	_, err = c.take("tg", "", "alice", false, token)
	assert.ErrorContains(t, err, "expired")
	_, err = c.take("tg", "", "alice", false, token)
	assert.ErrorContains(t, err, "no token issued is that one", "an expired token is gone")

	first, _, err := c.issue(def, at)
	require.NoError(t, err)
	second, _, err := c.issue(def, at)
	require.NoError(t, err)
	if first != second {
		_, err = c.take("tg", "", "alice", false, first)
		assert.Error(t, err, "a new token for the channel replaces the one before")
	}
	_, err = c.take("tg", "", "alice", false, second)
	assert.NoError(t, err)
}

func TestANewChannelOrOneMovedIsDefinedOnlyByItsClaim(t *testing.T) {
	pao, mf := channelNode(t, true)
	a := channelAPI(t, pao, nil)
	ctx := context.Background()

	err := a.Put(ctx, uiChannel(2, "ui", "free1"))
	require.ErrorIs(t, err, apitypes.ErrConflict)
	assert.Contains(t, err.Error(), "have alice post /claim with it in that conversation")
	_, statErr := os.Stat(mf)
	assert.True(t, os.IsNotExist(statErr), "nothing was written")

	require.NoError(t, putIdentified(ctx, a, uiChannel(2, "ui", "free1")))
	before, err := os.ReadFile(mf)
	require.NoError(t, err)

	moved := uiChannel(2, "ui", "free1")
	moved.Owner = "bob"
	assert.ErrorContains(t, a.Put(ctx, moved), "post /claim", "another owner")
	moved = uiChannel(2, "ui", "free2")
	assert.ErrorContains(t, a.Put(ctx, moved), "post /claim", "another provider")
	moved = uiChannel(2, "ui", "free1")
	moved.Target = "-9"
	moved.Groups = []apitypes.GroupConfigJSON{{ID: "-9", Name: "nine", Members: config.MembersOperators}}
	assert.ErrorContains(t, a.Put(ctx, moved), "post /claim", "another conversation")
	after, err := os.ReadFile(mf)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestAChannelLeftWhereItIsIsChangedWithoutAClaim(t *testing.T) {
	pao, _ := channelNode(t, true)
	a := channelAPI(t, pao, nil)
	ctx := context.Background()
	group := apitypes.ChannelConfigJSON{ID: 2, Name: "team", Provider: "free1", Owner: "alice", Target: "-5",
		Groups: []apitypes.GroupConfigJSON{{ID: "-5", Name: "team", Members: config.MembersOperators}}}
	require.NoError(t, putIdentified(ctx, a, group))
	group.Groups[0].Name = "renamed"
	require.NoError(t, a.Put(ctx, group), "the group's name is not where the channel is")
}

// claimNode is a channel API whose provider free1 runs, and alice is bound on
// it.
func claimNode(t *testing.T) *channelConfigAPI {
	t.Helper()
	pao, _ := channelNode(t, true)
	a := channelAPI(t, pao, nil)
	a.providers = map[string]adapter.Adapter{"free1": nil}
	a.senders = func(provider, subject string) ([]string, error) {
		if provider == "free1" && subject == "alice" {
			return []string{"4242"}, nil
		}
		return nil, nil
	}
	return a
}

func TestAClaimTokenIsIssuedOnlyForWhatCouldBeDefined(t *testing.T) {
	a := claimNode(t)
	ctx := context.Background()

	_, err := a.IssueClaim(ctx, apitypes.ChannelConfigJSON{Name: "ui", Provider: "free1", Owner: "bob", Target: "private"})
	require.ErrorIs(t, err, apitypes.ErrConflict)
	assert.Contains(t, err.Error(), `bob is not registered on provider "free1"`)

	_, err = a.IssueClaim(ctx, uiChannel(0, "ui", "free2"))
	require.ErrorIs(t, err, apitypes.ErrConflict)
	assert.Contains(t, err.Error(), `provider "free2" is not running`)

	_, err = a.IssueClaim(ctx, uiChannel(0, "mine", "free1"))
	require.ErrorIs(t, err, apitypes.ErrConflict, "a channel of pao.yaml")

	_, err = a.IssueClaim(ctx, uiChannel(0, "ui", "nope"))
	require.ErrorIs(t, err, apitypes.ErrBadRequest, "a definition that would not load")
	assert.Empty(t, a.claims.by, "no token was issued for any of them")

	tok, err := a.IssueClaim(ctx, uiChannel(0, "ui", "free1"))
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().Add(claimTTL), tok.Expires, time.Minute)
	name, err := a.Claim(ctx, comm.Claim{Provider: "free1", Subject: "alice", Token: tok.Token})
	require.NoError(t, err)
	assert.Equal(t, "ui", name)
	l, err := a.List(ctx)
	require.NoError(t, err)
	require.Len(t, l.Channels, 2)
	assert.Equal(t, "ui", l.Channels[1].Name)
	assert.True(t, l.Channels[1].Managed)
	assert.Positive(t, l.Channels[1].ID, "given its id as Put gives one")
}

func TestAClaimForADefinitionThatNoLongerLoadsWritesNothing(t *testing.T) {
	a := claimNode(t)
	ctx := context.Background()
	tok, err := a.IssueClaim(ctx, uiChannel(0, "ui", "free1"))
	require.NoError(t, err)
	// a second channel for the same conversation is defined first
	require.NoError(t, putIdentified(ctx, a, uiChannel(0, "other", "free1")))
	_, err = a.Claim(ctx, comm.Claim{Provider: "free1", Subject: "alice", Token: tok.Token})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `channel "ui" could not be written`)
	l, err := a.List(ctx)
	require.NoError(t, err)
	assert.Len(t, l.Channels, 2, "mine and other, not ui")
}

func TestPersonalChannelsRequireCreatorAndClaim(t *testing.T) {
	a := claimNode(t)
	c := chatCommands{channels: a}
	ctx := context.Background()
	run := func(person, args string) string {
		return command.Run(ctx, c, command.Caller{By: command.By{Person: person}}, "/pao channels "+args).Reply
	}
	person := a.running[0].Owner
	assert.NotContains(t, run(person, ""), "mine")
	assert.Contains(t, run(person, "add fresh missing private"), "not running")
	assert.Contains(t, run(person, "add fresh free1 group/topic"), "without a topic")
	assert.Contains(t, run("other", "add fresh free1 private"), "register on this provider")
	assert.Contains(t, chatCommands{}.PersonalChannels(ctx, command.By{Person: person}, nil), "management is off")
	for _, action := range []string{"add", "set"} {
		reply := run(person, action+" desk free1 private")
		_, token, ok := strings.Cut(reply, "/claim ")
		require.True(t, ok, reply)
		_, err := a.Claim(ctx, comm.Claim{Provider: "free1", Subject: person, Token: token})
		require.NoError(t, err)
		assert.Contains(t, run(person, ""), "desk free1 private")
		assert.NotContains(t, run("other", ""), "desk")
		for _, args := range []string{"remove desk", "set desk free1 private", "add desk free1 private"} {
			assert.Equal(t, "channel unavailable", run("other", args))
		}
	}
	assert.Contains(t, run(person, "remove desk"), "removed")
	assert.NotContains(t, run(person, ""), "desk")
}
