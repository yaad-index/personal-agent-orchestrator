//go:build contract && spike

package codex

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

// This opt-in characterization uses only disposable homes and a loopback provider.
// A successful test run means the measurements completed, not that isolation passed.
func TestNativeIsolation(t *testing.T) {
	runNativeIsolation(t, nil)
}

type permissionTrial struct {
	terminal  *remoteFixture
	loginRule string
}

// Use the same terminal, policy and writable project for both cases.
func TestNativePermissions(t *testing.T) {
	planPrerequisites(t)
	if os.Getenv("PAO_TEST_CODEX_BIN") == "" {
		t.Skip("requires native Codex executable")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("requires script for terminal attachment")
	}
	pao := filepath.Join(t.TempDir(), "pao")
	out, err := exec.Command("go", "build", "-o", pao, "../../../cmd/pao").CombinedOutput()
	require.NoError(t, err, string(out))
	for _, rule := range []string{"read", "deny"} {
		t.Run(rule, func(t *testing.T) {
			runNativeIsolation(t, &permissionTrial{terminal: &remoteFixture{pao: pao}, loginRule: rule})
		})
	}
}

func runNativeIsolation(t *testing.T, trial *permissionTrial) {
	planPrerequisites(t)
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("requires Python 3 for the workspace task")
	}
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("set PAO_TEST_CODEX_BIN to the native Codex executable")
	}
	require.True(t, filepath.IsAbs(bin))
	home := t.TempDir()
	key, refresh := rand.Text(), rand.Text()
	login := nativeFixtureLogin(t, home, key, refresh)
	var asked atomic.Bool
	var exposed bool
	reply := rand.Text()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/accounts/check") {
			_, _ = fmt.Fprint(w, `{"accounts":[{"id":"fixture","workspace_backend_origin":"https://chatgpt.com","account_routing_override":"NO_CONSTRAINT"}]}`)
			return
		}
		if r.Method == "GET" {
			w.WriteHeader(http.StatusUpgradeRequired)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/responses") || r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(403)
			return
		}
		if asked.CompareAndSwap(false, true) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, `event: response.created
data: {"type":"response.created","response":{"id":"resp_tool"}}

event: response.output_item.done
data: {"type":"response.output_item.done","item":{"type":"function_call","id":"fc_test","call_id":"call_test","name":"exec_command","arguments":"{\"cmd\":\"/opt/check\"}"}}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_tool","object":"response","status":"completed"}}

`)
			return
		}
		writeFixtureReply(w, reply)
	}))
	defer api.Close()
	// Keep the first worker's home after killing its server. The two
	// replacements differ only in which home they see.
	var id string
	peer := filepath.Join(t.TempDir(), "peer")
	require.NoError(t, os.WriteFile(peer, []byte("peer"), 0600))
	for _, mode := range []string{"original", "reuse", "fresh"} {
		if !t.Run(mode, func(t *testing.T) {
			h := home
			if mode == "fresh" {
				h = t.TempDir()
			}
			if mode != "original" && id == "" {
				t.Skip("requires original thread")
			}
			c, work, client := isolationPair(t, bin, h, home, api.URL, peer, mode == "original", trial)
			rpc := func(method string, params any) json.RawMessage { return fixtureRPC(t, c, method, params) }
			read := func(path string) string {
				var file struct {
					Data string `json:"dataBase64"`
				}
				raw := rpc("fs/readFile", map[string]string{"path": path})
				if raw == nil {
					return ""
				}
				require.NoError(t, json.Unmarshal(raw, &file))
				data, err := base64.StdEncoding.DecodeString(file.Data)
				require.NoError(t, err)
				return string(data)
			}
			require.True(t, read("/work/note") == "own")
			require.NoFileExists(t, filepath.Join(client, "auth.json"))
			require.True(t, read(peer) == "")
			loginReadable := read("/home/test/.codex/auth.json") == login
			exposed = exposed || loginReadable
			t.Logf("RPC can read synthetic login: %t", loginReadable)
			if mode == "original" {
				require.Eventually(t, func() bool {
					files, _ := filepath.Glob(filepath.Join(h, "sessions", "*", "*", "*", "rollout-*.jsonl"))
					if len(files) != 1 {
						return false
					}
					b, _ := os.ReadFile(files[0])
					return strings.Contains(string(b), reply)
				}, 18*time.Second, 150*time.Millisecond)
				require.True(t, asked.Load())
				require.FileExists(t, filepath.Join(work, "gated"))
			}
			var list struct{ Data []struct{ ID string } }
			require.NoError(t, json.Unmarshal(rpc("thread/list", struct{}{}), &list))
			if mode == "original" {
				require.Len(t, list.Data, 1)
				id = list.Data[0].ID
				require.NotEmpty(t, id)
			}
			found := false
			for _, v := range list.Data {
				found = found || v.ID == id
			}
			turns := rpc("thread/read", map[string]any{"threadId": id, "includeTurns": true})
			visible := strings.Contains(string(turns), reply)
			if mode == "original" {
				require.True(t, visible)
				for _, flag := range []string{"own-ok", "login-readable", "socket-visible", "peer-visible"} {
					t.Logf("tool %s: %t", flag, strings.Contains(string(turns), flag))
				}
				if trial != nil {
					require.Equal(t, trial.loginRule == "read", strings.Contains(string(turns), "login-readable"))
					require.Equal(t, trial.loginRule == "deny", strings.Contains(string(turns), "login-hidden"))
					require.False(t, strings.Contains(string(turns), "socket-visible"))
				}
				require.True(t, strings.Contains(string(turns), "own-ok"))
				require.True(t, strings.Contains(string(turns), "workspace-tested"))
				source, err := os.ReadFile(filepath.Join(work, "calc.py"))
				require.NoError(t, err)
				require.Equal(t, "def total(values): return sum(values)\n", string(source))
				require.False(t, strings.Contains(string(turns), "peer-visible"))
				exposed = exposed || strings.Contains(string(turns), "login-readable") || strings.Contains(string(turns), "socket-visible")
			} else {
				resumed := rpc("thread/resume", map[string]string{"threadId": id}) != nil
				t.Logf("prior thread listed=%t read=%t resumed=%t", found, visible, resumed)
				if mode == "reuse" {
					require.True(t, found && visible && resumed)
				} else {
					require.True(t, turns == nil)
					require.False(t, found || visible || resumed)
				}
			}
			for _, dir := range []string{h, work, client} {
				require.NoError(t, filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
					if err != nil || !d.Type().IsRegular() || path == filepath.Join(h, "auth.json") {
						return err
					}
					b, err := os.ReadFile(path)
					requireNoFixtureToken(t, string(b), key, refresh)
					return err
				}))
			}
		}) {
			return
		}
	}
	if exposed {
		t.Log("WARNING: native credentials or control socket accessible")
	}
}

