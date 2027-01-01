package daemon

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chanconf"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestATokenIsTakenOnceByItsOwnerInItsConversation(t *testing.T) {
	clk := &clock{time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)}
	c := newClaimTokens(clk.now)
	def := apitypes.ChannelConfigJSON{Name: "team", Provider: "tg", Owner: "alice", Target: "-5/7"}
	token, exp, err := c.issue(def, where{"tg", "-5/7", "alice"}, "")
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
	token, _, err := c.issue(apitypes.ChannelConfigJSON{Name: "dm"}, where{"tg", config.TargetPrivate, "alice"}, "")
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

	token, _, err := c.issue(def, at, "")
	require.NoError(t, err)
	clk.t = clk.t.Add(claimTTL + time.Second)
	_, err = c.take("tg", "", "alice", false, token)
	assert.ErrorContains(t, err, "expired")
	_, err = c.take("tg", "", "alice", false, token)
	assert.ErrorContains(t, err, "no token issued is that one", "an expired token is gone")

	first, _, err := c.issue(def, at, "")
	require.NoError(t, err)
	second, _, err := c.issue(def, at, "")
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

	err := a.Put(ctx, uiChannel(2, "ui", "free1"), "")
	require.ErrorIs(t, err, apitypes.ErrConflict)
	assert.Contains(t, err.Error(), "have alice post /claim with it in that conversation")
	_, statErr := os.Stat(mf)
	assert.True(t, os.IsNotExist(statErr), "nothing was written")

	require.NoError(t, putIdentified(ctx, a, uiChannel(2, "ui", "free1")))
	before, err := os.ReadFile(mf)
	require.NoError(t, err)

	moved := uiChannel(2, "ui", "free1")
	moved.Owner = "bob"
	assert.ErrorContains(t, a.Put(ctx, moved, ""), "post /claim", "another owner")
	moved = uiChannel(2, "ui", "free2")
	assert.ErrorContains(t, a.Put(ctx, moved, ""), "post /claim", "another provider")
	moved = uiChannel(2, "ui", "free1")
	moved.Target = "-9"
	moved.Groups = []apitypes.GroupConfigJSON{{ID: "-9", Name: "nine", Members: config.MembersOperators}}
	assert.ErrorContains(t, a.Put(ctx, moved, ""), "post /claim", "another conversation")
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
	require.NoError(t, a.Put(ctx, group, ""), "the group's name is not where the channel is")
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

	_, err := a.IssueClaim(ctx, apitypes.ChannelConfigJSON{Name: "ui", Provider: "free1", Owner: "bob", Target: "private"}, "")
	require.ErrorIs(t, err, apitypes.ErrConflict)
	assert.Contains(t, err.Error(), `bob is not registered on provider "free1"`)

	_, err = a.IssueClaim(ctx, uiChannel(0, "ui", "free2"), "")
	require.ErrorIs(t, err, apitypes.ErrConflict)
	assert.Contains(t, err.Error(), `provider "free2" is not running`)

	_, err = a.IssueClaim(ctx, uiChannel(0, "mine", "free1"), "")
	require.ErrorIs(t, err, apitypes.ErrConflict, "a channel of pao.yaml")

	_, err = a.IssueClaim(ctx, uiChannel(0, "ui", "nope"), "")
	require.ErrorIs(t, err, apitypes.ErrBadRequest, "a definition that would not load")
	assert.Empty(t, a.claims.by, "no token was issued for any of them")

	tok, err := a.IssueClaim(ctx, uiChannel(0, "ui", "free1"), "")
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
	tok, err := a.IssueClaim(ctx, uiChannel(0, "ui", "free1"), "")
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

