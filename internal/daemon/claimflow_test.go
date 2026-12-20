package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// TestAGroupIsMadeAChannelByItsOwnersClaimPostedThere runs ADR-0083 on a real
// node, through the bot: the operator gets a token for a group channel of
// alice's; bob, who is a person on the bot but not the owner, and a stranger
// post it in the group and are refused; alice posting it privately is refused;
// alice posting it in the group defines the channel in the managed file. The
// token is in no record, and is used once.
func TestAGroupIsMadeAChannelByItsOwnersClaimPostedThere(t *testing.T) {
	svc := &service{}
	ts := httptest.NewServer(http.HandlerFunc(svc.handler))
	t.Cleanup(ts.Close)
	t.Setenv("PAO_TEST_BOT_TOKEN", "tok-1")
	const person, other, stranger, group = 4242, 5151, 6161, -700

	var pao string
	n := startNodeWith(t, map[string]string{"bee": ""}, func(dir, _ string, cfg *config.Config) {
		cfg.Orchestrator.Providers = []config.Provider{botProvider("chat", "PAO_TEST_BOT_TOKEN", ts.URL)}
		cfg.Orchestrator.Channels = []config.Channel{{ID: 1, Name: "chat", Provider: "chat", Owner: "alice", Target: config.TargetPrivate}}
		// the configuration on disk, which the channel pages read and the
		// managed file sits beside, is the one the node runs
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o700))
		pao = filepath.Join(dir, "pao.yaml")
		require.NoError(t, os.WriteFile(pao, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: "+cfg.Orchestrator.StateDir+
			"\ntoken_env: PAO_TOKEN\nmanaged: managed.yaml\nproviders:\n  - name: chat\n    kind: bot\n    credential_env: PAO_TEST_BOT_TOKEN\n    options:\n      endpoint: \""+
			ts.URL+"/bot{token}/{method}\"\n      poll_timeout: 0\nchannels:\n  - id: 1\n    name: chat\n    provider: chat\n    owner: alice\n    target: private\n"), 0o600))
	}, func(o *Options) {
		o.Adapters = builtin.Table()
		o.ConfigPath = pao
		o.StartEnv = func(n string) (string, bool) { return os.LookupEnv(n) }
	})
	ctx := context.Background()
	channelIs(t, n, "chat", "bee")

	for i, who := range []struct {
		name string
		id   int
	}{{"alice", person}, {"bob", other}} {
		if who.name != "alice" { // the node's owner is a person from its first start (ADR-0082)
			require.NoError(t, n.client.AddSubject(ctx, who.name))
		}
		inv, err := n.client.Invite(ctx, who.name, time.Hour)
		require.NoError(t, err)
		svc.push(chatUpdate(1+i, 10+i, who.id, "/register "+inv.Secret))
		lineWith(t, svc, float64(who.id), "registered.")
	}

	team := local.ChannelConfigJSON{Name: "team", Provider: "chat", Owner: "alice", Target: strconv.Itoa(group),
		Groups: []local.GroupConfigJSON{{ID: strconv.Itoa(group), Name: "team", Members: config.MembersOperators}}}
	tok, err := n.client.ClaimChannel(ctx, team)
	require.NoError(t, err)
	require.NotEmpty(t, tok.Token)

	defined := func() bool {
		l, err := n.client.ChannelConfig(ctx)
		require.NoError(t, err)
		for _, c := range l.Channels {
			if c.Name == "team" {
				return true
			}
		}
		return false
	}

	svc.push(groupUpdate(3, 20, other, group, "/claim "+tok.Token))
	lineWith(t, svc, group, "that claim was not accepted")
	svc.push(groupUpdate(4, 21, stranger, group, "/claim "+tok.Token))
	require.Eventually(t, func() bool { return len(svc.texts(group)) == 2 }, 5*time.Second, 20*time.Millisecond)
	assert.Equal(t, "[pao]: that claim was not accepted.", svc.texts(group)[1], "a stranger is told the same")
	svc.push(chatUpdate(5, 22, person, "/claim "+tok.Token))
	lineWith(t, svc, person, "that claim was not accepted")
	assert.False(t, defined(), "not by another person, not by a stranger, not by the owner elsewhere")

	svc.push(groupUpdate(6, 23, person, group, "/claim@paobot "+tok.Token))
	out := lineWith(t, svc, group, `channel "team"`)
	assert.Equal(t, `[pao]: this conversation is channel "team" now. It applies when pao next starts.`, out)
	assert.True(t, defined(), "by its owner, in it")
	mf, err := os.ReadFile(filepath.Join(filepath.Dir(pao), "managed.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(mf), "name: team")

	svc.push(groupUpdate(7, 24, person, group, "/claim "+tok.Token))
	require.Eventually(t, func() bool { return len(svc.texts(group)) == 4 }, 5*time.Second, 20*time.Millisecond)
	assert.Equal(t, "[pao]: that claim was not accepted.", svc.texts(group)[3], "used once")

	rej, err := n.client.Rejected(ctx)
	require.NoError(t, err)
	why := map[string]string{}
	for _, r := range rej {
		assert.NotContains(t, r.Reason, tok.Token)
		assert.NotContains(t, r.Payload, tok.Token, "the token is in no record")
		if r.Kind == "claim" {
			why[r.Sender] = r.Reason
		}
	}
	assert.Contains(t, why[strconv.Itoa(other)], "issued for alice to post, not bob", "the operator reads why")
	assert.Contains(t, why[strconv.Itoa(stranger)], "no person")
	assert.Contains(t, why[strconv.Itoa(person)], "not accepted", "alice's claims are one entry, by sender and place, the last of them")
}
