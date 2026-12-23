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

func commonProvider(t *testing.T, key string, prompts map[string]string, read map[string]chan struct{}, expiry *pairedExpiry) http.Handler {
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
		old := r.Header.Get("Authorization") == "Bearer "+key
		if (!old && (expiry == nil || r.Header.Get("Authorization") != "Bearer "+expiry.fresh)) || r.Header.Get("ChatGPT-Account-ID") != "fixture" {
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
		if expiry != nil {
			// Background title requests can carry a copy of the prompt.
			var req struct{ Model string }
			if json.Unmarshal(b, &req) != nil {
				t.Error("invalid model request")
				w.WriteHeader(400)
				return
			}
			if req.Model != "gpt-6.1-sol" {
				writeFixtureReply(w, "background")
				return
			}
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
			result := strings.Contains(body, "call_test")
			reader := expiry.reader(name) && !strings.Contains(body, "again-"+prompt)
			if reader && result {
				if !strings.Contains(body, "denied-right") {
					t.Error("missing original gate denial")
				}
				if old {
					n := expiry.rejected.Add(1)
					if n != 1 && expiry.blocked == nil {
						t.Error("repeated stale tool result")
						w.WriteHeader(403)
						return
					}
					if n == 1 {
						close(expiry.result)
					}
					expiry.expire(t, w, name, true)
					return
				}
				expiry.retried.Add(1)
			} else if expiry != nil && old && (result || strings.Contains(body, "again-"+prompt)) {
				t.Error("old credential after renewal")
				w.WriteHeader(403)
				return
			}
			if result {
				if strings.Contains(body, "again-"+prompt) {
					prompt = "again-" + prompt
				} else if strings.Contains(body, "new-"+prompt) {
					prompt = "new-" + prompt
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
				if reader {
					if !old {
						t.Error("reader restarted the tool call after renewal")
					}
				} else if expiry != nil && expiry.result != nil && old && name == "left" {
					select {
					case <-expiry.result:
					case <-time.After(8 * time.Second):
						t.Error("no reader tool result")
					}
				}
				if !reader && expiry != nil && expiry.expire(t, w, name, old) {
					return
				}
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
	for _, layout := range []historyLayout{sharedHistory, privateSessions, privateHistory} {
		t.Run(string(layout), func(t *testing.T) { runCommonHome(t, bin, layout, nil) })
	}
}

// Keep native conversation files in separate complete homes. Only a
// synthetic login directory is shared. Production rejects linked logins.
func TestNativeLinkedLogin(t *testing.T) {
	planPrerequisites(t)
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native executable")
	}
	t.Run("history", func(t *testing.T) { runCommonHome(t, bin, linkedLogin, nil) })
	for _, simultaneous := range []bool{false, true} {
		t.Run(fmt.Sprintf("simultaneous=%t", simultaneous), func(t *testing.T) {
			e := &pairedExpiry{simultaneous: simultaneous, fresh: rand.Text(), updated: make(chan struct{})}
			runCommonHome(t, bin, linkedLogin, e)
		})
	}
}

type historyLayout string

func (l historyLayout) isolated() bool { return l == privateHistory || l == linkedLogin }

const (
	sharedHistory   historyLayout = "shared"
	privateSessions historyLayout = "sessions-only"
	privateHistory  historyLayout = "private-history"
	linkedLogin     historyLayout = "linked-login"
)

func runCommonHome(t *testing.T, bin string, layout historyLayout, expiry *pairedExpiry) {
	private := layout != sharedHistory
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
		read["new-"+prompt] = make(chan struct{})
	}
	key := rand.Text()
	if expiry != nil && expiry.proactive {
		key = nearExpiryBearer()
	}
	model := commonProvider(t, key, prompts, read, expiry)
	var env []string
	var issuer string
	var routes map[string][]string
	if expiry != nil && expiry.blocked != nil {
		writeSubscription(t, left, key, "fixture", false)
		routes = expiry.denialRoutes(t, model)
	} else {
		env = subscriptionEnv(t, left, key, "fixture", model, nil)
		if expiry != nil {
			issuer = expiry.issuer(t)
		}
	}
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
		trust := fmt.Sprintf("[projects.%q]\ntrust_level=\"trusted\"\n", p.Workdir)
		if layout != linkedLogin {
			cfg += trust
		}
		calls[p.Name] = new(atomic.Int32)
		roots[p.Name] = home
		if private {
			roots[p.Name] = t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(roots[p.Name], "sessions"), 0700))
		}
		if layout == linkedLogin {
			require.NoError(t, os.WriteFile(filepath.Join(roots[p.Name], "config.toml"), []byte(cfg+trust), 0600))
			require.NoError(t, os.Symlink("/opt/login/auth.json", filepath.Join(roots[p.Name], "auth.json")))
		}
		paneEnv := env[:len(env):len(env)]
		if routes != nil {
			paneEnv = routes[p.Name]
		} else if expiry != nil {
			paneEnv = append(paneEnv, issuer+"?pane="+p.Name)
		}
		commands[p.Name] = commonCommand(t, p, bin, home, project, roots[p.Name], paneEnv, calls[p.Name], layout, expiry.reader(p.Name))
	}
	config := filepath.Join(home, "config.toml")
	if layout == linkedLogin {
		before, err := os.Lstat(filepath.Join(home, "auth.json"))
		require.NoError(t, err)
		defer func() {
			after, err := os.Lstat(filepath.Join(home, "auth.json"))
			require.NoError(t, err)
			require.Equal(t, expiry == nil, os.SameFile(before, after), "only native renewal should replace the synthetic login")
			files, err := os.ReadDir(home)
			require.NoError(t, err)
			expected := []string{"auth.json"}
			if expiry != nil {
				expected = append(expected, "auth.json.lock")
			}
			var names []string
			for _, f := range files {
				require.True(t, f.Type().IsRegular())
				names = append(names, f.Name())
			}
			require.Equal(t, expected, names, "only native login state belongs in the shared directory")
			for _, root := range roots {
				target, err := os.Readlink(filepath.Join(root, "auth.json"))
				require.NoError(t, err)
				require.Equal(t, "/opt/login/auth.json", target)
			}
		}()
	} else {
		require.NoError(t, os.WriteFile(config, []byte(cfg), 0600))
	}
	socket := "pao-common-" + rand.Text()[:10]
	driver := tmux.New(tmux.WithSocket(socket))
	defer func() { _ = exec.Command("tmux", "-L", socket, "kill-server").Run() }()
	plane := control.New(driver, control.WithCommand(func(p core.Profile) (string, []string, error) { return commands[p.Name], nil, nil }))
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	// Keep the isolated tmux server up between the last kill and relaunch.
	require.NoError(t, driver.NewSession(ctx, "keeper", base, "exec sleep 65", nil))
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
		}
		if expiry != nil && expiry.proactive && prefix == "" {
			expiry.launchPair(t, ctx, plane, profiles, home)
		} else {
			for _, p := range profiles {
				require.NoError(t, plane.Launch(ctx, p))
			}
		}
		for _, p := range profiles {
			require.NoError(t, plane.Deliver(ctx, p, core.Message{Text: prefix + prompts[p.Name]}))
		}
		failed := ""
		if expiry != nil && !expiry.proactive && prefix == "" && expiry.simultaneous {
			failed = expiry.failedPane(t, ctx, driver, profiles)
		}
		for _, p := range profiles {
			prompt := prefix + prompts[p.Name]
			if p.Name == failed {
				require.NoFileExists(t, filepath.Join(p.Workdir, "gated"))
				// Wait until the other pane has used the replacement. Deliver a
				// different task in the same pane, never replay the interrupted one.
				select {
				case <-expiry.updated:
				case <-time.After(8 * time.Second):
					t.Fatal("missing replacement")
				}
				prompt = "new-" + prompt
				require.NoError(t, plane.Deliver(ctx, p, core.Message{Text: prompt}))
			}
			id := checkCommonStream(t, ctx, roots[p.Name], p, prompt, read[prompt])
			require.FileExists(t, filepath.Join(project, p.Name))
			gate, err := os.ReadFile(filepath.Join(p.Workdir, "gated"))
			require.NoError(t, err)
			var pre struct {
				ID string `json:"session_id"`
			}
			require.NoError(t, json.Unmarshal(gate, &pre))
			require.Equal(t, id, pre.ID)
			if expiry.reader(p.Name) {
				require.FileExists(t, filepath.Join(p.Workdir, "readonly"))
				attempts, err := os.ReadFile(filepath.Join(p.Workdir, "attempts"))
				require.NoError(t, err)
				want := "called\n"
				if prefix != "" {
					want += want
				}
				require.Equal(t, want, string(attempts))
			}
			require.False(t, ids[id])
			ids[id] = true
			require.Positive(t, calls[p.Name].Load())
			require.Eventually(t, func() bool { pane, _ := driver.Capture(ctx, p.Name); return strings.Contains(pane, "denied-"+p.Name) }, 5*time.Second, 100*time.Millisecond)
			if prefix != "" && expiry == nil {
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
	if expiry != nil {
		expected := int32(1)
		if expiry.simultaneous {
			expected = 2
		}
		require.Equal(t, expected, expiry.attempts.Load())
		return
	}
	// Inspect the native picker without its normal working-directory filter.
	// A filtered picker alone cannot establish file isolation.
	for _, p := range profiles {
		require.NoError(t, driver.NewSession(ctx, p.Name, p.Workdir, commands[p.Name]+" resume --all", nil))
		require.Eventually(t, func() bool {
			pane, _ := driver.Capture(ctx, p.Name)
			if !strings.Contains(pane, "Resume a previous session") || strings.Count(pane, prompts[p.Name]) != 2 {
				return false
			}
			for name, query := range prompts {
				if name == p.Name {
					continue
				}
				if layout == sharedHistory && strings.Count(pane, query) != 2 {
					return false
				}
				if layout.isolated() && strings.Contains(pane, query) {
					return false
				}
			}
			return true
		}, 5*time.Second, 100*time.Millisecond)
		require.NoError(t, driver.KillSession(ctx, p.Name))
	}
	checkHistoryFiles(t, home, prompts, layout, "")
	if private {
		for name, dir := range roots {
			checkHistoryFiles(t, dir, prompts, layout, name)
		}
	}
	if layout == linkedLogin {
		for _, p := range profiles {
			b, err := os.ReadFile(filepath.Join(roots[p.Name], "config.toml"))
			require.NoError(t, err)
			require.Contains(t, string(b), p.Workdir)
			require.NotContains(t, string(b), "mcp_servers")
			for _, peer := range profiles {
				if peer.Name != p.Name {
					require.NotContains(t, string(b), peer.Workdir)
				}
			}
		}
		return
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
	want := []string{prompt, "answer-" + prompt}
	if prior, ok := strings.CutPrefix(prompt, "new-"); ok {
		want = append([]string{prior}, want...)
	}
	var messages []string
	require.NoError(t, m.Follow(follow, home, mirror.FromStart, func(e core.Entry) {
		if e.Kind == core.KindMessage {
			messages = append(messages, e.Text)
			if len(messages) == len(want)-1 && e.Text == prompt {
				close(read)
			}
			if len(messages) >= len(want) {
				stop()
			}
		}
	}))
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

func commonCommand(t *testing.T, p core.Profile, bin, home, project, root string, env []string, calls *atomic.Int32, layout historyLayout, reader bool) string {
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
	if layout == privateHistory {
		local = `sqlite_home="/opt/private/db"
log_dir="/opt/private/log"
` + local
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte(local), 0600))
	policy := filepath.Join(t.TempDir(), "requirements.toml")
	probe := ""
	if reader {
		probe = "echo called >> attempts; test -r /opt/login/auth.json && test ! -w /opt/login/auth.json && touch readonly; "
	}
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
command="cat > gated; %sgrep -rho 'answer-[A-Z2-7]*' /home/test/.codex/sessions > visible; echo denied-%s >&2; exit 2"
`, p.Name, probe, p.Name)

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
	if layout == linkedLogin {
		bind := "--bind"
		if reader {
			bind = "--ro-bind"
		}
		args = append(args, bind, home, "/opt/login")
		home = root
	}
	args = append(args, "--unsetenv", "CODEX_HOME", "--setenv", "PAO_AGENT_TOKEN", p.Name,
		"--ro-bind", policy, "/etc/codex/requirements.toml", "--bind", home, "/home/test/.codex",
		"--bind", p.Workdir, p.Workdir, "--bind", project, filepath.Join(p.Workdir, "project"))
	if root != home {
		args = append(args, "--bind", filepath.Join(root, "sessions"), "/home/test/.codex/sessions")
	}
	if layout == privateHistory {
		args = append(args, "--bind", root, "/opt/private")
		for _, file := range []string{"history.jsonl", "session_index.jsonl", "session_index.jsonl.lock"} {
			path := filepath.Join(root, file)
			require.NoError(t, os.WriteFile(path, nil, 0600))
			args = append(args, "--bind", path, "/home/test/.codex/"+file)
		}
	}
	args = append(args, "--chdir", p.Workdir, "--", "/opt/codex", "--model", "gpt-6.1-sol", "--no-daemon", "--no-alt-screen")
	for i, v := range args {
		args[i] = backend.ShellQuote(v)
	}
	return "exec bwrap " + strings.Join(args, " ")
}

// Only scan synthetic data. Positive controls ensure the test sees each
// submitted prompt in its intended history, index and database.
func checkHistoryFiles(t *testing.T, dir string, prompts map[string]string, layout historyLayout, owner string) {
	t.Helper()
	hits := map[string]map[string]bool{}
	for name := range prompts {
		hits[name] = map[string]bool{}
	}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() || d.Name() == "auth.json" {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for name, query := range prompts {
			if !bytes.Contains(b, []byte(query)) {
				continue
			}
			if (owner != "" && name != owner) || (owner == "" && layout.isolated()) {
				t.Errorf("%s marker outside its private history in %s", name, path)
			}
			file := d.Name()
			if strings.Contains(file, ".sqlite") {
				file = "database"
			}
			hits[name][file] = true
		}
		return nil
	})
	require.NoError(t, err)
	for name := range prompts {
		if (layout.isolated() && name == owner) || (!layout.isolated() && owner == "") {
			for _, file := range []string{"history.jsonl", "session_index.jsonl", "database"} {
				require.True(t, hits[name][file], "missing %s prompt in %s", name, file)
			}
		}
	}
}
