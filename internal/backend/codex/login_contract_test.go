//go:build linux && contract && spike

package codex

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

func TestConfiguredSharedPair(t *testing.T) {
	runConfiguredPair(t, false)
}

func TestConfiguredMixedPair(t *testing.T) {
	runConfiguredPair(t, true)
}

func runConfiguredPair(t *testing.T, privateRight bool) {
	planPrerequisites(t)
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native Codex executable")
	}
	home := t.TempDir()
	_, _, native := npmFixture(t, home)
	require.NoError(t, exec.Command("cp", bin, native).Run())
	pao := filepath.Join(t.TempDir(), "pao")
	output, err := exec.Command("go", "build", "-o", pao, "../../../cmd/pao").CombinedOutput()
	require.NoError(t, err, string(output))
	const workspace = "11111111-1111-4111-8111-111111111111"
	serviceKey := rand.Text()
	both := make(chan struct{})
	var arrived atomic.Int32
	socket := "pao-pair-" + rand.Text()[:8]
	driver := tmux.New(tmux.WithSocket(socket))
	defer func() { _ = exec.Command("tmux", "-L", socket, "kill-server").Run() }()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	var sessions []func()
	var checks []func()
	prompts := []string{rand.Text(), rand.Text()}
	for i, name := range []string{"left", "right"} {
		p, l := fixture(t, home)
		p.Name, p.User, p.LoginOwner, p.Account, p.WorkspaceID = name, "alice", "alice", "work", workspace
		key := serviceKey
		if privateRight && i == 1 {
			p.LoginOwner = ""
			key = rand.Text()
		}
		p.AssignedHome, p.Mode = true, core.ModeAuto
		p.Workdir = filepath.Join(home, name)
		require.NoError(t, os.Mkdir(p.Workdir, 0700))
		p.Transcript.Path = Adapter{}.TranscriptDir(home, p.Workdir)
		p.Startup.Command = "codex" + chatLogin + " --model gpt-6.1-sol"
		m := &modeTrial{mode: p.Mode, home: home, assigned: true}
		var connected atomic.Bool
		srv := mcp.NewServer(&mcp.Implementation{Name: name, Version: "1"}, nil)
		h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+name {
				t.Error("wrong MCP identity", name)
				w.WriteHeader(403)
				return
			}
			connected.Store(true)
			h.ServeHTTP(w, r)
		}))
		t.Cleanup(server.Close)
		l.MCPURL = server.URL + "/mcp"
		m.forward(t, server, p)
		var once sync.Once
		responses := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/backend-api/wham/accounts/check" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"accounts":[{"id":%q,"workspace_backend_origin":"https://chatgpt.com","account_routing_override":"NO_CONSTRAINT"}]}`, workspace)
				return
			}
			if r.URL.Path != "/backend-api/codex/responses" {
				w.WriteHeader(404)
				return
			}
			if r.Method == "GET" {
				w.WriteHeader(426)
				return
			}
			if r.Header.Get("Authorization") != "Bearer "+key || r.Header.Get("ChatGPT-Account-ID") != workspace {
				t.Error("wrong login", name)
				w.WriteHeader(403)
				return
			}
			body := modelRequest(t, r)
			if strings.Contains(body, prompts[1-i]) {
				t.Error("mixed prompts", name)
			}
			if !strings.Contains(body, prompts[i]) {
				writeFixtureReply(w, "background")
				return
			}
			once.Do(func() {
				if arrived.Add(1) == 2 {
					close(both)
				}
			})
			select {
			case <-both:
				writeFixtureReply(w, "reply-"+name)
			case <-ctx.Done():
				w.WriteHeader(408)
			}
		})
		if p.LoginOwner == "" {
			// A valid service login exists. The private agent must still
			// stop until its own login has been set up.
			_, err := (Adapter{}).Command(p, l)
			require.ErrorContains(t, err, "ChatGPT login")
			require.NoFileExists(t, filepath.Join(p.Transcript.Path, "live", "auth.json"))
		}
		if i == 0 || p.LoginOwner == "" {
			writeSubscription(t, p, key, workspace, false)
		}
		env := subscriptionTunnel(t, p, responses, m)
		a := Adapter{}
		plane := control.New(driver, control.WithReady(func(p core.Profile) bool { return a.Ready(p, l) }), control.WithCommand(func(p core.Profile) (string, []string, error) {
			start, err := a.Command(p, l)
			if err != nil {
				return "", nil, err
			}
			return m.wrap(t, p, l, pao, start), append(append(start.Env, env...), "PAO_AGENT_TOKEN="+name, "PAO_MCP_URL="+l.MCPURL, "GIT_ALLOW_PROTOCOL=file"), nil
		}))
		launchReviewed(t, ctx, plane, driver, p, l)
		sessions = append(sessions, func() { require.NoError(t, plane.Deliver(ctx, p, core.Message{Text: prompts[i]})) })
		checks = append(checks, func() {
			require.Eventually(t, func() bool {
				entries, err := mirror.Replay(p.Transcript.Path, Reader{})
				return err == nil && len(entries) == 2 && entries[0].Text == prompts[i] && entries[1].Text == "reply-"+name
			}, 10*time.Second, 100*time.Millisecond, name)
			require.True(t, connected.Load())
			require.True(t, a.Ready(p, l))
		})
	}
	for _, send := range sessions {
		send()
	}
	for _, check := range checks {
		check()
	}
}
