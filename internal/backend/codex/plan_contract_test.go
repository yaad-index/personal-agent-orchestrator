//go:build contract && spike

package codex

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

// This is a wire compatibility probe. It never authenticates to OpenAI.
// Install a test-only administrator policy inside a disposable mount namespace.
func planPrerequisites(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux mount namespaces")
	}
	if _, err := os.Lstat("/etc/codex"); !os.IsNotExist(err) {
		t.Skip("preserve existing administrator policy")
	}
	for _, bin := range []string{"codex", "tmux", "bwrap"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " missing")
		}
	}
	for _, key := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_ACCESS_TOKEN", "OPENAI_BASE_URL", "ACCESS_TOKEN"} {
		t.Setenv(key, "")
	}
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")
}

func TestPlanProviderTmux(t *testing.T) {
	planPrerequisites(t)
	token := rand.Text()
	for round := range 2 {
		t.Run(fmt.Sprintf("fresh-%d", round), func(t *testing.T) {
			next := rand.Text()
			runPlanPair(t, token, next, nil)
			token = next
		})
	}
}

func runPlanPair(t *testing.T, token, next string, remote *remoteFixture) {
	home := t.TempDir()
	first, l := fixture(t, home)
	second, _ := fixture(t, home)
	first.Name, second.Name = "left", "right"
	first.Startup.Command, second.Startup.Command = "codex --model gpt-6.1-sol", "codex --model gpt-6.1-sol"
	profiles := []core.Profile{first, second}
	challenges := []string{rand.Text(), rand.Text()}
	var mu sync.Mutex
	seen := map[int]bool{}
	both := make(chan struct{})
	m := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return m }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" || r.Header.Get("Authorization") != "Bearer fixture-agent" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	direct := remote != nil && remote.direct
	var current atomic.Value
	current.Store(token)
	responses := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/responses" {
			w.WriteHeader(403)
			return
		}
		var body map[string]json.RawMessage
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid JSON")
			w.WriteHeader(400)
			return
		}
		checkPlanRequest(t, body)
		if remote != nil {
			remote.origin.Do(func() { t.Logf("request originator %q", r.Header.Get("originator")) })
		}
		index := -1
		for i, c := range challenges {
			if strings.Contains(string(body["input"]), c) {
				if index != -1 {
					t.Error("mixed challenges")
					w.WriteHeader(400)
					return
				}
				index = i
			}
		}
		if index < 0 {
			t.Error("missing challenge")
			w.WriteHeader(400)
			return
		}
		mu.Lock()
		followup := seen[index]
		expected := token
		if (!direct && followup) || (direct && strings.Contains(string(body["input"]), "resumed-turn")) {
			expected = next
		}
		if r.Header.Get("Authorization") != "Bearer "+expected {
			mu.Unlock()
			t.Error("missing or stale bearer for this phase")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !followup {
			seen[index] = true
			if len(seen) == 2 {
				// Neither response can trigger a tool follow-up until both
				// original requests have arrived and the account has rotated.
				current.Store(next)
				close(both)
			}
		}
		mu.Unlock()
		select {
		case <-both:
			if !followup {
				writeImageProbe(w)
				return
			}
			if !strings.Contains(string(body["input"]), "fixture-policy-denied") {
				t.Error("expected managed hook rejection")
			}
			if strings.Contains(string(body["input"]), "resumed-turn") {
				writeFixtureReply(w, "resumed-"+challenges[index])
				return
			}
			if strings.Contains(string(body["input"]), "continue-"+challenges[index]) {
				writeFixtureReply(w, "continued-"+challenges[index])
				return
			}
			writeFixtureReply(w, "answer-"+challenges[index])
		case <-r.Context().Done():
		case <-time.After(8 * time.Second):
			t.Error("requests did not overlap")
			w.WriteHeader(408)
		}
	})
	var fills [2]atomic.Int32
	proxyEnv := map[string][]string{}
	a := Adapter{endpoint: "https://a.test/v1"}
	if direct {
		local := httptest.NewServer(responses)
		defer local.Close()
		a.endpoint = local.URL + "/v1"
	} else {
		for i, p := range profiles {
			proxyEnv[p.Name] = proxyFixtureEnv(t, p.Name, "ACCESS_TOKEN", func() string { return current.Load().(string) }, responses, &fills[i])
		}
	}
	socket := "pao-plan-" + rand.Text()[:10]
	if remote != nil {
		remote.startNode(t, socket, profiles...)
	}
	driver := tmux.New(tmux.WithSocket(socket))
	defer func() { _ = exec.Command("tmux", "-L", socket, "kill-server").Run() }()
	// Managed hooks have no per-user trust entry. A SessionStart marker
	// observes the fixture policy loading independently of production Ready.
	marker := func(p core.Profile) string { return filepath.Join(p.Workdir, "started") }
	plane := control.New(driver, control.WithCommand(func(p core.Profile) (string, []string, error) {
		if remote != nil {
			if s := remote.sessions[p.Name]; s != nil {
				return s.tui + " resume " + backend.ShellQuote(s.resume), s.env, nil
			}
		}
		s, err := a.Command(p, l)
		if err != nil {
			return "", nil, err
		}
		// Substitute the documented plan provider settings only in the temporary home.
		path := filepath.Join(p.Transcript.Path, "live", "config.toml")
		b, err := os.ReadFile(path)
		if err != nil {
			return "", nil, err
		}
		cfg := strings.Replace(string(b), `env_key = "OPENAI_API_KEY"`, `env_key = "ACCESS_TOKEN"
requires_openai_auth = false
supports_websockets = false`, 1)
		if err := os.WriteFile(path, []byte(cfg), 0600); err != nil {
			return "", nil, err
		}
		policy := filepath.Join(p.Transcript.Path, "requirements.toml")
		contents := fmt.Sprintf(`allow_managed_hooks_only = true
[features]
hooks = true
[[hooks.SessionStart]]
[[hooks.SessionStart.hooks]]
type = "command"
command = %q
[[hooks.PreToolUse]]
matcher = ".*"
[[hooks.PreToolUse.hooks]]
type = "command"
command = "echo fixture-policy-denied >&2; exit 2"
`, "touch "+backend.ShellQuote(marker(p)))
		if err := os.WriteFile(policy, []byte(contents), 0600); err != nil {
			return "", nil, err
		}
		cmd := strings.Replace(s.Command, "OPENAI_API_KEY", "ACCESS_TOKEN", 1)
		// The synthetic policy and /etc overlay exist only for this process.
		live := backend.ShellQuote(filepath.Dir(path))
		wd := backend.ShellQuote(p.Workdir)
		wrapper := "exec bwrap --die-with-parent --unshare-user --ro-bind / / --dev-bind /dev /dev" +
			" --tmpfs /etc --ro-bind /etc/passwd /etc/passwd --ro-bind /etc/group /etc/group --ro-bind /etc/hosts /etc/hosts" +
			" --bind " + live + " " + live + " --bind " + wd + " " + wd +
			" --ro-bind " + backend.ShellQuote(policy) + " /etc/codex/requirements.toml -- codex"
		cmd = strings.Replace(cmd, "exec codex", wrapper, 1)
		env := append(s.Env, proxyEnv[p.Name]...)
		env = append(env, "PAO_AGENT_TOKEN=fixture-agent", "PAO_MCP_URL="+srv.URL+"/mcp")
		requireNoFixtureToken(t, cmd+"\n"+cfg+"\n"+strings.Join(env, "\n"), token, next)
		if remote != nil {
			if direct {
				env = append(env, "ACCESS_TOKEN="+token)
			}
			tui, clientEnv, err := remote.launch(t, p, cmd, env)
			requireNoFixtureToken(t, tui+strings.Join(clientEnv, "\n"), token, next)
			return tui, clientEnv, err
		}
		return cmd, env, nil
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	pid := func(p core.Profile) string {
		out, err := exec.CommandContext(ctx, "tmux", "-L", socket, "list-panes", "-t", "="+tmux.SessionName(p.Name), "-F", "#{pane_pid}").Output()
		require.NoError(t, err)
		require.NotEmpty(t, out)
		return string(out)
	}
	pids := map[string]string{}
	for _, p := range profiles {
		require.NoError(t, plane.Launch(ctx, p))
		pids[p.Name] = pid(p)
		require.False(t, a.Ready(p, l), "production readiness still requires per-home hook review")
		t.Logf("%s loaded managed policy without interactive review", p.Name)
	}
	if remote != nil {
		remote.attach(t, socket, first.Name, "", "")
	}
	for i, p := range profiles {
		require.NoError(t, plane.Deliver(ctx, p, core.Message{Text: challenges[i]}))
	}
	for i, p := range profiles {
		require.Eventually(t, func() bool {
			entries, err := mirror.Replay(p.Transcript.Path, Reader{})
			return err == nil && len(entries) >= 2 && entries[0].Text == challenges[i] && entries[len(entries)-1].Text == "answer-"+challenges[i]
		}, 12*time.Second, 100*time.Millisecond)
		require.NoError(t, plane.Deliver(ctx, p, core.Message{Text: "continue-" + challenges[i]}))
	}
	for i, p := range profiles {
		require.Eventually(t, func() bool {
			entries, err := mirror.Replay(p.Transcript.Path, Reader{})
			return err == nil && len(entries) >= 4 && entries[0].Text == challenges[i] && entries[len(entries)-2].Text == "continue-"+challenges[i] && entries[len(entries)-1].Text == "continued-"+challenges[i]
		}, 12*time.Second, 100*time.Millisecond)
		require.Equal(t, pids[p.Name], pid(p))
		if !direct {
			require.GreaterOrEqual(t, fills[i].Load(), int32(3))
		}
		path, err := (Reader{}).LocateTranscript(p.Transcript.Path)
		require.NoError(t, err)
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		requireNoFixtureToken(t, string(raw), token, next)
		require.False(t, strings.Contains(string(raw), challenges[1-i]), "peer challenge in rollout")
		_, err = os.Stat(marker(p))
		require.NoError(t, err)
		if remote != nil {
			replacement := ""
			if direct {
				replacement = next
			}
			session := remote.sessions[p.Name]
			// Keep the first TUI alive. Recreate the second with the exact thread ID.
			if i == 1 {
				require.NoError(t, plane.Kill(ctx, p))
			}
			session.restart(t, raw, replacement)
			if i == 0 {
				require.Eventually(t, func() bool {
					pane, _ := driver.Capture(ctx, p.Name)
					return strings.Contains(pane, "for shortcuts") && !strings.Contains(pane, "Reconnecting")
				}, 10*time.Second, 250*time.Millisecond)
				require.Equal(t, pids[p.Name], pid(p))
			} else {
				require.NoError(t, plane.Launch(ctx, p))
				require.NotEqual(t, pids[p.Name], pid(p))
			}
			remote.attach(t, socket, p.Name, "resumed-turn", "resumed-"+challenges[i])
			require.Eventually(t, func() bool {
				entries, err := mirror.Replay(p.Transcript.Path, Reader{})
				return err == nil && len(entries) >= 6 && entries[0].Text == challenges[i] && entries[len(entries)-1].Text == "resumed-"+challenges[i]
			}, 10*time.Second, 100*time.Millisecond)
			after, err := (Reader{}).LocateTranscript(p.Transcript.Path)
			require.NoError(t, err)
			require.Equal(t, path, after)
			final, err := os.ReadFile(after)
			require.NoError(t, err)
			requireNoFixtureToken(t, string(final), token, next)
			require.False(t, strings.Contains(string(final), challenges[1-i]))
		}
		require.NoError(t, plane.Kill(ctx, p))
	}
}

func requireNoFixtureToken(t *testing.T, data string, tokens ...string) {
	t.Helper()
	for _, token := range tokens {
		if strings.Contains(data, token) {
			t.Fatal("unexpected fixture credential in checked data")
		}
	}
}

func checkPlanRequest(t *testing.T, b map[string]json.RawMessage) {
	t.Helper()
	if string(b["stream"]) != "true" || string(b["store"]) != "false" || !strings.HasPrefix(string(b["input"]), "[") {
		t.Error("plan requires streaming, store=false and input array")
	}
	for _, key := range strings.Fields("background conversation max_output_tokens max_tool_calls metadata moderation multi_agent prompt prompt_cache_retention safety_identifier temperature top_logprobs top_p truncation user previous_response_id") {
		if _, ok := b[key]; ok {
			t.Errorf("unsupported plan field %s", key)
		}
	}
	if strings.Contains(string(b["input"]), `"type":"additional_tools"`) {
		if strings.Contains(string(b["input"]), `"type":"tool_search"`) {
			t.Error("unexpected tool_search")
		}
		if len(b["tools"]) == 0 {
			return
		}
	}
	var tools []struct{ Type string }
	if json.Unmarshal(b["tools"], &tools) != nil {
		t.Error("invalid tools")
		return
	}
	for _, tool := range tools {
		switch tool.Type {
		case "namespace", "web_search":
		default:
			t.Errorf("top-level tool %q", tool.Type)
		}
	}
}

// TestSubscriptionRotation uses synthetic credentials exclusively.
func TestSubscriptionRotation(t *testing.T) {
	for _, bin := range []string{"codex", "tmux"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " missing")
		}
	}
	for _, mode := range []string{"single-writer", "service-writer", "updated", "pinned"} {
		t.Run(mode, func(t *testing.T) { runCLI(t, mode) })
	}
}

func writeImageProbe(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprint(w, `event: response.created
data: {"type":"response.created","response":{"id":"resp_tool"}}

event: response.output_item.done
data: {"type":"response.output_item.done","item":{"type":"function_call","id":"fc_test","call_id":"call_test","name":"view_image","arguments":"{\"path\":\"does-not-exist.png\"}"}}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_tool","object":"response","status":"completed"}}

`)
}
