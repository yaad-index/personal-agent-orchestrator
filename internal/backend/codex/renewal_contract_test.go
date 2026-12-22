//go:build linux && contract && spike

package codex

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
)

// The two native servers use ordinary provider URLs. Only the test driver's
// dialer can reach the synthetic upstreams. Neither role uses injection.
func TestNativeRenewal(t *testing.T) {
	runRenewal(t, false)
}

// TestNativeSerialized runs two successive writers with a single native login.
func TestNativeSerialized(t *testing.T) {
	runRenewal(t, true)
}

func runRenewal(t *testing.T, serial bool) {
	t.Helper()
	planPrerequisites(t)
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native Codex executable")
	}
	require.True(t, filepath.IsAbs(bin))
	pao := filepath.Join(t.TempDir(), "pao")
	out, err := exec.Command("go", "build", "-o", pao, "../../../cmd/pao").CombinedOutput()
	require.NoError(t, err, string(out))
	owner, reader := filepath.Join(t.TempDir(), "live"), filepath.Join(t.TempDir(), "live")
	for _, home := range []string{owner, reader} {
		require.NoError(t, os.Chmod(filepath.Dir(home), 0700))
		require.NoError(t, os.Mkdir(home, 0700))
	}
	old, fresh, grant := rand.Text(), rand.Text(), rand.Text()
	nativeFixtureLogin(t, owner, old, grant)
	login := filepath.Join(owner, "auth.json")
	before, err := os.Stat(login)
	require.NoError(t, err)
	participants := int32(2)
	if serial {
		participants = 1
	}
	var expired atomic.Bool
	var exchanges, denials, stale atomic.Int32
	both := make(chan struct{})
	inference := func(role string) (string, string) {
		var rejected atomic.Bool
		return egresstest.TunnelTLS(t, "chatgpt.com", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/backend-api/wham/accounts/check" {
				_, _ = fmt.Fprint(w, `{"accounts":[{"id":"fixture","workspace_backend_origin":"https://chatgpt.com","account_routing_override":"NO_CONSTRAINT"}]}`)
				return
			}
			if r.Method == "GET" {
				w.WriteHeader(http.StatusUpgradeRequired)
				return
			}
			if r.URL.Path != "/backend-api/codex/responses" {
				w.WriteHeader(403)
				return
			}
			auth := r.Header.Get("Authorization")
			if auth == "Bearer "+old {
				if !expired.Load() {
					writeFixtureReply(w, role+"-initial-answer")
					return
				}
				// Wait until all participants have used the old generation.
				if rejected.CompareAndSwap(false, true) && stale.Add(1) == participants {
					close(both)
				}
				select {
				case <-both:
				case <-time.After(10 * time.Second):
					t.Error("expiry barrier timed out")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = fmt.Fprint(w, `{"error":{"code":"token_expired","message":"fixture expired"}}`)
				return
			}
			if auth == "Bearer "+fresh && expired.Load() {
				writeFixtureReply(w, role+"-renewed-answer")
				return
			}
			w.WriteHeader(403)
		}))
	}
	writerChat, ca := inference("writer")
	readerChat, readerCA := inference("reader")
	issuer, authCA := egresstest.TunnelTLS(t, "auth.openai.com", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Token string `json:"refresh_token"`
		}
		if exchanges.Add(1) != 1 || r.URL.Path != "/oauth/token" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Token != grant {
			t.Error("unexpected exchange")
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"replacement"}`, fresh)
	}))
	roots := filepath.Join(t.TempDir(), "roots")
	var pem []byte
	for _, path := range []string{ca, readerCA, authCA} {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		pem = append(pem, data...)
	}
	require.NoError(t, os.WriteFile(roots, pem, 0600))
	open := func(role, chat string, hosts ...string) core.Egress {
		d := &egress.Driver{Dir: t.TempDir(), Log: slog.New(slog.NewJSONHandler(&denialLog{&denials}, nil))}
		d.Dial = func(ctx context.Context, network, host string) (net.Conn, error) {
			addr := map[string]string{"chatgpt.com:443": chat, "auth.openai.com:443": issuer}[host]
			if addr == "" {
				return nil, fmt.Errorf("unexpected destination %q", host)
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}

		eg, err := d.Open(t.Context(), role, core.EgressPolicy{Pass: hosts})
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, d.Close(role)) })
		return eg
	}
	writerPolicy := open("writer", writerChat, "chatgpt.com", "auth.openai.com")
	readerPolicy := open("reader", readerChat, "chatgpt.com")
	empty := open("empty", readerChat)
	requireTunnelDenied(t, empty, "chatgpt.com:443")
	requireTunnelDenied(t, empty, "auth.openai.com:443")
	requireTunnelDenied(t, readerPolicy, "api.openai.com:443")
	// Fail closed if no network policy is supplied. The child must
	// never run even if a caller drops the socket argument.
	marker := filepath.Join(t.TempDir(), "started")
	missing := exec.Command(pao, "egress-exec", "--", "touch", marker)
	require.Error(t, missing.Run())
	require.NoFileExists(t, marker)
	// A stable directory survives replacement of both auth.json and the
	// worker home. Exec in place so the server itself holds the lock.
	lease := t.TempDir()
	locked := func(path string, command ...string) []string {
		return append([]string{"flock", "-n", "-E", "75", "-F", path}, command...)
	}
	requireBusy := func() {
		t.Helper()
		args := locked(lease, "touch", marker)
		cmd := exec.CommandContext(t.Context(), args[0], args[1:]...)
		var exit *exec.ExitError
		require.ErrorAs(t, cmd.Run(), &exit)
		require.Equal(t, 75, exit.ExitCode())
		require.NoFileExists(t, marker)
	}
	start := func(home string, eg core.Egress, resume string) (fixtureTmux, *remoteSession) {
		work := filepath.Join(filepath.Dir(home), "work")
		require.NoError(t, os.MkdirAll(work, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(home, "config.toml"), []byte(`model="gpt-6.1-sol"
