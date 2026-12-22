//go:build linux && contract && spike

package codex

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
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

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

func commonProvider(t *testing.T, key string, prompts map[string]string, read map[string]chan struct{}) http.Handler {
	var mu sync.Mutex
	seen := map[string]bool{}
	both := make(chan struct{})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/backend-api/wham/accounts/check":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"accounts":[{"id":"fixture","workspace_backend_origin":"https://chatgpt.com","account_routing_override":"NO_CONSTRAINT"}]}`)
			return
		case "/backend-api/codex/responses":
			if r.Method == "GET" {
				w.WriteHeader(426)
				return
			}
		default:
			w.WriteHeader(404)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+key || r.Header.Get("ChatGPT-Account-ID") != "fixture" {
			t.Error("wrong login")
			w.WriteHeader(403)
			return
		}
		b, err := workerRequest(r)
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		body := string(b)
		for name, prompt := range prompts {
			if !strings.Contains(body, prompt) {
				continue
			}
			for other, c := range prompts {
				if other != name && (strings.Contains(body, c) || strings.Contains(body, "denied-"+other)) {
					t.Error("mixed panes")
				}
			}
			if strings.Contains(body, "call_test") {
				if strings.Contains(body, "again-"+prompt) {
					prompt = "again-" + prompt
				}
				// Require the follower to see this prompt before sending its answer.
				select {
				case <-read[prompt]:
					writeFixtureReply(w, "answer-"+prompt)
				case <-r.Context().Done():
				case <-time.After(22 * time.Second):
					t.Error("prompt never streamed")
					w.WriteHeader(408)
				}
				return
			}
			mu.Lock()
			if !seen[name] {
				seen[name] = true
				if len(seen) == 2 {
					close(both)
				}
			}
			mu.Unlock()
			select {
			case <-both:
				writeImageProbe(w)
			case <-time.After(10 * time.Second):
				t.Error("no overlap")
				w.WriteHeader(408)
			case <-r.Context().Done():
			}
			return
		}
		writeFixtureReply(w, "background")
	})
}

