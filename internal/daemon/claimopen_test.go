package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

func teamGroup(name, id string) apitypes.ChannelConfigJSON {
	return apitypes.ChannelConfigJSON{Name: name, Provider: "free1", Target: id,
		Groups: []apitypes.GroupConfigJSON{{ID: id, Name: name, Members: config.MembersOperators}}}
}

func channelNamed(t *testing.T, a *channelConfigAPI, name string) (apitypes.ChannelConfigEntryJSON, bool) {
	t.Helper()
	l, err := a.List(context.Background())
	require.NoError(t, err)
	for _, c := range l.Channels {
		if c.Name == name {
			return c, true
		}
	}
	return apitypes.ChannelConfigEntryJSON{}, false
}

func TestAnOpenTokenIsTakenByTheFirstPersonWhoPostsItInItsConversation(t *testing.T) {
	a := claimNode(t)
	a.isAgent = func(s string) bool { return s == "wasp" }
	ctx := context.Background()
	tok, err := a.IssueClaim(ctx, teamGroup("team", "-5"), "")
	require.NoError(t, err)

	for name, c := range map[string]comm.Claim{
		"another conversation": {Provider: "free1", Conversation: "-6", Subject: "carol", Token: tok.Token},
		"privately":            {Provider: "free1", Subject: "carol", Token: tok.Token},
		"another provider":     {Provider: "free2", Conversation: "-5", Subject: "carol", Token: tok.Token},
	} {
		_, err := a.Claim(ctx, c)
		assert.Error(t, err, name)
	}
	_, written := channelNamed(t, a, "team")
	assert.False(t, written, "nothing is written for a refused claim")

	got, err := a.Claim(ctx, comm.Claim{Provider: "free1", Conversation: "-5", Subject: "carol", Token: tok.Token})
	require.NoError(t, err, "a person no token named, in its conversation")
	assert.Equal(t, "team", got)
	c, ok := channelNamed(t, a, "team")
	require.True(t, ok)
	assert.Equal(t, "carol", c.Owner, "the claimant owns it")

	_, err = a.Claim(ctx, comm.Claim{Provider: "free1", Conversation: "-5", Subject: "dave", Token: tok.Token})
	assert.ErrorContains(t, err, "no token issued is that one", "a second claim, from anyone")
	c, _ = channelNamed(t, a, "team")
	assert.Equal(t, "carol", c.Owner)
}

func TestAnAgentNeverClaimsAnOpenToken(t *testing.T) {
	a := claimNode(t)
	a.isAgent = func(s string) bool { return s == "wasp" }
	ctx := context.Background()
	tok, err := a.IssueClaim(ctx, teamGroup("team", "-5"), "")
	require.NoError(t, err)
	_, err = a.Claim(ctx, comm.Claim{Provider: "free1", Conversation: "-5", Subject: "wasp", Token: tok.Token})
	assert.ErrorContains(t, err, "only a person claims")
	_, written := channelNamed(t, a, "team")
	assert.False(t, written)

	got, err := a.Claim(ctx, comm.Claim{Provider: "free1", Conversation: "-5", Subject: "alice", Token: tok.Token})
	require.NoError(t, err, "the token refused to the agent is the first person's to post")
	assert.Equal(t, "team", got)
	c, _ := channelNamed(t, a, "team")
	assert.Equal(t, "alice", c.Owner)
}

func TestAnOpenTokenIsIssuedOnlyForAConversationThatIsNoChannel(t *testing.T) {
	a := claimNode(t)
	ctx := context.Background()
	owned := teamGroup("team", "-5")
	owned.Owner = "alice"
	require.NoError(t, putIdentified(ctx, a, owned))

	_, err := a.IssueClaim(ctx, teamGroup("again", "-5"), "")
	assert.ErrorIs(t, err, apitypes.ErrBadRequest, "the conversation is channel team")
	assert.Contains(t, err.Error(), `already channel "team"`)
	_, err = a.IssueClaim(ctx, teamGroup("team", "-9"), "")
	assert.ErrorIs(t, err, apitypes.ErrConflict, "the name is a channel's")
	_, err = a.IssueClaim(ctx, teamGroup("mine", "-9"), "")
	assert.ErrorIs(t, err, apitypes.ErrConflict, "the name is pao.yaml's channel's")
	_, err = a.IssueClaim(ctx, apitypes.ChannelConfigJSON{Name: "dm", Provider: "free1", Target: config.TargetPrivate}, "")
	assert.ErrorIs(t, err, apitypes.ErrBadRequest, "a private conversation is one person's")
	assert.Empty(t, a.claims.by, "no token was issued")
}

func TestAnOpenClaimNeverTakesAChannelMadeWhileItsTokenWaits(t *testing.T) {
	a := claimNode(t)
	ctx := context.Background()
	tok, err := a.IssueClaim(ctx, teamGroup("team", "-5"), "")
	require.NoError(t, err)
	owned := teamGroup("team", "-6")
	owned.Owner = "alice"
	// written as a completed claim writes it, without taking the open token
	require.NoError(t, a.change(func(o config.Orchestrator, m *config.Managed) error {
		_, _, err := a.put(o, m, owned, "")
		return err
	}))
	_, err = a.Claim(ctx, comm.Claim{Provider: "free1", Conversation: "-5", Subject: "carol", Token: tok.Token})
	assert.ErrorContains(t, err, "an open claim never takes a channel")
	c, _ := channelNamed(t, a, "team")
	assert.Equal(t, "alice", c.Owner)
	assert.Equal(t, "-6", c.Target)
}