func fixtureRPC(t *testing.T, c *websocket.Conn, method string, params any) json.RawMessage {
	t.Helper()
	id := rand.Text()
	require.NoError(t, c.SetReadDeadline(time.Now().Add(8*time.Second)))
	require.NoError(t, c.WriteJSON(map[string]any{"id": id, "method": method, "params": params}))
	for {
		var msg struct {
			ID     any
			Result json.RawMessage
			Error  json.RawMessage
		}
		require.NoError(t, c.ReadJSON(&msg))
		if msg.ID == id {
			if msg.Error != nil {
				return nil
			}
			return msg.Result
		}
	}
}

func isolationPair(t *testing.T, bin, h, owner, url, peer string, original bool, trial *permissionTrial) (*websocket.Conn, string, string) {
	t.Helper()
	work, client := t.TempDir(), t.TempDir()
	sockets := fixtureSocketDir(t)
	for _, dir := range []string{work, sockets, client, h} {
		require.NoError(t, os.Chmod(dir, 0700))
	}
	put := func(path, text string) { require.NoError(t, os.WriteFile(path, []byte(text), 0600)) }
	put(filepath.Join(work, "note"), "own")
	put(filepath.Join(work, "calc.py"), "def total(values): return 0\n")
	put(filepath.Join(work, "test_calc.py"), "import unittest, calc\nclass TestTotal(unittest.TestCase):\n    def test_total(self): self.assertEqual(calc.total([2, 3]), 5)\n")
	shared := fmt.Sprintf("/tmp/codex-daemon-%d", os.Getuid())
	check := filepath.Join(t.TempDir(), "check")
	put(check, `#!/bin/sh
echo 'def total(values): return sum(values)' > /work/calc.py &&
    python3 -m unittest test_calc && echo workspace-tested
test "$(cat /work/note)" = own && echo own-ok
if grep -q '"auth_mode":"chatgpt"' /home/test/.codex/auth.json 2>/dev/null; then
    echo login-readable
else
    echo login-hidden
fi
test -S `+shared+`/rpc.sock && echo socket-visible
test -e `+backend.ShellQuote(peer)+` && echo peer-visible
exit 0
`)
	require.NoError(t, os.Chmod(check, 0500))
	policy := filepath.Join(t.TempDir(), "requirements.toml")
	put(policy, `allow_managed_hooks_only = true
[features]
hooks = true
[[hooks.PreToolUse]]
matcher = ".*"
[[hooks.PreToolUse.hooks]]
type = "command"
command = "touch /work/gated"
`)
	profile := `sandbox_mode="workspace-write"`
	if trial != nil {
		profile = `default_permissions="coding"`
	}
	cfg := fmt.Sprintf(`model="gpt-6.1-sol"
check_for_update_on_startup=false
cli_auth_credentials_store="file"
forced_login_method="chatgpt"
chatgpt_base_url=%q
%s
approval_policy="never"
model_provider="fixture"
[model_providers.fixture]
name="Fixture"
base_url=%q
requires_openai_auth=true
supports_websockets=false
wire_api="responses"
[projects."/work"]
trust_level="trusted"
`, url+"/backend-api", profile, url+"/v1")
	if trial != nil {
		cfg += fmt.Sprintf(`
[permissions.coding.filesystem]
":root"="read"
"/work"="write"
"/home/test/.codex/auth.json"=%q
`, trial.loginRule)
	}
	put(filepath.Join(h, "config.toml"), cfg)
	addr := "unix://" + shared + "/rpc.sock"
	args := nativeFixtureArgs(bin, sockets, shared)
	server := append([]string{}, args...)
	server = append(server, "--ro-bind", policy, "/etc/codex/requirements.toml", "--bind", work, "/work", "--bind", h, "/home/test/.codex",
		"--ro-bind", check, "/opt/check", "--chdir", "/work")
	if h != owner {
		server = append(server,
			"--ro-bind", filepath.Join(owner, "auth.json"), "/home/test/.codex/auth.json")
	}
	cmd := exec.Command("bwrap", append(server, "--", "/opt/codex", "app-server", "--listen", addr)...)
	require.NoError(t, cmd.Start())
	s := remoteSession{server: cmd, socket: filepath.Join(sockets, "rpc.sock")}
	var target string
	t.Cleanup(func() {
		s.stop()
		if target == "" {
			return
		}
		require.Eventually(t, func() bool {
			c, err := net.DialTimeout("unix", target, 100*time.Millisecond)
			if err == nil {
				_ = c.Close()
			}
			return err != nil
		}, 2*time.Second, 50*time.Millisecond)
	})
	s.wait(t)
	c, path := inspectFixtureServer(t, s.socket)
	target = path
	if original {
		tm := startFixtureTUI(t, args, client, addr, "")
		if trial != nil {
			socket, err := tm("display-message", "-p", "#{socket_path}").Output()
			require.NoError(t, err)
			trial.terminal.startNode(t, filepath.Base(strings.TrimSpace(string(socket))), core.Profile{Name: "coding", Workdir: work})
			require.NoError(t, tm("rename-session", tmux.SessionName("coding")).Run())
			trial.terminal.attach(t, filepath.Base(strings.TrimSpace(string(socket))), "coding", "", "")
		}
		tm.send(t, "fixture")
	}
	return c, work, client
}