func TestNativeCommonHome(t *testing.T) {
	planPrerequisites(t)
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native executable")
	}
	for _, private := range []bool{false, true} {
		t.Run(fmt.Sprintf("private-sessions=%t", private), func(t *testing.T) { runCommonHome(t, bin, private) })
	}
}
func runCommonHome(t *testing.T, bin string, private bool) {
	base := t.TempDir()
	left, _ := fixture(t, base)
	right, _ := fixture(t, base)
	left.Name, right.Name = "left", "right"
	profiles := []core.Profile{left, right}
	prompts := map[string]string{"left": rand.Text(), "right": rand.Text()}
	read := map[string]chan struct{}{}
	for _, prompt := range prompts {
		read[prompt] = make(chan struct{})
		read["again-"+prompt] = make(chan struct{})
	}
	key := rand.Text()
	env := subscriptionEnv(t, left, key, "fixture", commonProvider(t, key, prompts, read), nil)
	home := filepath.Join(left.Transcript.Path, "live")
	cfg := `check_for_update_on_startup=false
model="gpt-6.1-sol"
cli_auth_credentials_store="file"
forced_login_method="chatgpt"
approval_policy="never"
`
	project := t.TempDir()
	roots := map[string]string{}
	commands := map[string]string{}
	calls := map[string]*atomic.Int32{}
	for _, p := range profiles {
		cfg += fmt.Sprintf("[projects.%q]\ntrust_level=\"trusted\"\n", p.Workdir)
		calls[p.Name] = new(atomic.Int32)
		roots[p.Name] = home
		if private {
			roots[p.Name] = t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(roots[p.Name], "sessions"), 0700))
		}
		commands[p.Name] = commonCommand(t, p, bin, home, project, roots[p.Name], env, calls[p.Name])
	}
	config := filepath.Join(home, "config.toml")
	require.NoError(t, os.WriteFile(config, []byte(cfg), 0600))
	socket := "pao-common-" + rand.Text()[:10]
	driver := tmux.New(tmux.WithSocket(socket))
	defer func() { _ = exec.Command("tmux", "-L", socket, "kill-server").Run() }()
	plane := control.New(driver, control.WithCommand(func(p core.Profile) (string, []string, error) { return commands[p.Name], nil, nil }))
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	defer func() {
		if t.Failed() {
			for _, p := range profiles {
				b, _ := driver.Capture(ctx, p.Name)
				t.Log(b)
			}
		}
	}()
	ids := map[string]bool{}
	for _, prefix := range []string{"", "again-"} {
		for _, p := range profiles {
			calls[p.Name].Store(0)
			require.NoError(t, plane.Launch(ctx, p))
		}
		for _, p := range profiles {
			require.NoError(t, plane.Deliver(ctx, p, core.Message{Text: prefix + prompts[p.Name]}))
		}
		for _, p := range profiles {
			prompt := prefix + prompts[p.Name]
			id := checkCommonStream(t, ctx, roots[p.Name], p, prompt, read[prompt])
			require.FileExists(t, filepath.Join(project, p.Name))
			gate, err := os.ReadFile(filepath.Join(p.Workdir, "gated"))
			require.NoError(t, err)
			var pre struct {
				ID string `json:"session_id"`
			}
			require.NoError(t, json.Unmarshal(gate, &pre))
			require.Equal(t, id, pre.ID)
			require.False(t, ids[id])
			ids[id] = true
			require.Positive(t, calls[p.Name].Load())
			require.Eventually(t, func() bool { pane, _ := driver.Capture(ctx, p.Name); return strings.Contains(pane, "denied-"+p.Name) }, 5*time.Second, 100*time.Millisecond)
			if prefix != "" {
				visible, err := os.ReadFile(filepath.Join(p.Workdir, "visible"))
				require.NoError(t, err)
				for name, prior := range prompts {
					if private && name != p.Name {
						require.NotContains(t, string(visible), "answer-"+prior)
					} else {
						require.Contains(t, string(visible), "answer-"+prior)
					}
				}
			}
		}
		for _, p := range profiles {
			require.NoError(t, plane.Kill(ctx, p))
			require.NoError(t, os.Remove(filepath.Join(p.Workdir, "started")))
		}
	}
	b, err := os.ReadFile(config)
	require.NoError(t, err)
	// The TUI may append its own screen reader and model notices.
	require.True(t, strings.HasPrefix(string(b), cfg))
	require.NotContains(t, string(b), "mcp_servers")
}

// Background sessions can emit additional SessionStart events without
// a transcript. Only bind a persisted session, then verify its ID and cwd.
type commonReader struct {
	Reader
	id, cwd string
}

func (r commonReader) LocateTranscript(home string) (string, error) {
	files, err := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*-"+r.id+".jsonl"))
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", os.ErrNotExist
	}
	if len(files) != 1 {
		return "", errors.New("duplicate session")
	}
	f, err := os.Open(files[0])
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	var meta struct {
		Type    string
		Payload struct{ ID, Cwd string }
	}
	if err := json.NewDecoder(f).Decode(&meta); err != nil {
		return "", err
	}
	if meta.Type != "session_meta" || meta.Payload.ID != r.id || meta.Payload.Cwd != r.cwd {
		return "", errors.New("session mismatch")
	}
	return files[0], nil
}