check_for_update_on_startup=false
cli_auth_credentials_store="file"
forced_login_method="chatgpt"
approval_policy="never"
[projects."/work"]
trust_level="trusted"
`), 0600))
		shared := fmt.Sprintf("/tmp/codex-daemon-%d", os.Getuid())
		sockets := t.TempDir()
		require.NoError(t, os.Chmod(sockets, 0700))
		addr := "unix://" + shared + "/rpc.sock"
		base := nativeFixtureArgs(bin, sockets, shared)
		args := append([]string{"egress-exec", "--socket", eg.Socket, "--", "bwrap"}, base...)
		for _, v := range eg.Env {
			k, val, _ := strings.Cut(v, "=")
			args = append(args, "--setenv", k, val)
		}
		args = append(args, "--ro-bind", roots, "/opt/roots", "--setenv", "SSL_CERT_FILE", "/opt/roots", "--bind", home, "/home/test/.codex", "--bind", work, "/work", "--chdir", "/work")
		if !serial && home != owner {
			args = append(args, "--ro-bind", filepath.Join(owner, "auth.json"), "/home/test/.codex/auth.json")
		}
		server := []string{"/opt/codex", "app-server", "--listen", addr}
		if serial {
			args = append(args, "--ro-bind", lease, "/lease")
			server = locked("/lease", server...)
		}
		cmd := exec.Command(pao, append(append(args, "--"), server...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + work}

		require.NoError(t, cmd.Start())
		s := &remoteSession{server: cmd, socket: filepath.Join(sockets, "rpc.sock")}
		t.Cleanup(s.stop)
		s.wait(t)
		return startFixtureTUI(t, base, t.TempDir(), addr, resume), s
	}
	w, first := start(owner, writerPolicy, "")
	if serial {
		requireBusy()
		w.send(t, "writer-first")
		id := renewalRollout(t, owner, "writer-first", "writer-initial-answer")
		expired.Store(true)
		w.send(t, "writer-expired")
		require.Equal(t, id, renewalRollout(t, owner, "writer-expired", "writer-renewed-answer"))
		after, err := os.Stat(login)
		require.NoError(t, err)
		require.False(t, os.SameFile(before, after))
		requireBusy()
		require.NoError(t, w("kill-server").Run())
		requireBusy()
		first.stop()

		// The namespace may outlive the launcher briefly. Move only the
		// fixture login after obtaining the same exclusive lock.
		next := filepath.Join(reader, "auth.json")
		dir, err := os.Open(lease)
		require.NoError(t, err)
		t.Cleanup(func() { _ = dir.Close() })
		require.Eventually(t, func() bool {
			return unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil
		}, 5*time.Second, 50*time.Millisecond)
		require.NoError(t, os.Rename(login, next))
		require.NoError(t, dir.Close())
		info, err := os.Stat(next)
		require.NoError(t, err)
		require.True(t, os.SameFile(after, info))
		second, _ := start(reader, writerPolicy, "")
		requireBusy()
		second.send(t, "successor-first")
		require.NotEqual(t, id, renewalRollout(t, reader, "successor-first", "writer-renewed-answer"))
		require.Equal(t, int32(1), exchanges.Load())
		require.Equal(t, int32(1), stale.Load())
	} else {
		r, server := start(reader, readerPolicy, "")
		w.send(t, "writer-first")
		r.send(t, "reader-first")
		writerID := renewalRollout(t, owner, "writer-first", "writer-initial-answer")
		id := renewalRollout(t, reader, "reader-first", "reader-initial-answer")
		require.NotEqual(t, writerID, id)
		expired.Store(true)
		w.send(t, "writer-expired")
		r.send(t, "reader-expired")
		require.Equal(t, writerID, renewalRollout(t, owner, "writer-expired", "writer-renewed-answer"))
		require.Eventually(t, func() bool { return denials.Load() > 0 }, 12*time.Second, 100*time.Millisecond)
		// Retry against the native endpoint while the reader still sees
		// the old inode. A policy check must reject each tunnel independently.
		for range 2 {
			requireTunnelDenied(t, readerPolicy, "auth.openai.com:443")
		}
		after, err := os.Stat(login)
		require.NoError(t, err)
		require.False(t, os.SameFile(before, after))
		require.NoError(t, r("kill-server").Run())
		server.stop()
		r, _ = start(reader, readerPolicy, id)
		r.send(t, "reader-resumed")
		require.Equal(t, id, renewalRollout(t, reader, "reader-resumed", "reader-renewed-answer"))
		require.Equal(t, int32(1), exchanges.Load())
		require.Equal(t, int32(2), stale.Load())
	}
	for _, home := range []string{owner, reader} {
		path, err := (Reader{}).LocateTranscript(filepath.Dir(home))
		require.NoError(t, err)
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		requireNoFixtureToken(t, string(raw), old, fresh, grant)
	}
	t.Logf("roles seeing expiry=%d renewal denials (including probes)=%d exchanges=%d", stale.Load(), denials.Load(), exchanges.Load())
}

type denialLog struct{ count *atomic.Int32 }

func (l *denialLog) Write(b []byte) (int, error) {
	var event struct{ Msg, Agent, Host string }
	if json.Unmarshal(b, &event) == nil && event.Msg == "egress: refused a host" && event.Agent == "reader" && event.Host == "auth.openai.com" {
		l.count.Add(1)
	}
	return len(b), nil
}

func renewalRollout(t *testing.T, home, prompt, answer string) string {
	t.Helper()
	var id string
	require.Eventually(t, func() bool {
		dir := filepath.Dir(home)
		path, err := (Reader{}).LocateTranscript(dir)
		if err != nil {
			return false
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		first, _, _ := strings.Cut(string(b), "\n")
		var meta struct{ Payload struct{ ID string } }
		if json.Unmarshal([]byte(first), &meta) != nil {
			return false
		}
		id = meta.Payload.ID
		entries, err := mirror.Replay(dir, Reader{})
		n := len(entries)
		return err == nil && id != "" && n >= 2 && entries[n-2].Text == prompt && entries[n-1].Text == answer &&
			((strings.HasSuffix(prompt, "-first") && n == 2) ||
				(n > 2 && entries[1].Text == strings.Split(prompt, "-")[0]+"-initial-answer"))
	}, 18*time.Second, 150*time.Millisecond)
	return id
}

func requireTunnelDenied(t *testing.T, policy core.Egress, target string) {
	t.Helper()
	c, err := net.DialTimeout("unix", policy.Socket, time.Second)
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	require.NoError(t, c.SetDeadline(time.Now().Add(2*time.Second)))
	req := &http.Request{Method: http.MethodConnect, Host: target}
	_, err = fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	require.NoError(t, err)
	resp, err := http.ReadResponse(bufio.NewReader(c), req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
}
