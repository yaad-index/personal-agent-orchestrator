package daemon

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// ownerOf is the owner of the channel named name as the file has it.
func ownerOf(t *testing.T, a *channelConfigAPI, name string) string {
	t.Helper()
	ch, ok := channelNamed(t, a, name)
	require.True(t, ok, "channel %s", name)
	return ch.Owner
}

// bobsChannel is a private channel of bob's on free1.
func bobsChannel(name string) apitypes.ChannelConfigJSON {
	return apitypes.ChannelConfigJSON{Name: name, Provider: "free1", Owner: "bob", Target: config.TargetPrivate}
}

// A person's claim carries them: when the channel it names is given to
// someone else after the token was issued (here by a sync writing the file),
// posting the token no longer moves it (#1143).
func TestAPersonsClaimDoesNotTakeAChannelGivenToSomeoneElseSinceItWasIssued(t *testing.T) {
	a := claimNode(t)
	a.senders = func(string, string) ([]string, error) { return []string{"1"}, nil }
	ctx := context.Background()

	tok, err := a.IssueClaim(ctx, bobsChannel("ui"), "bob")
	require.NoError(t, err)
	// the sync: another writer of the same file defines ui as alice's
	require.NoError(t, putIdentified(ctx, channelAPI(t, a.path, nil), uiChannel(0, "ui", "free1")))

	_, err = a.Claim(ctx, comm.Claim{Provider: "free1", Subject: "bob", Token: tok.Token})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `channel "ui" is not yours`)
	assert.Equal(t, "alice", ownerOf(t, a, "ui"), "alice keeps her channel")
}

// swapOwnerOnWrite makes a sync give the channel named name to alice between a
// change's read and its write, as managedrace_test does for a delete.
func swapOwnerOnWrite(t *testing.T, a *channelConfigAPI, mf, name string) *int {
	t.Helper()
	ctx := context.Background()
	before, err := os.ReadFile(mf)
	require.NoError(t, err)
	ch := uiChannel(0, name, "free1")
	require.NoError(t, putIdentified(ctx, channelAPI(t, a.path, nil), ch))
	synced, err := os.ReadFile(mf)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(mf, before, 0o600))
	require.Equal(t, "bob", ownerOf(t, a, name))

	writes := 0
	a.nb.Own = func(file string, _ []byte, _ string, write func() error) error {
		if writes == 0 {
			require.NoError(t, os.WriteFile(file, synced, 0o600))
		}
		writes++
		return write()
	}
	return &writes
}

// The store checks a person's ownership inside the edit that writes the file,
// and again when the edit is made again after a sync: a channel given to
// someone else between the check and the write is neither removed nor
// changed (#1143).
func TestAPersonsChangeChecksTheOwnerAsTheFileIsWritten(t *testing.T) {
	for _, op := range []string{"delete", "put"} {
		t.Run(op, func(t *testing.T) {
			pao, mf := channelNode(t, true)
			a := channelAPI(t, pao, nil)
			ctx := context.Background()
			require.NoError(t, putIdentified(ctx, a, bobsChannel("ui")))
			writes := swapOwnerOnWrite(t, a, mf, "ui")

			if op == "delete" {
				err := a.Delete(ctx, "ui", "bob")
				require.ErrorIs(t, err, apitypes.ErrNotFound)
			} else {
				ch, ok := channelNamed(t, a, "ui")
				require.True(t, ok)
				def := ch.ChannelConfigJSON
				def.Owner = "bob"
				err := a.Put(ctx, def, "bob")
				require.ErrorIs(t, err, apitypes.ErrNotFound)
			}
			assert.Positive(t, *writes, "the check passed on the file as first read")
			assert.Equal(t, "alice", ownerOf(t, a, "ui"), "the channel the sync gave alice is kept as hers")
		})
	}
}

// A person's token never replaces a token issued to someone else and not
// used yet, for the same name or the same conversation; the admin's does, and
// one that expired no longer holds its place (#1143).
func TestAPersonCannotVoidSomeoneElsesPendingClaim(t *testing.T) {
	clk := &clock{time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)}
	c := newClaimTokens(clk.now)
	group := func(name, owner string) (apitypes.ChannelConfigJSON, where) {
		return apitypes.ChannelConfigJSON{Name: name}, where{"tg", "-5", owner}
	}

	def, at := group("team", "alice")
	alices, _, err := c.issue(def, at, "alice")
	require.NoError(t, err)

	def, at = group("crew", "bob")
	_, _, err = c.issue(def, at, "bob")
	require.ErrorIs(t, err, apitypes.ErrConflict, "the same conversation")
	_, _, err = c.issue(apitypes.ChannelConfigJSON{Name: "team"}, where{"tg", config.TargetPrivate, "bob"}, "bob")
	require.ErrorIs(t, err, apitypes.ErrConflict, "the same name")
	_, err = c.take("tg", "-5", "alice", false, alices)
	require.NoError(t, err, "alice's token still stands")

	def, at = group("team", "alice")
	_, _, err = c.issue(def, at, "alice")
	require.NoError(t, err)
	_, _, err = c.issue(def, at, "alice")
	require.NoError(t, err, "a person replaces their own")
	clk.t = clk.t.Add(claimTTL + time.Second)
	def, at = group("crew", "bob")
	_, _, err = c.issue(def, at, "bob")
	require.NoError(t, err, "an expired token holds no place")
	def, at = group("team", "alice")
	_, _, err = c.issue(def, at, "")
	require.NoError(t, err, "the admin replaces any")
}