func checkCommonStream(t *testing.T, ctx context.Context, home string, p core.Profile, prompt string, read chan struct{}) string {
	t.Helper()
	type start struct {
		ID   string `json:"session_id"`
		Path string `json:"transcript_path"`
		Cwd  string
	}
	var hook start
	require.Eventually(t, func() bool {
		b, err := os.ReadFile(filepath.Join(p.Workdir, "started"))
		if err != nil {
			return false
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		var selected []start
		for dec.More() {
			var event start
			if dec.Decode(&event) != nil {
				return false
			}
			if event.Path != "" {
				selected = append(selected, event)
			}
		}
		if len(selected) != 1 {
			return false
		}
		hook = selected[0]
		return true
	}, 15*time.Second, 100*time.Millisecond)
	require.True(t, strings.HasSuffix(hook.Path, "-"+hook.ID+".jsonl"))
	require.Equal(t, p.Workdir, hook.Cwd)
	require.Regexp(t, "^[0-9a-f-]{36}$", hook.ID)
	r := commonReader{id: hook.ID, cwd: p.Workdir}
	m := mirror.Mirror{Reader: r, Poll: 50 * time.Millisecond}
	follow, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	var messages []string
	require.NoError(t, m.Follow(follow, home, mirror.FromStart, func(e core.Entry) {
		if e.Kind == core.KindMessage {
			messages = append(messages, e.Text)
			if len(messages) == 1 && e.Text == prompt {
				close(read)
			}
			if len(messages) >= 2 {
				stop()
			}
		}
	}))
	want := []string{prompt, "answer-" + prompt}
	require.Equal(t, want, messages)
	entries, err := mirror.Replay(home, r)
	require.NoError(t, err)
	messages = nil
	for _, e := range entries {
		if e.Kind == core.KindMessage {
			messages = append(messages, e.Text)
		}
	}
	require.Equal(t, want, messages)
	return hook.ID
}

func commonCommand(t *testing.T, p core.Profile, bin, home, project, root string, env []string, calls *atomic.Int32) string {
	t.Helper()
	m := mcp.NewServer(&mcp.Implementation{Name: p.Name, Version: "1"}, nil)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return m }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+p.Name {
			t.Error("wrong MCP token")
			w.WriteHeader(403)
			return
		}
		calls.Add(1)
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	dir := filepath.Join(p.Workdir, ".codex")
	require.NoError(t, os.Mkdir(dir, 0700))
	local := fmt.Sprintf("[mcp_servers.pao]\nurl=%q\nbearer_token_env_var=\"PAO_AGENT_TOKEN\"\nrequired=true\n", srv.URL+"/mcp")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte(local), 0600))
	policy := filepath.Join(t.TempDir(), "requirements.toml")
	rules := fmt.Sprintf(`allow_managed_hooks_only=true
[features]
hooks=true
[[hooks.SessionStart]]
[[hooks.SessionStart.hooks]]
type="command"
command="cat >> started; touch project/%s"
[[hooks.PreToolUse]]
matcher=".*"
[[hooks.PreToolUse.hooks]]
type="command"
command="cat > gated; grep -rho 'answer-[A-Z2-7]*' /home/test/.codex/sessions > visible; echo denied-%s >&2; exit 2"
`, p.Name, p.Name)
	require.NoError(t, os.WriteFile(policy, []byte(rules), 0600))
	args := nativeFixtureArgs(bin, fixtureSocketDir(t), fmt.Sprintf("/tmp/codex-daemon-%d", os.Getuid()))
	for _, v := range env {
		k, value, _ := strings.Cut(v, "=")
		if k == "OPENAI_API_KEY" {
			continue
		}
		if k == "SSL_CERT_FILE" {
			args = append(args, "--ro-bind", value, "/opt/roots")
			value = "/opt/roots"
		}
		args = append(args, "--setenv", k, value)
	}
	args = append(args, "--unsetenv", "CODEX_HOME", "--setenv", "PAO_AGENT_TOKEN", p.Name,
		"--ro-bind", policy, "/etc/codex/requirements.toml", "--bind", home, "/home/test/.codex",
		"--bind", p.Workdir, p.Workdir, "--bind", project, filepath.Join(p.Workdir, "project"))
	if root != home {
		args = append(args, "--bind", filepath.Join(root, "sessions"), "/home/test/.codex/sessions")
	}
	args = append(args, "--chdir", p.Workdir, "--", "/opt/codex", "--model", "gpt-6.1-sol", "--no-daemon", "--no-alt-screen")
	for i, v := range args {
		args[i] = backend.ShellQuote(v)
	}
	return "exec bwrap " + strings.Join(args, " ")
}