func TestANewTokenForAConversationReplacesTheOneBefore(t *testing.T) {
	c := newClaimTokens(time.Now)
	first, _, err := c.issue(teamGroup("team", "-5"), where{"free1", "-5", ""}, "")
	require.NoError(t, err)
	second, _, err := c.issue(teamGroup("crew", "-5"), where{"free1", "-5", ""}, "")
	require.NoError(t, err)
	_, err = c.take("free1", "-5", "carol", false, first)
	assert.Error(t, err, "the conversation's earlier token, under another name, is gone")
	p, err := c.take("free1", "-5", "carol", false, second)
	require.NoError(t, err)
	assert.Equal(t, "crew", p.def.Name)
	assert.Equal(t, "carol", p.def.Owner)
}

func TestANewOwnerIsNamedByATokenOnlyTheyComplete(t *testing.T) {
	a := claimNode(t)
	senders := a.senders
	a.senders = func(provider, subject string) ([]string, error) {
		if provider == "free1" && subject == "bob" {
			return []string{"4343"}, nil
		}
		return senders(provider, subject)
	}
	var cleared []config.Channel
	a.ownerChanged = func(was config.Channel, _ string) error { cleared = append(cleared, was); return nil }
	ctx := context.Background()
	team := teamGroup("team", "-5")
	team.Owner = "alice"
	require.NoError(t, putIdentified(ctx, a, team))
	assert.Empty(t, cleared, "a new channel had no owner before")

	c, _ := channelNamed(t, a, "team")
	team.ID, team.Owner = c.ID, "bob"
	tok, err := a.IssueClaim(ctx, team, "")
	require.NoError(t, err)
	for _, who := range []string{"alice", "carol"} {
		_, err := a.Claim(ctx, comm.Claim{Provider: "free1", Conversation: "-5", Subject: who, Token: tok.Token})
		assert.Error(t, err, who)
		c, _ := channelNamed(t, a, "team")
		assert.Equal(t, "alice", c.Owner, "%s: unchanged", who)
	}
	assert.Empty(t, cleared, "nothing is cleared before the claim completes")

	_, err = a.Claim(ctx, comm.Claim{Provider: "free1", Conversation: "-5", Subject: "bob", Token: tok.Token})
	require.NoError(t, err)
	c, _ = channelNamed(t, a, "team")
	assert.Equal(t, "bob", c.Owner)
	require.Len(t, cleared, 1, "what the former owner bound is cleared once")
	assert.Equal(t, "alice", cleared[0].Owner)
	assert.Equal(t, "team", cleared[0].Name)
}

// A claim that changes the owner records the change before writing it, and
// forgets it once what the former owner bound is cleared. One whose clearing
// fails is still a claim: the new owner is written, and the change is kept for
// the next start to finish, which is when the new owner takes the channel
// (ADR-0128 point 3).
func TestAClaimWhoseClearingFailsLeavesItsChangeForTheNextStart(t *testing.T) {
	a := claimNode(t)
	senders := a.senders
	a.senders = func(provider, subject string) ([]string, error) {
		if provider == "free1" && subject == "bob" {
			return []string{"4343"}, nil
		}
		return senders(provider, subject)
	}
	a.pending = &ownerChanges{path: filepath.Join(t.TempDir(), ownerChangesFile)}
	var recorded []ownerChange
	a.ownerChanged = func(config.Channel, string) error {
		var err error
		recorded, err = a.pending.read()
		require.NoError(t, err)
		return errors.New("the bindings could not be written")
	}
	ctx := context.Background()
	team := teamGroup("team", "-5")
	team.Owner = "alice"
	require.NoError(t, putIdentified(ctx, a, team))
	c, _ := channelNamed(t, a, "team")
	team.ID, team.Owner = c.ID, "bob"
	tok, err := a.IssueClaim(ctx, team, "")
	require.NoError(t, err)

	got, err := a.Claim(ctx, comm.Claim{Provider: "free1", Conversation: "-5", Subject: "bob", Token: tok.Token})
	require.NoError(t, err)
	assert.Equal(t, "team", got)
	c, _ = channelNamed(t, a, "team")
	assert.Equal(t, "bob", c.Owner)
	require.Len(t, recorded, 1, "the change was recorded before the clearing")
	pending, err := a.pending.read()
	require.NoError(t, err)
	require.Len(t, pending, 1, "and is kept, its clearing not done")
	assert.Equal(t, "alice", pending[0].Was.Owner)
	assert.Equal(t, "bob", pending[0].Owner)

	var finished []string
	a.pending.finish([]config.Channel{{Name: "team", Owner: "bob"}}, func(was config.Channel, owner string) error {
		finished = append(finished, was.Owner+">"+owner)
		return nil
	})
	assert.Equal(t, []string{"alice>bob"}, finished, "the next start finishes it")
	pending, err = a.pending.read()
	require.NoError(t, err)
	assert.Empty(t, pending)

	a.ownerChanged = func(config.Channel, string) error { return nil }
	team.Owner = "carol"
	a.senders = func(provider, subject string) ([]string, error) { return []string{"4444"}, nil }
	tok, err = a.IssueClaim(ctx, team, "")
	require.NoError(t, err)
	_, err = a.Claim(ctx, comm.Claim{Provider: "free1", Conversation: "-5", Subject: "carol", Token: tok.Token})
	require.NoError(t, err)
	pending, err = a.pending.read()
	require.NoError(t, err)
	assert.Empty(t, pending, "a clearing that succeeds leaves nothing for the next start")
}
