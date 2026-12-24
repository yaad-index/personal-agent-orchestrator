//go:build linux && contract && spike

package codex

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
	egressproxy "github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
)

// The two native servers use ordinary provider URLs. Only the test driver's
// dialer can reach the synthetic upstreams. Neither role uses injection.
func TestNativeRenewal(t *testing.T) {
	runRenewal(t, concurrentRenewal)
}

func TestNativeConfinedReload(t *testing.T) {
	runRenewal(t, linkedRenewal)
}

// TestNativeSerialized runs two successive writers with a single native login.
func TestNativeSerialized(t *testing.T) {
	runRenewal(t, allowedWrite)
}

func TestNativeInterrupted(t *testing.T) {
	runRenewal(t, interruptedWrite)
}

func TestNativeTaskGate(t *testing.T) {
	t.Run("changed-argument", func(t *testing.T) { runRenewal(t, changedWrite) })
	t.Run("gate-unavailable", func(t *testing.T) { runRenewal(t, offlineWrite) })
}

type renewalTrial int

const (
	concurrentRenewal renewalTrial = iota
	linkedRenewal
	twoReaders
	exitBeforeSave
	exitAfterSave
	allowedWrite
	interruptedWrite
	changedWrite
	offlineWrite
	scheduledWrite
	canceledWrite
	workspaceToken
	nativeMemory
	linkedMemory
	logoutAccepted
	logoutUnavailable
)

func runRenewal(t *testing.T, trial renewalTrial) {
	t.Helper()
	runWorkerTrial(t, trial, nil)
}