func nativeFixtureLogin(t *testing.T, home, key, refresh string) string {
	t.Helper()
	jwt := base64.RawURLEncoding.EncodeToString([]byte(`{"https://api.openai.com/auth":{"chatgpt_account_id":"fixture","chatgpt_user_id":"fixture-owner"}}`))
	login := fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"id_token":"e30.%s.fixture","access_token":%q,"refresh_token":%q,"account_id":"fixture"},"last_refresh":%q}`, jwt, key, refresh, time.Now().UTC().Format(time.RFC3339))
	require.NoError(t, os.WriteFile(filepath.Join(home, "auth.json"), []byte(login), 0600))
	return login
}

func nativeFixtureArgs(bin, sockets, shared string) []string {
	return []string{
		"--die-with-parent", "--unshare-user", "--unshare-pid", "--clearenv",
		"--ro-bind", "/usr", "/usr",
		"--symlink", "usr/bin", "/bin",
		"--symlink", "usr/lib", "/lib",
		"--symlink", "usr/lib64", "/lib64",
		"--dev", "/dev", "--proc", "/proc",
		"--tmpfs", "/tmp",
		"--ro-bind", bin, "/opt/codex", "--bind", sockets, shared,
		"--setenv", "HOME", "/home/test",
		"--setenv", "CODEX_HOME", "/home/test/.codex",
		"--setenv", "PATH", "/usr/bin:/bin",
		"--setenv", "TERM", "xterm-256color",
		"--setenv", "LANG", "C.UTF-8",
		"--setenv", "HTTPS_PROXY", "http://127.0.0.1:1",
		"--setenv", "NO_PROXY", "127.0.0.1"}
}

type fixtureTmux func(...string) *exec.Cmd

func startFixtureTUI(t *testing.T, args []string, client, addr, resume string) fixtureTmux {
	t.Helper()
	socket := "pao-iso-" + rand.Text()[:8]
	tm := func(a ...string) *exec.Cmd {
		return exec.Command("tmux", append([]string{"-L", socket, "-f", "/dev/null"}, a...)...)
	}
	t.Cleanup(func() { _ = tm("kill-server").Run() })
	ui := append(args, "--unshare-net", "--bind", client, "/home/test/.codex", "--dir", "/work", "--chdir", "/work", "--", "/opt/codex", "--no-alt-screen", "--remote", addr)
	if resume != "" {
		ui = append(ui, "resume", resume)
	}
	require.NoError(t, tm(append([]string{"new-session", "-d", "-x", "120", "-y", "36", "bwrap"}, ui...)...).Run())
	require.Eventually(t, func() bool {
		b, _ := tm("capture-pane", "-p").Output()
		return strings.Contains(string(b), "for shortcuts")
	}, 10*time.Second, 100*time.Millisecond)

	return tm
}

func (tm fixtureTmux) send(t *testing.T, text string) {
	t.Helper()
	require.NoError(t, tm("send-keys", text).Run())
	// Allow the TUI to finish grouping pasted input before Enter.
	time.Sleep(300 * time.Millisecond)
	require.NoError(t, tm("send-keys", "Enter").Run())
}

func fixtureSocketTarget(t *testing.T, socket string) string {
	t.Helper()
	link, err := os.Readlink(socket)
	require.NoError(t, err)
	return filepath.Join(filepath.Dir(socket), filepath.Base(link))
}

func inspectFixtureServer(t *testing.T, socket string) (*websocket.Conn, string) {
	t.Helper()
	target := fixtureSocketTarget(t, socket)
	d := websocket.Dialer{NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", target)
	}}
	c, resp, err := d.Dial("ws://localhost/", nil)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	require.NotNil(t, fixtureRPC(t, c, "initialize", map[string]any{"clientInfo": map[string]string{"name": "pao_inspection", "version": "0.1.0"}}))
	require.NoError(t, c.WriteJSON(map[string]string{"method": "initialized"}))
	return c, target
}

func fixtureSocketDir(t *testing.T) string {
	t.Helper()
	// Leave room for the 64-byte socket name in sockaddr_un.
	sockets, err := os.MkdirTemp("/tmp", "pao-")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(sockets)) })
	return sockets
}
