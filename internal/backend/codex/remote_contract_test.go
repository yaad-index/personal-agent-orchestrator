//go:build contract && spike

package codex

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

type remoteFixture struct {
	origin   sync.Once
	pao      string
	nodeEnv  []string
	agents   []string
	direct   bool
	sessions map[string]*remoteSession
}

type remoteSession struct {
	server *exec.Cmd
	tui    string
	env    []string
	resume string
	socket string
}

func (s *remoteSession) stop() {
	if s.server.Process != nil && s.server.ProcessState == nil {
		_ = s.server.Process.Kill()
		_ = s.server.Wait()
	}
}

func (s *remoteSession) restart(t *testing.T, raw []byte, replacement string) {
	var meta struct {
		Type    string
		Payload struct{ ID string }
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	require.NoError(t, json.Unmarshal([]byte(line), &meta))
	require.Equal(t, "session_meta", meta.Type)
	require.NotEmpty(t, meta.Payload.ID)
	s.resume = meta.Payload.ID
	s.stop()
	if err := os.Remove(s.socket); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	prev := s.server
	s.server = exec.Command(prev.Path, prev.Args[1:]...)
	s.server.Env = append([]string(nil), prev.Env...)
	if replacement != "" {
		for i, v := range s.server.Env {
			if strings.HasPrefix(v, "ACCESS_TOKEN=") {
				s.server.Env[i] = "ACCESS_TOKEN=" + replacement
			}
		}
	}
	s.server.Dir = prev.Dir
	require.NoError(t, s.server.Start())
	s.wait(t)
}

func (s *remoteSession) wait(t *testing.T) {
	require.Eventually(t, func() bool { fi, e := os.Lstat(s.socket); return e == nil && fi.Mode()&os.ModeSymlink != 0 }, 6*time.Second, 50*time.Millisecond)
}

// TestRemoteTmux uses synthetic grants and the stock Codex UI on both sides
// of a server restart. No live subscription or node configuration is needed.
func TestRemoteTmux(t *testing.T) {
	planPrerequisites(t)
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("requires script for a pseudo-terminal")
	}
	pao := filepath.Join(t.TempDir(), "pao")
	build := exec.Command("go", "build", "-o", pao, "../../../cmd/pao")
	b, err := build.CombinedOutput()
	require.NoError(t, err, string(b))
	for _, mode := range []string{"direct", "proxy"} {
		t.Run(mode, func(t *testing.T) {
			r := &remoteFixture{pao: pao, sessions: map[string]*remoteSession{}, direct: mode == "direct"}
			runPlanPair(t, rand.Text(), rand.Text(), r)
		})
	}
}

func (r *remoteFixture) launch(t *testing.T, p core.Profile, cmd string, env []string) (string, []string, error) {
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0700))
	socket := filepath.Join(dir, "rpc.sock")
	q := backend.ShellQuote(dir)
	// Codex creates the advertised socket as a symlink into this reserved
	// directory. Give each client/server pair a separate backing directory.
	shared := fmt.Sprintf("/tmp/codex-daemon-%d", os.Getuid())
	// Both namespaces need a mount point before bwrap makes / read-only.
	require.NoError(t, os.MkdirAll(shared, 0700))
	sockets := t.TempDir()
	require.NoError(t, os.Chmod(sockets, 0700))
	mount := " --bind " + backend.ShellQuote(sockets) + " " + shared + " "

	serverMounts := " --ro-bind / / --unshare-pid " + mount + " --bind " + q + " " + q + " "
	cmd = strings.Replace(cmd, " --ro-bind / / ", serverMounts, 1)
	require.Contains(t, cmd, serverMounts)
	cmd = strings.Replace(cmd, "-- codex --model gpt-6.1-sol --strict-config --no-alt-screen", "-- codex app-server --listen "+backend.ShellQuote("unix://"+socket)+" -c 'model=\"gpt-6.1-sol\"'", 1)
	require.Contains(t, cmd, "app-server --listen")
	server := exec.Command("sh", "-c", cmd)
	server.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + dir, "NO_PROXY=127.0.0.1,localhost", "no_proxy=127.0.0.1,localhost"}, env...)
	server.Dir = p.Workdir

	require.NoError(t, server.Start())
	session := &remoteSession{socket: socket, server: server}
	r.sessions[p.Name] = session
	t.Cleanup(session.stop)
	session.wait(t)
	client := t.TempDir()
	// The remote TUI has its own home. Match the adapter's update policy
	// so a resumed terminal cannot block on an installer prompt.
	require.NoError(t, os.WriteFile(filepath.Join(client, "config.toml"), []byte("check_for_update_on_startup = false\n"), 0600))
	clientPath := backend.ShellQuote(client)
	tui := "exec bwrap --die-with-parent --unshare-user --unshare-pid --ro-bind / / --dev-bind /dev /dev " + mount + " --bind " + clientPath + " " + clientPath + " -- codex --no-alt-screen --remote " + backend.ShellQuote("unix://"+socket)
	session.tui = tui
	session.env = []string{"CODEX_HOME=" + client, "HOME=" + client, "TMPDIR=" + client}
	return tui, session.env, nil
}