// A person sees, changes and removes only the channels they added and still
// own (ADR-0160): a channel the admin gave them is theirs to steer, not to
// redefine, and is refused as if it did not exist; adding under its name is
// refused as a name that is taken.
func TestAPersonsChannelIsOneTheyAddedAndStillOwn(t *testing.T) {
	a := claimNode(t)
	ctx := context.Background()
	c := chatapi.Features{ChannelFeature: chanconf.Service{Store: chatChannels{a}}}
	run := func(person, text string) string {
		return chatapi.Run(ctx, c, chatapi.Caller{By: chatapi.By{Person: person}}, text).Reply
	}
	require.NoError(t, putIdentified(ctx, a, uiChannel(0, "given", "free2")))
	assert.NotContains(t, run("alice", "/pao channels"), "given", "the admin's gift is not listed")
	assert.Equal(t, `no channel "given" of yours`, run("alice", "/pao channel remove given"))
	assert.Contains(t, run("alice", "/pao channel add given free2 private"), `the name "given" is taken`)

	reply := run("alice", "/pao channel add desk free1 private")
	_, token, ok := strings.Cut(reply, "/claim ")
	require.True(t, ok, reply)
	_, err := a.Claim(ctx, comm.Claim{Provider: "free1", Subject: "alice", Token: token})
	require.NoError(t, err)
	assert.Contains(t, run("alice", "/pao channels"), "desk: alice's, private on free1")
	assert.NotContains(t, run("bob", "/pao channels"), "desk")
	assert.Equal(t, `no channel "desk" of yours`, run("bob", "/pao channel remove desk"))
	assert.Contains(t, run("bob", "/pao channel add desk free1 private"), "taken")

	// given to alice by the admin, it stays hers to use, not to change
	l, err := a.List(ctx)
	require.NoError(t, err)
	for _, ch := range l.Channels {
		if ch.Name == "desk" {
			assert.Equal(t, "alice", ch.AddedBy)
		}
		if ch.Name == "given" {
			assert.Empty(t, ch.AddedBy)
		}
	}
	assert.Contains(t, run("alice", "/pao channel remove desk"), "channel desk is removed")
	assert.NotContains(t, run("alice", "/pao channels"), "desk")
}

// A channel moved to another topic of its group, by a claim naming only the
// new target, serves that topic alone: the topic it was for is dropped, not
// kept as a form that leaves topics out keeps them.
func TestAChannelMovedToAnotherTopicLeavesTheOldOne(t *testing.T) {
	pao, mf := channelNode(t, true)
	require.NoError(t, os.WriteFile(mf, []byte("channels:\n  - id: 2\n    name: ui\n    provider: free1\n    owner: alice\n    target: \"-5/7\"\n"+
		"    groups:\n      - id: \"-5\"\n        name: crew\n        members: operators\n        topics:\n          - id: \"7\"\n            name: crew-news\n"), 0o600))
	a := channelAPI(t, pao, nil)
	a.providers = map[string]adapter.Adapter{"free1": nil}
	a.senders = func(string, string) ([]string, error) { return []string{"4242"}, nil }
	ctx := context.Background()

	s := chanconf.Service{Store: chatChannels{a}}
	tok, err := s.Claim(ctx, reach.Caller{Operator: true}, apitypes.ChannelConfigJSON{Name: "ui", Provider: "free1", Owner: "alice", Target: "-5/8"})
	require.NoError(t, err)
	_, err = a.Claim(ctx, comm.Claim{Provider: "free1", Conversation: "-5/8", Subject: "alice", Token: tok.Token})
	require.NoError(t, err)

	cfg, err := config.Load(pao)
	require.NoError(t, err)
	i := slices.IndexFunc(cfg.Orchestrator.Channels, func(c config.Channel) bool { return c.Name == "ui" })
	require.GreaterOrEqual(t, i, 0)
	got := cfg.Orchestrator.Channels[i]
	assert.Equal(t, "-5/8", got.Target)
	require.Len(t, got.Groups, 1)
	assert.Equal(t, "crew", got.Groups[0].Name, "it keeps its group")
	assert.Empty(t, got.Groups[0].Topics, "topic 7 is no longer its")
}

// Two tokens issued for new channels before either is posted are each given
// an id when posted, not when issued: both would have been given the same one.
func TestTokensIssuedTogetherGiveTheirChannelsDifferentIDs(t *testing.T) {
	a := claimNode(t)
	ctx := context.Background()
	group := func(name, id string) apitypes.ChannelConfigJSON {
		return apitypes.ChannelConfigJSON{Name: name, Provider: "free1", Owner: "alice", Target: id,
			Groups: []apitypes.GroupConfigJSON{{ID: id, Name: name, Members: config.MembersOperators}}}
	}
	first, err := a.IssueClaim(ctx, group("one", "-5"), "")
	require.NoError(t, err)
	second, err := a.IssueClaim(ctx, group("two", "-6"), "")
	require.NoError(t, err)
	_, err = a.Claim(ctx, comm.Claim{Provider: "free1", Conversation: "-5", Subject: "alice", Token: first.Token})
	require.NoError(t, err)
	_, err = a.Claim(ctx, comm.Claim{Provider: "free1", Conversation: "-6", Subject: "alice", Token: second.Token})
	require.NoError(t, err, "the second token is not spent on an id the first took")

	l, err := a.List(ctx)
	require.NoError(t, err)
	ids := map[string]int{}
	for _, ch := range l.Channels {
		ids[ch.Name] = ch.ID
	}
	require.Contains(t, ids, "one")
	require.Contains(t, ids, "two")
	assert.NotEqual(t, ids["one"], ids["two"])
}
