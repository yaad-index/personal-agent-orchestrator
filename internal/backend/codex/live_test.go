//go:build contract

package codex_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/codex"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
)

// TestLiveSubscription sends one real prompt per selected agent. The operator
// performs login and lifecycle steps privately (docs/design/runtime-tests.md).
// Never print the config, provider data, messages or underlying errors here.
func TestLiveSubscription(t *testing.T) {
	if os.Getenv("PAO_LIVE_SUBSCRIPTION") != "authorized" {
		t.Skip("no operator authorization for live subscription use")
	}
	for _, key := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_ACCESS_TOKEN", "OPENAI_BASE_URL"} {
		if os.Getenv(key) != "" {
			t.Fatal("remove API credentials and overrides before testing")
		}
	}
	names := strings.Split(os.Getenv("PAO_LIVE_AGENTS"), ",")
	if len(names) > 2 || names[0] == "" || (len(names) == 2 && (names[1] == "" || names[1] == names[0])) {
		t.Fatal("select one or two distinct authorized agents")
	}
	token := os.Getenv("PAO_TOKEN")
	if token == "" {
		t.Fatal("missing local operator token")
	}
	cfg, err := config.LoadWithoutMesh(os.Getenv("PAO_LIVE_CONFIG"))
	if err != nil {
		t.Fatal("cannot load the acceptance node configuration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	client := liveClient(cfg, token)
	backends, err := client.Backends(ctx)
	if err != nil {
		t.Fatal("cannot query local backends")
	}
	var profiles []core.Profile
	var answers []string
	for _, name := range names {
		p, ok := authorizedProfile(name, cfg.Profiles, backends)
		if !ok || !(codex.Adapter{}).Reviewed(p) {
			t.Fatal("expected a signed-in local workspace with reviewed hooks")
		}
		if len(profiles) > 0 && (profiles[0].WorkspaceID == p.WorkspaceID || profiles[0].Account == p.Account || profiles[0].Transcript.Path == p.Transcript.Path) {
			t.Fatal("expected independent accounts, workspaces and homes")
		}
		profiles = append(profiles, p)
		var nonce [12]byte
		rand.Read(nonce[:])
		answers = append(answers, hex.EncodeToString(nonce[:]))
	}
	for i, p := range profiles {
		rep, err := client.Post(ctx, "human", "Reply with exactly this text and nothing else: "+answers[i], "name", p.Name)
		if err != nil || len(rep.Results) != 1 || rep.Results[0].Error != "" {
			t.Fatal("challenge delivery failed")
		}
	}
	for {
		complete := true
		for i, p := range profiles {
			entries, err := mirror.Replay(p.Transcript.Path, codex.Reader{})
			if err != nil {
				t.Fatal("cannot read the private rollout")
			}
			done, valid := checkReply(entries, answers, i)
			if !valid {
				t.Fatal("duplicate or cross-account challenge in rollout")
			}
			complete = complete && done
		}
		if complete {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("missing exact subscription response")
		case <-time.After(time.Second):
		}
	}
	if len(names) == 1 {
		t.Run("isolation", func(t *testing.T) { t.Skip("second authorized workspace not selected") })
	}
}

// LoadWithoutMesh applies the default and validates the loopback listener.
// Keep both backend discovery and delivery on that node, even on redirect.
func liveClient(cfg *config.Config, token string) *local.Client {
	return &local.Client{
		URL:   "http://" + cfg.Orchestrator.Listen,
		Token: token,
		HTTP: &http.Client{
			Transport:     &http.Transport{},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func TestLiveClientUsesConfiguredListener(t *testing.T) {
	for _, listen := range []string{config.DefaultListen, "127.0.0.1:18443", "[::1]:18444"} {
		cfg := &config.Config{Orchestrator: config.Orchestrator{Listen: listen}}
		require.Equal(t, "http://"+listen, liveClient(cfg, "fixture").URL)
	}
}

func authorizedProfile(name string, profiles []core.Profile, backends []local.BackendJSON) (core.Profile, bool) {
	for _, p := range profiles {
		if p.Name != name || p.Backend != codex.Name || p.Node != "" || p.WorkspaceID == "" || p.Account == "" {
			continue
		}
		for _, b := range backends {
			if b.Name != codex.Name {
				continue
			}
			for _, a := range b.Agents {
				if a.Name == name && a.Account == p.Account && a.Node == "" && a.State == "running" && !a.Temporary {
					return p, true
				}
			}
		}
	}
	return core.Profile{}, false
}

func checkReply(entries []core.Entry, answers []string, index int) (bool, bool) {
	count := 0
	for _, e := range entries {
		for i, s := range answers {
			if i != index && strings.Contains(e.Text, s) {
				return false, false
			}
		}
		if e.Role == "assistant" && strings.TrimSpace(e.Text) == answers[index] {
			count++
		}
	}
	return count == 1, count <= 1
}

func TestSubscriptionReplyIsolation(t *testing.T) {
	answers := []string{"first-nonce", "second-nonce"}
	entries := []core.Entry{{Role: "user", Text: answers[0]}}
	done, valid := checkReply(entries, answers, 0)
	require.False(t, done)
	require.True(t, valid)
	reply := core.Entry{Role: "assistant", Text: answers[0]}
	entries = append(entries, reply)
	done, valid = checkReply(entries, answers, 0)
	require.True(t, done && valid)
	_, valid = checkReply(entries, answers, 1)
	require.False(t, valid)
	_, valid = checkReply(append(entries, reply), answers, 0)
	require.False(t, valid)
}

func TestLiveProfileSelection(t *testing.T) {
	profiles := []core.Profile{{Name: "one", Backend: codex.Name, Account: "work", WorkspaceID: "workspace"}}
	agent := local.BackendAgentJSON{Name: "one", State: "running", Account: "work"}
	matches := func(a local.BackendAgentJSON) bool {
		_, ok := authorizedProfile("one", profiles, []local.BackendJSON{{Name: codex.Name, Agents: []local.BackendAgentJSON{a}}})
		return ok
	}
	require.True(t, matches(agent))
	for _, change := range []func(*local.BackendAgentJSON){
		func(a *local.BackendAgentJSON) { a.Node = "remote" },
		func(a *local.BackendAgentJSON) { a.Account = "other" },
		func(a *local.BackendAgentJSON) { a.Temporary = true },
		func(a *local.BackendAgentJSON) { a.State = "stopped" },
	} {
		other := agent
		change(&other)
		require.False(t, matches(other))
	}
	profiles[0].WorkspaceID = ""
	require.False(t, matches(agent))
}