// The fixture starts the remote servers and panes. The real daemon
// resolves their session names and applies operator lifecycle grants.
func (r *remoteFixture) startNode(t *testing.T, socket string, profiles ...core.Profile) {
	t.Helper()
	home := t.TempDir()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())
	r.nodeEnv = []string{"TERM=xterm-256color", "PATH=" + os.Getenv("PATH"), "HOME=" + home, "PAO_URL=http://" + addr, "PAO_TOKEN=" + rand.Text()}
	write := func(name, body string) {
		path := filepath.Join(home, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
		require.NoError(t, os.WriteFile(path, []byte(body), 0600))
	}
	write("pao.yaml", fmt.Sprintf(`node: fixture
owner: alice
tmux_socket: %s
listen: %s
token_env: PAO_TOKEN
state_dir: state
profiles_dir: profiles
`, socket, addr))
	write("profiles/remote.yaml", `backend: codex
tools:
  disable: []
inherit: [instructions, mcp, skills, settings]
instructions: AGENTS.md
startup:
  command: codex -c forced_login_method=chatgpt
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
transcript:
  format: codex
`)
	for _, p := range profiles {
		r.agents = append(r.agents, p.Name)
		write("agents/"+p.Name+".yaml", fmt.Sprintf(`name: %s
profile: remote
user: alice
tags: [alice]
workdir: %q
transcript:
  path: %q
`, p.Name, p.Workdir, Adapter{}.TranscriptDir(home, p.Workdir)))
	}
	node := exec.CommandContext(t.Context(), r.pao, "run", "pao.yaml")
	node.Dir, node.Env = home, r.nodeEnv
	node.Stderr = os.Stderr
	require.NoError(t, node.Start())
	t.Cleanup(func() { _ = node.Process.Kill(); _ = node.Wait() })
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	require.Eventually(t, func() bool {
		cmd := exec.CommandContext(ctx, r.pao, "access", "grants")
		cmd.Env = r.nodeEnv
		return cmd.Run() == nil
	}, 6*time.Second, 100*time.Millisecond)
}

func (r *remoteFixture) attach(t *testing.T, socket, name, input, expected string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, r.pao, args...)
		cmd.Env = r.nodeEnv
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	pane := func() string {
		out, err := exec.CommandContext(ctx, "tmux", "-L", socket, "list-panes", "-t", "="+tmux.SessionName(name), "-F", "#{pane_id} #{pane_pid}").Output()
		require.NoError(t, err)
		require.NotEmpty(t, out)
		return string(out)
	}
	before := pane()
	// The PAO launcher records the initial pane. Leave a different window
	// selected to catch an attach that targets only the session. The
	// standalone isolation trial creates an older, single-pane session.
	if r.sessions[name] != nil {
		target := "=" + tmux.SessionName(name) + ":"
		other, err := exec.CommandContext(ctx, "tmux", "-L", socket, "new-window", "-t", target, "-P", "-F", "#{window_id}", "cat").Output()
		require.NoError(t, err)
		defer func() {
			_ = exec.Command("tmux", "-L", socket, "kill-window", "-t", target+strings.TrimSpace(string(other))).Run()
		}()
		require.NotEqual(t, before, pane())
	}
	denied := func(agent string) {
		out, err := run("attach", agent)
		require.Error(t, err)
		require.Contains(t, out, "404")
	}
	denied(name)
	out, err := run("access", "grant", "operator", "--agent", name)
	require.NoError(t, err, out)
	for _, peer := range r.agents {
		if peer != name {
			denied(peer)
		}
	}
	attach := " attach " + name
	readonly := "0"
	if input == "" {
		attach += " --read-only"
		readonly = "1"
	}
	cmd := exec.CommandContext(ctx, "script", "-qec", "stty rows 36 cols 120 && exec "+backend.ShellQuote(r.pao)+attach, "/dev/null")
	cmd.Env = r.nodeEnv
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	defer func() { _ = stdin.Close() }()
	output, err := os.CreateTemp(t.TempDir(), "terminal")
	require.NoError(t, err)
	defer func() { _ = output.Close() }()
	cmd.Stdout, cmd.Stderr = output, output
	require.NoError(t, cmd.Start())
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	// tmux registers a client before its first draw. Wait for the
	// attached terminal to render before sending keys, including detach.
	require.Eventually(t, func() bool {
		b, _ := exec.CommandContext(ctx, "tmux", "-L", socket, "list-clients", "-F", "#{session_name} #{client_readonly}").Output()
		screen, err := os.ReadFile(output.Name())
		return err == nil && strings.Contains(string(screen), "Codex") && strings.TrimSpace(string(b)) == tmux.SessionName(name)+" "+readonly
	}, 4*time.Second, 50*time.Millisecond)
	if input != "" {
		driver := tmux.New(tmux.WithSocket(socket))
		require.Eventually(t, func() bool {
			b, _ := driver.Capture(ctx, name)
			return strings.Contains(b, "for shortcuts")
		}, 3*time.Second, 50*time.Millisecond)
		_, err = stdin.Write([]byte(input))
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			b, _ := driver.Capture(ctx, name)
			return strings.Contains(b, input)
		}, 3*time.Second, 50*time.Millisecond)
		// Let the TUI finish grouping the pasted bytes before Enter.
		time.Sleep(300 * time.Millisecond)
		_, err = stdin.Write([]byte{13})
		require.NoError(t, err)
		// Verify terminal rendering here. The caller verifies the rollout independently.
		require.Eventually(t, func() bool {
			pane, _ := driver.Capture(ctx, name)
			return strings.Contains(pane, expected)
		}, 4*time.Second, 100*time.Millisecond)
	}
	_, err = stdin.Write([]byte{2, 'd'})
	require.NoError(t, err)
	require.NoError(t, cmd.Wait())
	require.NoError(t, ctx.Err())
	out, err = run("access", "revoke", "operator", "--agent", name)
	require.NoError(t, err, out)
	denied(name)
	require.Equal(t, before, pane())
	t.Log("pao attach reached the native TUI, detached and refused reattachment after revocation")
}