func runWorkerTrial(t *testing.T, trial renewalTrial, scheduled *scheduledWorker) {
	t.Helper()
	exit := trial == exitBeforeSave || trial == exitAfterSave
	linked := trial == linkedRenewal || trial == twoReaders || exit
	serial := trial != concurrentRenewal && !linked
	interrupt := trial == interruptedWrite
	planPrerequisites(t)
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native Codex executable")
	}
	require.True(t, filepath.IsAbs(bin))
	pao := filepath.Join(t.TempDir(), "pao")
	out, err := exec.Command("go", "build", "-o", pao, "../../../cmd/pao").CombinedOutput()
	require.NoError(t, err, string(out))
	newHome := func() string {
		home := filepath.Join(Adapter{}.TranscriptDir(t.TempDir(), core.Profile{Workdir: "/work"}), "live")
		require.NoError(t, os.MkdirAll(home, 0700))
		return home
	}
	owner, reader := newHome(), newHome()
	old, fresh, grant, replacement := rand.Text(), rand.Text(), rand.Text(), rand.Text()
	loginDir := owner
	if linked {
		loginDir = t.TempDir()
	}
	login := filepath.Join(loginDir, "auth.json")
	var before os.FileInfo
	var scoped *workspaceCredential
	var memory *memoryTrial
	if trial == nativeMemory || trial == linkedMemory {
		memory = newMemoryTrial(t)
	}
	if trial == workspaceToken || memory != nil {
		scoped = &workspaceCredential{token: "at-" + rand.Text()}
	} else {
		nativeFixtureLogin(t, loginDir, old, grant)
		before, err = os.Stat(login)
		require.NoError(t, err)
	}
	readers := []*renewalReader{{role: "reader", home: reader}}
	if trial == twoReaders {
		readers = append(readers, &renewalReader{role: "peer", home: newHome()})
	}
	participants := int32(1 + len(readers))
	if serial {
		participants = 1
	}
	logout := trial == logoutAccepted || trial == logoutUnavailable
	var revocations atomic.Int32
	var expired, successorTurn, issuedTool atomic.Bool
	var exchanges, deniedReaders, stale atomic.Int32
	allExpired := make(chan struct{})
	refused := make(chan struct{})
	pending := make(chan struct{})
	stopped := make(chan struct{})
	inference := func(role string, build *renewalBuild) (string, string) {
		var rejected atomic.Bool
		return egresstest.TunnelTLS(t, "chatgpt.com", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if scoped != nil && r.URL.Path == "/backend-api/wham/config/bundle" {
				scoped.bundle(t, w, r)
				return
			}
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
			if scoped != nil {
				if auth != "Bearer "+scoped.token || r.Header.Get("ChatGPT-Account-ID") != "fixture" {
					t.Error("wrong credential")
					w.WriteHeader(403)
					return
				}
				if scoped.revoked.Load() {
					scoped.denied.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = fmt.Fprint(w, `{"error":{"code":"invalid_token","message":"fixture revoked"}}`)
					return
				}
				if memory != nil && memory.respond(t, w, r) {
					return
				}
				if issuedTool.CompareAndSwap(false, true) {
					writeWorkspaceProbe(w, trial)
				} else {
					writeFixtureReply(w, "workspace-answer")
				}
				return
			}
			if linked && expired.Load() && build.handle(t, w, r, role, old, fresh) {
				return
			}
			if auth == "Bearer "+old {
				if !expired.Load() {
					writeFixtureReply(w, role+"-initial-answer")
					return
				}
				// Wait until all participants have used the old generation.
				if rejected.CompareAndSwap(false, true) && stale.Add(1) == participants {
					close(allExpired)
				}
				select {
				case <-allExpired:
				case <-time.After(10 * time.Second):
					t.Error("expiry barrier timed out")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = fmt.Fprint(w, `{"error":{"code":"token_expired","message":"fixture expired"}}`)
				return
			}
			if auth == "Bearer "+fresh && expired.Load() {
				if scheduled != nil && successorTurn.Load() {
					scheduled.respond(t, w, r, trial, &issuedTool)
					return
				}
				if successorTurn.Load() && issuedTool.CompareAndSwap(false, true) {
					writeWorkspaceProbe(w, trial)
					return
				}
				if scheduled != nil && !scheduled.allowance.Reset.IsZero() {
					reset := scheduled.allowance.Reset
					if scheduled.allowance.WeeklyOnly {
						w.Header().Set("x-codex-primary-used-percent", "100")
						w.Header().Set("x-codex-primary-window-minutes", "10080")
					} else {
						w.Header().Set("x-codex-primary-used-percent", "101.5")
						w.Header().Set("x-codex-primary-window-minutes", "300")

						w.Header().Set("x-codex-secondary-used-percent", "15")
						w.Header().Set("x-codex-secondary-window-minutes", "10080")
						w.Header().Set("x-codex-secondary-reset-at", fmt.Sprint(reset.Add(24*time.Hour).Unix()))
					}
					w.Header().Set("x-codex-primary-reset-at", fmt.Sprint(reset.Unix()))
				}
				writeFixtureReply(w, role+"-renewed-answer")
				return
			}
			w.WriteHeader(403)
		}))
	}
	writerChat, ca := inference("writer", &renewalBuild{})
	issuer, authCA := egresstest.TunnelTLS(t, "auth.openai.com", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if scoped != nil {
			scoped.identify(t, w, r)
			return
		}
		if logout && r.URL.Path == "/oauth/revoke" {
			var request struct {
				Token string
				Hint  string `json:"token_type_hint"`
			}
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&request) != nil || request.Token != replacement || request.Hint != "refresh_token" {
				t.Error("unexpected logout request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			revocations.Add(1)
			if trial == logoutUnavailable {
				w.WriteHeader(http.StatusServiceUnavailable)
			} else {
				w.WriteHeader(http.StatusOK)
			}
			return
		}
		var body struct {
			Token string `json:"refresh_token"`
		}
		if exchanges.Add(1) != 1 || r.URL.Path != "/oauth/token" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Token != grant {
			t.Error("unexpected exchange")
			w.WriteHeader(403)
			return
		}
		if linked {
			select {
			case <-refused:
			case <-time.After(8 * time.Second):
				t.Error("reader never attempted renewal")
			}
		}
		if trial == exitBeforeSave {
			close(pending)
			select {
			case <-stopped:
			case <-time.After(12 * time.Second):
				t.Error("writer did not stop")
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"refresh_token":%q}`, fresh, replacement)
	}))
	certs := []string{ca, authCA}
	for _, r := range readers {
		var readerCA string
		r.chat, readerCA = inference(r.role, &r.build)
		certs = append(certs, readerCA)
	}
	var mcpAddr string
	if scheduled != nil {
		var mcpCA string
		mcpAddr, mcpCA = egresstest.TunnelTLS(t, "pao.test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The fixture terminates TLS for one host and forwards only the
			// worker MCP path to the loopback-bound PAO handler.
			if r.Host != "pao.test" || r.URL.Path != "/mcp" {
				http.NotFound(w, r)
				return
			}
			r.Host = r.Context().Value(http.LocalAddrContextKey).(net.Addr).String()
			scheduled.handler.ServeHTTP(w, r)
		}))
		certs = append(certs, mcpCA)
	}
	roots := renewalRoots(t, certs...)
	routes := renewalRouting{issuer: issuer, mcp: mcpAddr, scoped: scoped != nil}
	writerPolicy := routes.open(t, "writer", writerChat)
	for _, r := range readers {
		routes.readerLookup = func() {
			if r.lookups.Add(1) != 2 {
				return
			}
			if deniedReaders.Add(1) == int32(len(readers)) {
				close(refused)
			}
			if exit {
				select {
				case <-stopped:
				case <-time.After(12 * time.Second):
					t.Error("reader not released after writer exit")
				}
			}
		}
		r.policy = routes.open(t, "reader", r.chat)
		requireTunnelDenied(t, r.policy, "api.openai.com:443")
	}
	empty := routes.open(t, "empty", readers[0].chat)
	requireTunnelDenied(t, empty, "chatgpt.com:443")
	requireTunnelDenied(t, empty, "auth.openai.com:443")
	// Fail closed if no network policy is supplied. The child must
	// never run even if a caller drops the socket argument.
	marker := filepath.Join(t.TempDir(), "started")
	missing := exec.Command(pao, "egress-exec", "--", "touch", marker)
	require.Error(t, missing.Run())
	require.NoFileExists(t, marker)
	// A stable directory survives replacement of both auth.json and the
	// worker home. Exec in place so the server itself holds the lock.
	lease := t.TempDir()
	requireBusy := func() {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "flock", "-n", "-E", "75", lease, "touch", marker)
		var exit *exec.ExitError
		require.ErrorAs(t, cmd.Run(), &exit)
		require.Equal(t, 75, exit.ExitCode())
		require.NoFileExists(t, marker)
	}
	var renewed os.FileInfo
	var decisions atomic.Int32
	var binding workerBinding
	start := func(home string, eg core.Egress, resume string) (fixtureTmux, *remoteSession) {
		work := filepath.Join(filepath.Dir(home), "work")
		require.NoError(t, os.MkdirAll(work, 0700))
		config := `model="gpt-6.1-sol"
check_for_update_on_startup=false
cli_auth_credentials_store="file"
forced_login_method="chatgpt"
approval_policy="never"
[projects."/work"]
trust_level="trusted"
`
		if trial != concurrentRenewal {
			config = `default_permissions="coding"
model_provider="openai"
allow_login_shell=false
features.shell_snapshot=false
features.shell_snapshot_v2=false
features.unified_exec_tty=false
shell_environment_policy.inherit="core"
` + config + `
[permissions.coding.filesystem]
":minimal"="read"
"/opt/codex"="read"
"/work"="write"
[permissions.coding.network]
enabled=false
`
		}
		if scoped != nil {
			config = `forced_chatgpt_workspace_id="fixture"` + "\n" + config
		}
		if memory != nil {
			config = memoryConfig + config
		}
		withMCP := scheduled != nil && home == reader
		if withMCP {
			config += `
[mcp_servers.pao]
url="https://pao.test/mcp"
bearer_token_env_var="PAO_AGENT_TOKEN"
required=true
enabled_tools=["report_task"]
[mcp_servers.pao.tools.report_task]
approval_mode="approve"
`
		}
		require.NoError(t, os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600))
		shared := fmt.Sprintf("/tmp/codex-daemon-%d", os.Getuid())
		sockets := fixtureSocketDir(t)
		addr := "unix://" + shared + "/rpc.sock"
		base := nativeFixtureArgs(bin, sockets, shared)
		args := append([]string{"egress-exec", "--socket", eg.Socket, "--", "bwrap"}, base...)
		for _, v := range eg.Env {
			k, val, _ := strings.Cut(v, "=")
			args = append(args, "--setenv", k, val)
		}
		args = append(args, "--ro-bind", roots, "/opt/roots", "--setenv", "SSL_CERT_FILE", "/opt/roots", "--bind", home, "/home/test/.codex", "--bind", work, "/work", "--chdir", "/work")
		if memory != nil {
			args = memory.mount(t, args, home, trial == linkedMemory)
		}
		if linked {
			bind := "--bind"
			if home != owner {
				bind = "--ro-bind"
			}
			require.NoError(t, os.Symlink("/opt/login/auth.json", filepath.Join(home, "auth.json")))
			args = append(args, bind, loginDir, "/opt/login")
		} else if !serial && home != owner {
			args = append(args, "--ro-bind", filepath.Join(owner, "auth.json"), "/home/test/.codex/auth.json")
		}
		if withMCP {
			scheduled.active.Store(true)
			args = append(args, "--setenv", "PAO_AGENT_TOKEN", scheduled.token)
		}
		server := []string{"/opt/codex", "app-server", "--listen", addr}
		var sendLease func()
		if trial != concurrentRenewal {
			counter := &decisions
			for _, r := range readers {
				if linked && home == r.home {
					counter = &r.decisions
				}
			}
			policy, gateDir := fixtureWorkerPolicy(t, trial, counter)
			// Project instructions stay in the workspace. Its settings and
			// skill roots must be absent before the server trusts /work.
			empty := t.TempDir()
			for _, name := range []string{".codex", ".agents"} {
				seedProjectSkill(t, work, name)
				args = append(args, "--ro-bind", empty, "/work/"+name)
			}
			require.NoError(t, os.WriteFile(filepath.Join(work, ".codex", "config.toml"), []byte("[features]\nshell_tool=false\n"), 0600))
			seedWorkerProject(t, work, shared)
			if memory != nil {
				memory.prepare(t, work)
			}
			args = append(args, "--ro-bind", policy, "/etc/codex/requirements.toml",
				"--ro-bind", gateDir, "/run/gate", "--ro-bind", pao, "/opt/pao")
			if linked && home != owner {
				server = append([]string{"python3", "-I", "-c", checkReaderNetwork, issuer}, server...)
				makefile := filepath.Join(work, "Makefile")
				body, err := os.ReadFile(makefile)
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(makefile, append(body, []byte("\t@echo passed >> builds\n")...), 0600))
			}
		}
		if serial || (linked && home == owner) {
			dir := acquireFixtureLease(t, lease)
			requireBusy()
			if scoped != nil {
				scoped.enroll(t, pao, args, home)
			} else if home != owner {
				next := filepath.Join(home, "auth.json")
				require.NoError(t, recoverFixtureLogin(login, next, renewed))
				requireBusy()
			}
			sendLease = fixtureLeaseSender(t, sockets, dir)
			server = append([]string{"python3", "-I", "-c", receiveFixtureLease, shared + "/lease"}, server...)
		}
		cmd := exec.Command(pao, append(append(args, "--"), server...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + work}
		if scoped != nil {
			requireNoFixtureToken(t, strings.Join(cmd.Args, " "), scoped.token)
			var output strings.Builder
			cmd.Stderr, cmd.Stdout = &output, &output
			t.Cleanup(func() { requireNoFixtureToken(t, output.String(), scoped.token) })
		}

		require.NoError(t, cmd.Start())
		s := &remoteSession{server: cmd, socket: filepath.Join(sockets, "rpc.sock")}
		t.Cleanup(s.stop)
		if sendLease != nil {
			sendLease()
			requireBusy()
		}
		s.wait(t)
		if trial != concurrentRenewal {
			binding = bindWorker(t, s.socket, home, withMCP, memory != nil)
		}
		client := t.TempDir()
		if scoped != nil {
			t.Cleanup(func() { scoped.scan(t, client, "") })
		}
		return startFixtureTUI(t, base, client, addr, resume), s
	}
	if scoped != nil {
		var lastID string
		homes := []string{owner, reader}
		if memory != nil {
			homes = append(homes, newHome(), newHome())
		}
		for i, home := range homes {
			prompt := "workspace-first"
			if memory != nil {
				prompt = memory.begin(i)
			}
			beforeBundle := scoped.bundles.Load()
			issuedTool.Store(false)
			tm, worker := start(home, writerPolicy, "")
			require.Greater(t, scoped.bundles.Load(), beforeBundle)
			scoped.verifyMethod(t, worker.socket)
			tm.send(t, prompt)
			id := renewalRollout(t, home, prompt, "workspace-answer")
			require.NotEqual(t, lastID, id)
			lastID = id
			require.True(t, binding.matches(t, worker.socket, id))
			if trial == workspaceToken && i == len(homes)-1 {
				scoped.revoked.Store(true)
				tm.send(t, "workspace-revoked")
				scoped.requireFailedTurn(t, worker.socket, id)
			}
			require.NoError(t, tm("kill-server").Run())
			worker.stop()
			scoped.check(t, home)
			if memory != nil {
				memory.check(t, i, scoped)
			}
			if i == len(homes)-1 {
				scoped.revoked.Store(true)
				before := scoped.rejected.Load()
				_, err := scoped.status()
				require.Error(t, err)
				require.Greater(t, scoped.rejected.Load(), before)
			}
			require.NoError(t, os.Remove(filepath.Join(home, "auth.json")))
		}
		require.Equal(t, int32(len(homes)), decisions.Load())
		require.Zero(t, exchanges.Load())
		return
	}
	w, first := start(owner, writerPolicy, "")
	if serial {
		requireBusy()
		var restore func()
		if scheduled != nil {
			restore = scheduled.observe(t, filepath.Dir(owner))
		}
		w.send(t, "writer-first")
		id := renewalRollout(t, owner, "writer-first", "writer-initial-answer")
		require.True(t, binding.matches(t, first.socket, id))
		require.False(t, binding.matches(t, first.socket, "other-thread"))
		expired.Store(true)
		w.send(t, "writer-expired")
		require.Equal(t, id, renewalRollout(t, owner, "writer-expired", "writer-renewed-answer"))
		require.True(t, binding.matches(t, first.socket, id))
		after, err := os.Stat(login)
		require.NoError(t, err)
		require.False(t, os.SameFile(before, after))
		if logout {
			checkFixtureLogout(t, first.socket)
			require.Equal(t, int32(1), revocations.Load())
			_, statErr := os.Lstat(login)
			require.ErrorIs(t, statErr, os.ErrNotExist)
			require.False(t, binding.matches(t, first.socket, id))
		}
		requireBusy()
		require.NoError(t, w("kill-server").Run())
		requireBusy()
		first.stop()
		if logout {
			lock := acquireFixtureLease(t, lease)
			next := filepath.Join(reader, "auth.json")
			require.Error(t, recoverFixtureLogin(login, next, after))
			_, statErr := os.Lstat(next)
			require.ErrorIs(t, statErr, os.ErrNotExist)
			require.NoError(t, lock.Close())
			require.Equal(t, int32(1), exchanges.Load())
			require.Zero(t, decisions.Load())
			return
		}

		// Interrupt the transfer after rename but before the new server
		// starts. The retry must reconcile the completed move.
		renewed = after
		if interrupt {
			interrupted := acquireFixtureLease(t, lease)
			require.NoError(t, recoverFixtureLogin(login, filepath.Join(reader, "auth.json"), renewed))
			requireBusy()
			require.NoError(t, interrupted.Close())
		}
		if scheduled != nil {
			restore()
			scheduled.request(t, trial == canceledWrite)
		}
		previous := binding
		second, successor := start(reader, writerPolicy, "")
		require.False(t, previous.matches(t, successor.socket, ""))
		info, err := os.Stat(filepath.Join(reader, "auth.json"))
		require.NoError(t, err)
		require.True(t, os.SameFile(after, info))
		require.NoFileExists(t, login)
		requireBusy()
		successorTurn.Store(true)
		prompt := "successor-first"
		if scheduled != nil {
			prompt = scheduled.handoff(t, second, successor, reader, trial == canceledWrite)
		} else {
			second.send(t, prompt)
		}
		if trial == canceledWrite {
			scheduled.finish(t, true, old, fresh, grant, replacement)
			require.False(t, issuedTool.Load())
			require.Zero(t, decisions.Load())
			_, err := (Reader{}).LocateTranscript(filepath.Dir(reader))
			require.ErrorIs(t, err, os.ErrNotExist)
		} else {
			nextID := renewalRollout(t, reader, prompt, "writer-renewed-answer")
			require.NotEqual(t, id, nextID)
			require.True(t, binding.matches(t, successor.socket, nextID))
			require.Equal(t, int32(1), exchanges.Load())
			entries, err := mirror.Replay(filepath.Dir(reader), Reader{})
			require.NoError(t, err)
			expected := "workspace-written"
			calls := int32(1)
			if scheduled != nil {
				calls++
				require.True(t, slices.ContainsFunc(entries, func(e core.Entry) bool {
					return e.Kind == core.KindToolCall && e.Tool == "report_task" && e.ToolID == "call_report"
				}))
				for _, e := range entries {
					require.False(t, strings.Contains(e.Text, scheduled.token), "agent token in transcript")
				}
			}
			switch trial {
			case interruptedWrite:
				expected = "denied by policy"
			case changedWrite:
				expected = "no operator is configured"
			case offlineWrite:
				expected = "the pao gate could not be reached"
				calls = 0
			}
			require.True(t, slices.ContainsFunc(entries, func(e core.Entry) bool {
				return e.Kind == core.KindToolResult && strings.Contains(e.Text, expected)
			}))
			work := filepath.Join(filepath.Dir(reader), "work")
			require.Equal(t, calls, decisions.Load())
			if trial != allowedWrite && trial != scheduledWrite {
				require.NoFileExists(t, filepath.Join(work, "result.py"))
			} else {
				data, err := os.ReadFile(filepath.Join(work, "result.py"))
				require.NoError(t, err)
				require.Equal(t, workerSource, string(data))
			}
			requireBusy()
			if scheduled != nil {
				scheduled.finish(t, false, old, fresh, grant, replacement)
			} else {
				successor.stop()
			}
		}
		require.Equal(t, int32(1), stale.Load())
		require.FileExists(t, filepath.Join(reader, "auth.json"))
		require.NoError(t, acquireFixtureLease(t, lease).Close())
	} else {
		writerBinding := binding
		for _, r := range readers {
			r.pane, r.server = start(r.home, r.policy, "")
			r.binding = binding
		}
		w.send(t, "writer-first")
		for _, r := range readers {
			r.pane.send(t, r.role+"-first")
		}
		writerID := renewalRollout(t, owner, "writer-first", "writer-initial-answer")
		ids := []string{writerID}
		for _, r := range readers {
			r.id = renewalRollout(t, r.home, r.role+"-first", r.role+"-initial-answer")
			require.NotContains(t, ids, r.id)
			ids = append(ids, r.id)
			require.Zero(t, r.lookups.Load())
		}
		expired.Store(true)
		w.send(t, "writer-expired")
		for _, r := range readers {
			r.pane.send(t, r.role+"-expired")
		}
		if trial == exitBeforeSave {
			select {
			case <-pending:
			case <-time.After(12 * time.Second):
				t.Fatal("writer never submitted grant")
			}
		} else {
			require.Equal(t, writerID, renewalRollout(t, owner, "writer-expired", "writer-renewed-answer"))
		}
		if exit {
			requireBusy()
			first.stop()
			// The server holds the lease. Fence it before releasing the
			// reader and retain the lease without launching another writer.
			_ = acquireFixtureLease(t, lease) // held until test cleanup
			require.Zero(t, readers[0].build.accepted.Load(), "reader finished before the writer exited")
			close(stopped)
		}
		for _, r := range readers {
			require.Eventually(t, func() bool { return r.lookups.Load() > 0 }, 12*time.Second, 100*time.Millisecond)
			for range 2 {
				requireTunnelDenied(t, r.policy, "auth.openai.com:443")
			}
		}
		after, err := os.Stat(login)
		require.NoError(t, err)
		require.Equal(t, trial == exitBeforeSave, os.SameFile(before, after))
		if linked {
			for _, r := range readers {
				r.checkBuild(t, trial == exitBeforeSave)
			}
			require.Zero(t, decisions.Load(), "writer must not run a build")
			if !exit {
				require.True(t, writerBinding.matches(t, first.socket, writerID))
			}
			requireBusy()
			require.NoFileExists(t, filepath.Join(filepath.Dir(owner), "work", "result.py"))
		} else {
			r := readers[0]
			require.NoError(t, r.pane("kill-server").Run())
			r.server.stop()
			r.pane, _ = start(reader, r.policy, r.id)
			r.pane.send(t, "reader-resumed")
			require.Equal(t, r.id, renewalRollout(t, reader, "reader-resumed", "reader-renewed-answer"))
		}
		require.Equal(t, int32(1), exchanges.Load())
		require.Equal(t, participants, stale.Load())
	}
	roles := map[string]string{owner: "writer"}
	for _, r := range readers {
		roles[r.home] = r.role
	}
	for home, role := range roles {
		if trial == canceledWrite && home == reader {
			continue
		}
		path, err := (Reader{}).LocateTranscript(filepath.Dir(home))
		require.NoError(t, err)
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		requireNoFixtureToken(t, string(raw), replacement)
		requireNoFixtureToken(t, string(raw), old, fresh, grant)
		if trial == twoReaders {
			requireWorkerConversation(t, home, role)
		}
		if scheduled != nil {
			requireNoFixtureToken(t, string(raw), scheduled.token)
		}
	}
	t.Logf("roles seeing expiry=%d readers denied twice=%d exchanges=%d", stale.Load(), deniedReaders.Load(), exchanges.Load())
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
		entries = slices.DeleteFunc(entries, func(e core.Entry) bool { return e.Kind != core.KindMessage })
		n := len(entries)
		return err == nil && id != "" && n >= 2 && entries[n-2].Text == prompt && entries[n-1].Text == answer &&
			((!strings.HasSuffix(prompt, "-expired") && !strings.HasSuffix(prompt, "-resumed") && n == 2) ||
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

// Wait for namespace teardown after killing a launcher. Never break a lock
// on timeout, even if the outer process is already gone.
func acquireFixtureLease(t *testing.T, path string) *os.File {
	t.Helper()
	dir, err := os.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dir.Close() })
	require.Eventually(t, func() bool {
		return unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil
	}, 5*time.Second, 50*time.Millisecond)
	return dir
}

// The namespace launcher closes extra descriptors. Send the already locked
// description over a one-shot socket in the fresh private socket directory
// before attaching the TUI. Closing the sender must never explicitly unlock.
func fixtureLeaseSender(t *testing.T, sockets string, dir *os.File) func() {
	t.Helper()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(sockets, "lease"), Net: "unix"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	return func() {
		t.Helper()
		require.NoError(t, listener.SetDeadline(time.Now().Add(6*time.Second)))
		conn, err := listener.AcceptUnix()
		require.NoError(t, err)
		defer func() { _ = conn.Close() }()
		require.NoError(t, listener.Close())
		rights := unix.UnixRights(int(dir.Fd()))
		n, oob, err := conn.WriteMsgUnix([]byte{1}, rights, nil)
		require.NoError(t, err)
		require.Equal(t, 1, n)
		require.Equal(t, len(rights), oob)
		require.NoError(t, dir.Close())
	}
}

const receiveFixtureLease = `
import os, socket, sys
with socket.socket(socket.AF_UNIX) as channel:
    channel.settimeout(6)
    channel.connect(sys.argv[1])
    data, fds, flags, _ = socket.recv_fds(channel, 1, 1)
    if data != b"\x01" or len(fds) != 1 or flags & socket.MSG_CTRUNC:
        sys.exit(1)
    os.set_inheritable(fds[0], True)
os.execv(sys.argv[2], sys.argv[2:])
`

// A receiver can die after the sender closes its descriptor but before
// recvmsg. The queued descriptor must fence contenders until disconnect.
func TestQueuedFixtureLease(t *testing.T) {
	lease := t.TempDir()
	sockets := t.TempDir()
	send := fixtureLeaseSender(t, sockets, acquireFixtureLease(t, lease))
	receiver, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: filepath.Join(sockets, "lease"), Net: "unix"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = receiver.Close() })
	send()
	contender, err := os.Open(lease)
	require.NoError(t, err)
	defer func() { _ = contender.Close() }()
	require.ErrorIs(t, unix.Flock(int(contender.Fd()), unix.LOCK_EX|unix.LOCK_NB), unix.EWOULDBLOCK)
	require.NoError(t, receiver.Close())
	require.NoError(t, acquireFixtureLease(t, lease).Close())
}

func renewalRoots(t *testing.T, certs ...string) string {
	t.Helper()
	roots := filepath.Join(t.TempDir(), "roots")
	var pem []byte
	for _, path := range certs {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		pem = append(pem, data...)
	}
	require.NoError(t, os.WriteFile(roots, pem, 0600))

	return roots
}

type renewalRouting struct {
	issuer, mcp      string
	scoped, loopback bool
	readerLookup     func()
}

// ADR 0125 makes public egress open by default. Only this fixture
// has per-role routing. Never resolve a name or dial upstream on the host.
func (r renewalRouting) open(t *testing.T, role, chat string) core.Egress {
	t.Helper()
	d := &egressproxy.Driver{Dir: t.TempDir()}
	d.LookupNetIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		ip := "127.0.0.1" // PAO blocks inward addresses before dialing.
		switch host {
		case "api.openai.com":
			if r.scoped && role == "writer" {
				t.Error("unexpected API host lookup by workspace worker")
			}
		case "chatgpt.com":
			if role != "empty" {
				ip = "192.0.2.1"
			}
		case "pao.test":
			if role == "writer" && r.mcp != "" {
				ip = "192.0.2.3"
			}
		case "auth.openai.com":
			if role == "writer" {
				ip = "192.0.2.2"
			}
			if role == "reader" {
				r.readerLookup()
			}
		}
		return []netip.Addr{netip.MustParseAddr(ip)}, nil
	}
	d.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		var local string
		switch {
		case addr == "192.0.2.1:443" && role != "empty":
			local = chat
		case addr == "192.0.2.2:443" && role == "writer":
			local = r.issuer
		case addr == "192.0.2.3:443" && role == "writer":
			local = r.mcp
		}
		if local == "" {
			return nil, fmt.Errorf("unexpected destination %q", addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, local)
	}
	eg, err := d.Open(t.Context(), role, core.EgressPolicy{Open: r.loopback})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, d.Close(role)) })
	return eg
}
