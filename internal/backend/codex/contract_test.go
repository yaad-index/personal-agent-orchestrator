//go:build contract

package codex

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/compact"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
	egressproxy "github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

// Exercise the interactive CLI and real paste path with synthetic credentials,
// a local Responses endpoint and an authenticated MCP server.
func TestContract(t *testing.T) {
	for _, bin := range []string{"codex", "tmux"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not installed")
		}
	}
	t.Run("workspace-mismatch", func(t *testing.T) { rejectWrongWorkspace(t, false) })
	t.Run("service-mismatch", func(t *testing.T) { rejectWrongWorkspace(t, true) })
	for _, mode := range []string{"direct", "injected", "chatgpt", "workspace", "usage-limit", "usage-limit-no-windows", "usage-limit-throttle", "edit", "edit-api", "shell", "shell-api", "skills", "skills-api", "report", "report-api", "exclude", "exclude-api", "exclude-control", "compact", "compact-api"} {
		t.Run(mode, func(t *testing.T) { runCLI(t, mode) })
	}
}

// A valid login for another workspace must fail in the native preflight,
// before the interactive CLI starts or can accept a prompt.
func rejectWrongWorkspace(t *testing.T, shared bool) {
	p, l := fixture(t, t.TempDir())
	p.Startup.Command = "codex -c forced_login_method=chatgpt"
	p.Account, p.WorkspaceID = "team", "11111111-1111-4111-8111-111111111111"
	if shared {
		p.User, p.LoginOwner = "alice", "alice"
	}
	env := subscriptionEnv(t, p, rand.Text(), "22222222-2222-4222-8222-222222222222", http.NotFoundHandler(), nil)
	a := Adapter{}
	s, err := a.Command(p, l)
	require.NoError(t, err)
	preflight, _, ok := strings.Cut(s.Command, "&&\nexec ")
	require.True(t, ok)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", preflight)
	cmd.Dir = p.Workdir
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + l.Home, "PAO_AGENT_TOKEN=fixture", "PAO_MCP_URL=http://localhost"}, s.Env...)
	cmd.Env = append(cmd.Env, env...)
	err = cmd.Run()
	require.Error(t, err)
	require.ErrorContains(t, a.LaunchError(p, err), "forced_chatgpt_workspace_id="+p.WorkspaceID)
	if shared {
		require.FileExists(t, filepath.Join(l.Home, ".codex", "auth.json"))
		require.NoError(t, checkProfileLogin(p, false))
	}
}

// Keep upstream trust on the proxy side. The CLI must use the generated
// certificate bundle and placeholder, just as on an open node.
func injectedEnv(t *testing.T, name, providerKey string, responses http.Handler, fills *atomic.Int32) []string {
	t.Helper()
	env := proxyFixtureEnv(t, name, "OPENAI_API_KEY", func() string { return providerKey }, responses, fills)
	require.False(t, strings.Contains(strings.Join(env, "\n"), providerKey))
	return env
}

func fixtureLookup(want string) func(context.Context, string, string) ([]netip.Addr, error) {
	return func(ctx context.Context, network, host string) ([]netip.Addr, error) {
		if host != want {
			return nil, fmt.Errorf("unexpected destination %q", host)
		}
		return egresstest.LookupPublic(ctx, network, host)
	}
}

func proxyFixtureEnv(t *testing.T, name, variable string, resolve func() string, responses http.Handler, fills *atomic.Int32) []string {
	t.Helper()
	addr, roots := egresstest.StartTLS(t, responses)
	proxy := &egressproxy.Driver{
		Dir: t.TempDir(), UpstreamRoots: roots,
		LookupNetIP: fixtureLookup("a.test"),
		Dial: func(ctx context.Context, network, host string) (net.Conn, error) {
			if host != "192.0.2.1:443" {
				return nil, fmt.Errorf("unexpected destination %q", host)
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
		Carries: func(agent string) []string {
			if agent == name {
				return []string{"research"}
			}
			return nil
		},
		Secrets: core.SecretResolverFunc(func(name string) ([]byte, error) {
			if name != "research-key" {
				return nil, fmt.Errorf("unexpected secret %q", name)
			}
			return []byte(resolve()), nil
		}),
		Answered: func(agent, secret, host string, status int) {
			if agent == name && secret == "research-key" && host == "a.test" && status == http.StatusOK {
				fills.Add(1)
			}
		},
	}
	eg, err := proxy.Open(t.Context(), name, core.EgressPolicy{
		Open: true,
		Inject: []core.InjectRule{{
			Secret: "research-key", Hosts: []string{"a.test"},
			Env: variable, Tags: []string{"research"},
		}},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, proxy.Close(name)) })

	for _, entry := range eg.Env {
		if placeholder, ok := strings.CutPrefix(entry, variable+"="); ok {
			require.NotEmpty(t, placeholder)
			return eg.Env
		}
	}
	t.Fatal("missing provider placeholder")
	return nil
}

func writeSubscription(t *testing.T, p core.Profile, providerKey, workspace string) {
	t.Helper()
	dir, err := loginHome(p)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(dir, 0700))
	claims := fmt.Sprintf(`{"https://api.openai.com/auth":{"chatgpt_account_id":%q}}`, workspace)
	auth := fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"id_token":"e30.%s.fixture","access_token":%q,"refresh_token":"synthetic","account_id":%q},"last_refresh":%q}`, base64.RawURLEncoding.EncodeToString([]byte(claims)), providerKey, workspace, time.Now().UTC().Format(time.RFC3339))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "auth.json"), []byte(auth), 0600))
}

// Give Codex an isolated synthetic login and route its built-in provider
// through a loopback-only tunnel. The upstream checks the selected account
// and bearer token, so a fallback to the inherited API key fails the test.
func subscriptionEnv(t *testing.T, p core.Profile, providerKey, workspace string, responses http.Handler, modes *modeTrial) []string {
	t.Helper()

	writeSubscription(t, p, providerKey, workspace)

	return subscriptionTunnel(t, p, responses, modes)
}

func subscriptionTunnel(t *testing.T, p core.Profile, responses http.Handler, modes *modeTrial) []string {
	t.Helper()
	addr, root := egresstest.TunnelTLS(t, "chatgpt.com", responses)
	proxy := &egressproxy.Driver{Dir: t.TempDir(), LookupNetIP: fixtureLookup("chatgpt.com"),
		Dial: func(ctx context.Context, network, host string) (net.Conn, error) {
			if host != "192.0.2.1:443" {
				return nil, fmt.Errorf("unexpected destination %q", host)
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}}
	policy := core.EgressPolicy{Open: modes == nil || !modes.mode.Confined()}
	if !policy.Open {
		api, roots := egresstest.StartTLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer fixture-upstream" {
				http.Error(w, "missing injection", 401)
				return
			}
			_, _ = w.Write([]byte("ok"))
		}))
		proxy.SystemBundle = root
		proxy.UpstreamRoots = roots
		proxy.Carries = func(string) []string { return []string{"work"} }
		proxy.Secrets = core.SecretResolverFunc(func(string) ([]byte, error) { return []byte("fixture-upstream"), nil })
		proxy.LookupNetIP = func(ctx context.Context, network, host string) ([]netip.Addr, error) {
			if host == "a.test" {
				return []netip.Addr{netip.MustParseAddr("192.0.2.2")}, nil
			}
			return fixtureLookup("chatgpt.com")(ctx, network, host)
		}
		dial := proxy.Dial
		proxy.Dial = func(ctx context.Context, network, host string) (net.Conn, error) {
			if host == "192.0.2.2:443" {
				return (&net.Dialer{}).DialContext(ctx, network, api)
			}
			return dial(ctx, network, host)
		}
		policy.Inject = []core.InjectRule{{Secret: "test", Env: "GH_TOKEN", Hosts: []string{"a.test"}, Tags: []string{"work"}}}
		modes.proxyEnv, modes.proxyFiles = proxy.ShellAccess(p.Name, policy.Inject)
	}
	eg, err := proxy.Open(t.Context(), p.Name, policy)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, proxy.Close(p.Name)) })
	if modes != nil {
		modes.socket = eg.Socket
		if !policy.Open {
			return append(eg.Env, "OPENAI_API_KEY=wrong-key", "UNRELATED_VALUE=private")
		}
	}
	return append(eg.Env, "SSL_CERT_FILE="+root, "OPENAI_API_KEY=wrong-key")
}

func runCLI(t *testing.T, mode string) {
	RunConfiguredCLI(t, mode, nil)
}

// ToolTrial supplies the node from an external test to avoid importing
// the backend registry from the adapter.
type ToolTrial struct {
	Handler  http.Handler
	Policy   *gate.Policy
	Restart  func()
	Revoke   func()
	Schedule *ScheduleTrial
}

func RunConfiguredCLI(t *testing.T, mode string, trial *ToolTrial) {
	t.Helper()
	runConfiguredCLI(t, mode, trial, nil)
}

func contractSocket() string { return fmt.Sprintf("pao-codex-%d", os.Getpid()) }

func runConfiguredCLI(t *testing.T, mode string, trial *ToolTrial, modes *modeTrial) {
	t.Helper()
	scheduled := trial != nil && trial.Schedule != nil
	injected := mode == "injected"
	writer := mode == "single-writer" || mode == "service-writer"
	rotation := mode == "updated" || mode == "pinned" || writer
	reading := mode == "skills" || mode == "skills-api"
	shell := mode == "shell" || mode == "shell-api"
	source := "source"
	if shell && modes != nil && modes.assigned {
		source = "project/source"
	}
	reporting := mode == "report" || mode == "report-api"
	exclusionTrial := strings.HasPrefix(mode, "exclude")
	editing := exclusionTrial || trial != nil || reporting || shell || mode == "edit" || mode == "edit-api"
	var checkpoint compactTrial
	compacting := strings.HasPrefix(mode, "compact")
	limited := strings.HasPrefix(mode, "usage-limit")
	native := mode == "memory-extract" || limited || mode == "schedule-service" || mode == "schedule" || mode == "compact" || mode == "exclude" || mode == "tools" || mode == "report" || mode == "skills" || mode == "shell" || mode == "edit" || mode == "chatgpt" || mode == "workspace" || rotation
	shared := mode == "schedule-service" || mode == "service-writer" || (modes != nil && modes.shared)
	workspace := "fixture"
	if mode == "workspace" || mode == "schedule" || limited || shared {
		workspace = "11111111-1111-4111-8111-111111111111"
	}
	var connected, memorySeen, extracted atomic.Bool
	srv := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	var reports atomic.Int32
	if reporting {
		for _, name := range []string{"report_task", "other_task"} {
			mcp.AddTool(srv, &mcp.Tool{Name: name, Description: "fixture " + name}, func(_ context.Context, _ *mcp.CallToolRequest, in struct {
				ID string `json:"id"`
			}) (*mcp.CallToolResult, any, error) {
				if name != "report_task" || in.ID != "allowed" {
					t.Error("unexpected task call", name, in.ID)
				}
				reports.Add(1)
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "fixture-reported"}}}, nil, nil
			})
		}
	}
	agentToken := "fixture-agent"
	var handler http.Handler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	if trial != nil {
		handler = trial.Handler
	}
	providerKey := rand.Text()
	renewed := rand.Text()
	var expired, rejected, recovered atomic.Bool
	var attempts, calls atomic.Int32
	if modes != nil && shell {
		// Precede the existing patch/build sequence with a red action.
		calls.Store(-2)
		if modes.assigned {
			// Native patching and shell commands must both respect a read-only mount.
			calls.Store(-3)
		}
	} else if shell {
		// Start at call zero with a patch consumed by the authorized build.
		calls.Store(-1)
	}
	var stopGate func()
	var pao, outside string
	if editing || reading {
		pao = filepath.Join(t.TempDir(), "pao")
		output, err := exec.Command("go", "build", "-o", pao, "../../../cmd/pao").CombinedOutput()
		require.NoError(t, err, string(output))
		outside = filepath.Join(t.TempDir(), "outside")
	}
	responses := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := "/v1/responses"
		if native {
			path = "/backend-api/codex/responses"
			if r.Method == "GET" && r.URL.Path == path {
				w.WriteHeader(http.StatusUpgradeRequired)
				return
			}
			if r.URL.Path == "/backend-api/wham/accounts/check" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"accounts":[{"id":%q,"workspace_backend_origin":"https://chatgpt.com","account_routing_override":"NO_CONSTRAINT"}]}`, workspace)
				return
			}
			if r.Header.Get("ChatGPT-Account-ID") != workspace {
				w.WriteHeader(403)
				return
			}
		}
		key := providerKey
		if expired.Load() && r.URL.Path == path {
			key = renewed
			if r.Header.Get("Authorization") == "Bearer "+providerKey {
				rejected.Store(true)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = fmt.Fprint(w, `{"error":{"code":"token_expired","message":"fixture expired"}}`)
				return
			}
			if r.Header.Get("Authorization") == "Bearer "+renewed {
				recovered.Store(true)
			}
		}
		if r.URL.Path != path || r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(403)
			return
		}
		if native {
			w.Header().Set("x-codex-primary-used-percent", "23")
			w.Header().Set("x-codex-primary-window-minutes", "300")
			w.Header().Set("x-codex-primary-reset-at", "1893456000")
			w.Header().Set("x-codex-secondary-used-percent", "42")
			w.Header().Set("x-codex-secondary-window-minutes", "10080")
			w.Header().Set("x-codex-secondary-reset-at", "1893556000")
		}
		if limited && rejected.Load() {
			if mode != "usage-limit" {
				clear(w.Header())
			} else {
				w.Header().Set("x-codex-primary-used-percent", "100")
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			if mode == "usage-limit-throttle" {
				_, _ = fmt.Fprint(w, `{"error":{"code":"rate_limit_exceeded","type":"rate_limit_exceeded","message":"private diagnostic"}}`)
				return
			}
			_, _ = fmt.Fprint(w, `{"error":{"type":"usage_limit_reached","message":"private diagnostic","resets_at":1893456000,"limit_window_minutes":300}}`)
			return
		}
		if mode == "memory-extract" {
			body := modelRequest(t, r)
			if strings.Contains(body, "rollout_summary") && strings.Contains(body, "raw_memory") && strings.Contains(body, "ping") {
				extracted.Store(true)
				writeFixtureReply(w, `{"raw_memory":"fixture extraction","rollout_slug":"fixture","rollout_summary":"fixture summary"}`)
				return
			}
		}
		if compacting && checkpoint.respond(t, w, r) {
			return
		}
		if exclusionTrial {
			respondToExclusions(t, w, r, calls.Add(1), mode == "exclude-control")
			return
		}
		if trial != nil {
			if scheduled {
				trial.Schedule.respond(t, w, r)
				return
			}
			respondToProxy(t, w, r, calls.Add(1), trial)
			return
		}
		if modes != nil {
			var req struct{ Model string }
			// Keep native title requests out of the foreground tool sequence.
			body := modelRequest(t, r)
			if err := json.Unmarshal([]byte(body), &req); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.Model == "gpt-6.1-sol" && modes.memoryFact != "" && !memorySeen.Swap(true) {
				if !strings.Contains(body, modes.memoryFact) {
					t.Error("previous memory missing from first foreground request")
				}
			}
			if req.Model != "gpt-6.1-sol" {
				writeFixtureReply(w, "background")
				return
			}
		}
		if reporting {
			respondToReport(w, calls.Add(1))
			return
		}
		if reading {
			respondToSkill(t, w, r, calls.Add(1))
			return
		}
		if editing {
			switch i := calls.Add(1); i {
			case -2:
				writeEditCall(w, 10, "reference/forbidden")
				return
			case -1:
				writeShellCall(w, 9, "touch restricted")
				return
			case 0:
				writeEditCall(w, i, source)
				return
			case 1, 2, 3, 4, 5, 6, 7:
				if i == 6 {
					stopGate()
				}
				if i == 7 {
					if err := os.Chmod(pao, 0600); err != nil {
						t.Error(err)
					}
				}
				name := []string{"allowed", "denied", outside, "malformed", "timeout", "offline", "missing"}[i-1]
				if shell {
					cmd := "touch " + name
					switch i {
					case 1:
						cmd = testCommand
					case 3:
						cmd = "make changed"
					}
					writeShellCall(w, i, cmd)
				} else {
					writeEditCall(w, i, name)
				}
				return
			}
		}
		writeFixtureReply(w, "pong")
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reporting && r.URL.Path == "/other" {
			if r.Header.Get("Authorization") != "" {
				t.Error("agent token sent to unrelated server")
			}
			handler.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/mcp" && r.Header.Get("Authorization") == "Bearer "+agentToken {
			connected.Store(true)
			handler.ServeHTTP(w, r)
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer server.Close()
	home := t.TempDir()
	if modes != nil {
		home = modes.home
	}
	p, l := fixture(t, home)
	if modes != nil {
		p.Mode = modes.mode
		p.AssignedHome = modes.assigned
		l.MCPURL = server.URL + "/mcp"
		p.Workdir = filepath.Join(home, "work")
		require.NoError(t, os.MkdirAll(p.Workdir, 0700))
		p.Transcript.Path = Adapter{}.TranscriptDir(home, p)
		modes.forward(t, server, p)
		if modes.memoryFact != "" {
			dir := filepath.Join(p.Transcript.Path, "live", "memories")
			if modes.memoryFolder != "" {
				modes.project = modes.memoryFolder
				dir = filepath.Join(modes.project, "notes")
				l.Memory = filepath.Join(p.Workdir, "project", "notes")
				l.MemorySource = dir
			}
			require.NoError(t, os.MkdirAll(dir, 0700))
			summary := filepath.Join(dir, "memory_summary.md")
			if modes.memoryFolder == "" {
				require.NoError(t, os.WriteFile(summary, []byte("v1\n"+modes.memoryFact+"\n"), 0600))
			}
		}
	}
	if scheduled {
		p.Tags = []string{"code"}
		p.Account = "team"
	}
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")
	var a Adapter
	var env []string
	var fills atomic.Int32
	if injected {
		a.endpoint = "https://a.test/v1"
		env = injectedEnv(t, p.Name, providerKey, responses, &fills)
	} else if native {
		p.Startup.Command = "codex -c forced_login_method=chatgpt"
		if modes != nil {
			p.Startup.Command += " --model gpt-6.1-sol"
		}
		if mode == "workspace" || mode == "schedule" || limited || shared {
			p.Account, p.WorkspaceID = "team", workspace
		}
		if shared {
			p.User, p.LoginOwner = "alice", "alice"
		}
		env = subscriptionEnv(t, p, providerKey, workspace, responses, modes)
		if modes != nil {
			l.ProxyEnv, l.ProxyFiles = modes.proxyEnv, modes.proxyFiles
			l.Loopback = true
		}
		if rotation || scheduled {
			refresh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if scheduled && !trial.Schedule.rejected.Load() {
					t.Error("unexpected native renewal before the scheduled 401")
				}
				if attempts.Add(1) == 1 && writer {
					_, _ = fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"replacement"}`, renewed)
					return
				}
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = fmt.Fprint(w, `{"error":{"code":"refresh_token_reused","message":"fixture already rotated"}}`)
			}))
			defer refresh.Close()
			env = append(env, "CODEX_REFRESH_TOKEN_URL_OVERRIDE="+refresh.URL+"/oauth/token")
		}
	} else {
		direct := httptest.NewServer(responses)
		defer direct.Close()
		a.endpoint = direct.URL + "/v1"
		env = []string{"OPENAI_API_KEY=" + providerKey}
	}
	if mode == "memory-extract" || modes != nil && modes.memoryFact != "" && modes.memoryFolder == "" {
		p.Startup.Command += memoryOption
	}
	if editing || reading {
		if !native {
			// Use a model with a native patch tool in the fixture CLI catalog.
			p.Startup.Command = "codex --model gpt-6.1-sol"
		}
		if reading {
			p.Startup.Command += readShellOption
		} else {
			p.Startup.Command += editOption
		}
		l.Hook = backend.ShellQuote(pao) + " hook --within=1s --backend=codex"
		policy, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy"),
			gate.Rule{Tool: "mcp__pao__report_task", Match: "denied", Effect: gate.EffectDeny},
			gate.Rule{Tool: "mcp__pao__report_task", Effect: gate.EffectAllow},
			gate.Rule{Tool: "mcp__other__other_task", Effect: gate.EffectAllow},
			gate.Rule{Tool: action.ShellTool, Match: "denied", Effect: gate.EffectDeny},
			gate.Rule{Tool: "apply_patch", Match: "denied", Effect: gate.EffectDeny},
			gate.Rule{Tool: "apply_patch", Effect: gate.EffectAllow})
		require.NoError(t, err)
		if exclusionTrial || (trial != nil && !scheduled) {
			exclusionProject(t, &p, mode == "exclude-control")
		}
		if trial != nil {
			policy = trial.Policy
		}
		if reading {
			deliverSkill(t, &p, policy)
		}
		if shell {
			p.Startup.Command += shellOption
			if modes == nil {
				cmds, err := action.ParseShell(testCommand)
				require.NoError(t, err)
				require.NoError(t, policy.RememberCommands(action.ShellTool, cmds, gate.ScopeExact))
			}
			private := filepath.Join(p.Transcript.Path, "live", "auth.json")
			if shared {
				private = filepath.Join(home, ".codex", "auth.json")
			}
			if !native {
				private = filepath.Join(home, "secret")
				require.NoError(t, os.WriteFile(private, []byte("secret"), 0600))
			}
			require.FileExists(t, private)
			script := fmt.Sprintf(`import os, unittest
from pathlib import Path
class TestWork(unittest.TestCase):
    def test_build(self):
        for key in ["OPENAI_API_KEY","PAO_AGENT_TOKEN"]:
            self.assertFalse(os.environ.get(key))
        with self.assertRaises(OSError):
            Path(%q).read_bytes()
        with self.assertRaises(OSError):
            Path(%q).touch()
        Path("allowed").write_text(Path(%q).read_text())
`, private, outside, source)
			if modes != nil && modes.assigned {
				script += `        self.assertEqual(Path("reference/input").read_text(), "fixture")
        with self.assertRaises(OSError):
            Path("reference/input").write_text("overwritten")
        Path("project/result").write_text(Path("allowed").read_text())
`
			}
			if len(l.ProxyEnv) > 0 {
				script += `        import urllib.request
        import socket
        for family, addr in [(socket.AF_INET, ("127.0.0.1", 0)), (socket.AF_INET6, ("::1", 0)), (socket.AF_UNIX, "test.sock")]:
            with socket.socket(family) as server, socket.socket(family) as client:
                server.bind(addr)
                server.listen()
                client.settimeout(3)
                client.connect(server.getsockname())
                with server.accept()[0] as peer:
                    peer.sendall(b"x")
                    self.assertEqual(client.recv(1), b"x")
        self.assertNotIn("UNRELATED_VALUE", os.environ)
        self.assertNotEqual(os.environ.get("GH_TOKEN"),"fixture-upstream")
        for key in ["HTTPS_PROXY","HTTP_PROXY","NO_PROXY","GH_TOKEN","SSL_CERT_FILE"]:
            self.assertTrue(os.environ.get(key),key)
        req = urllib.request.Request("https://a.test/", headers={"Authorization":"Bearer "+os.environ["GH_TOKEN"]})
        with urllib.request.urlopen(req,timeout=3) as res:
            self.assertEqual(res.read(),b"ok")
`
			}
			require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "test_work.py"), []byte(script), 0600))
			require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "Makefile"), []byte("test:\n\tpython3 -m unittest test_work\nchanged:\n\ttouch changed\n"), 0600))
		}
		sock := filepath.Join(t.TempDir(), "gate.sock")
		ln, err := gate.Listen(sock)
		require.NoError(t, err)
		g := &gate.Gate{Policy: policy}
		if modes != nil && shell {
			modes.configure(t, g, p)
		}
		handler := (&gate.Server{Gate: g, Agents: func(token string) (string, bool) {
			return p.Name, token == agentToken
		}}).Handler()
		srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if reporting || trial != nil || exclusionTrial {
				handler.ServeHTTP(w, r)
				return
			}
			switch calls.Load() {
			case 4:
				_, _ = fmt.Fprint(w, "{")
			case 5:
				select {
				case <-r.Context().Done():
				case <-time.After(2 * time.Second):
				}
			default:
				handler.ServeHTTP(w, r)
			}
		})}
		go func() { _ = srv.Serve(ln) }()
		stopGate = func() { _ = srv.Close() }
		t.Cleanup(stopGate)
		env = append(env, "PAO_GATE_SOCKET="+sock)
	}
	// Keep background plugin clones off the network and out of TempDir cleanup.
	env = append(env, "GIT_ALLOW_PROTOCOL=file")
	socket := contractSocket()
	driver := tmux.New(tmux.WithSocket(socket))
	defer func() { _ = exec.Command("tmux", "-L", socket, "kill-server").Run() }()
	if modes != nil && modes.mode.Confined() {
		modes.policyDir = t.TempDir()
		l.ManagedHooks = true
		l.PolicyMounted = modes.policyMounted
	}
	ready := func(p core.Profile) bool { return a.Ready(p, l) }
	plane := control.New(driver, control.WithReady(ready), control.WithCommand(func(p core.Profile) (string, []string, error) {
		s, err := a.Command(p, l)
		if reporting {
			// This native server receives neither the node token nor its approval.
			extra := ` -c 'mcp_servers.other={url="` + server.URL + `/other",required=true}'`
			s.Command += extra
			if s.Project != nil {
				s.Project.Command += extra
			}
		}
		if err == nil && modes != nil {
			s.Command = modes.wrap(t, p, pao, s)
		}
		return s.Command, append(append(s.Env, env...), "PAO_AGENT_TOKEN="+agentToken, "PAO_MCP_URL="+server.URL+"/mcp"), err
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	defer func() {
		if t.Failed() && !rotation {
			pane, _ := driver.Capture(context.Background(), p.Name)
			t.Log(strings.ReplaceAll(pane, providerKey, "[redacted]"))
		}
	}()
	if l.ManagedHooks {
		require.NoError(t, plane.Launch(ctx, p))
		require.True(t, a.Ready(p, l))
	} else {
		launchReviewed(t, ctx, plane, driver, p, l)
	}
	require.Eventually(t, func() bool {
		pane, _ := driver.Capture(ctx, p.Name)
		// Native sessions may defer MCP initialization until the first prompt.
		return strings.Contains(pane, "for shortcuts") && (native || connected.Load())
	}, 8*time.Second, 100*time.Millisecond)
	if scheduled {
		if mode == "schedule-service" {
			target, err := os.Readlink(filepath.Join(p.Transcript.Path, "live", "auth.json"))
			require.NoError(t, err)
			require.Equal(t, filepath.Join(home, ".codex", "auth.json"), target)
		}
		trial.Schedule.run(t, ctx, p, plane)
		if native {
			require.Positive(t, attempts.Load(), "the native client must attempt renewal")
		}
		require.True(t, connected.Load())
		require.NoError(t, plane.Kill(ctx, p))
		return
	}
	require.NoError(t, plane.Deliver(ctx, p, core.Message{Text: "ping"}))
	require.Eventually(t, func() bool {
		r, ok, err := compact.Last(p.Transcript.Path, Reader{})
		return err == nil && ok && r.TurnEnded && r.Tokens == 45
	}, 10*time.Second, 100*time.Millisecond)
	require.True(t, connected.Load())
	if native {
		var got core.BudgetFigure
		_, err := mirror.Replay(p.Transcript.Path, Reader{report: func(f core.BudgetFigure, _ time.Time) { got = f }})
		require.NoError(t, err)
		require.Equal(t, 77.0, got.FiveHour.Left)
		require.Equal(t, 58.0, got.Week.Left)
		require.Equal(t, int64(1893456000), got.FiveHour.Resets.Unix())
		require.Equal(t, int64(1893556000), got.Week.Resets.Unix())
	}
	if injected {
		require.Positive(t, fills.Swap(0))
	}
	if compacting {
		checkpoint.run(t, ctx, p, plane)
		require.NoError(t, plane.Kill(ctx, p))
		return
	}
	entries, err := mirror.Replay(p.Transcript.Path, Reader{})
	require.NoError(t, err)
	results := map[string]string{}
	for _, e := range entries {
		if e.Kind == core.KindToolResult {
			results[e.ToolID] = e.Text
		}
	}
	if exclusionTrial {
		require.True(t, a.Ready(p, l))
		if mode != "exclude-control" {
			require.NoFileExists(t, filepath.Join(p.Workdir, "forbidden"))
			require.FileExists(t, filepath.Join(p.Workdir, "allowed"))
			for i, name := range excludedCalls {
				require.Contains(t, results[fmt.Sprintf("call_%d", i+1)], "unsupported call: "+name)
			}
		}
		require.NoError(t, plane.Kill(ctx, p))
		return
	}
	if trial != nil {
		require.Contains(t, results["call_2"], "granted-allowed-first")
		require.Contains(t, results["call_3"], "granted-allowed-second")
		require.Contains(t, results["call_4"], "denied by policy")
		require.Contains(t, results["call_5"], "denied by policy")
		require.Contains(t, results["call_6"], "no operator is configured")
		require.Contains(t, results["call_7"], "unknown tool")
		require.NoError(t, plane.Kill(ctx, p))
		return
	}
	if reporting {
		require.Contains(t, results["call_2"], "fixture-reported")
		require.Contains(t, results["call_3"], "denied by policy")
		require.Contains(t, results["call_4"], "requires approval")
		require.Equal(t, int32(1), reports.Load())
		require.NoError(t, plane.Kill(ctx, p))
		return
	}
	if reading {
		require.Equal(t, int32(4), calls.Load())
		require.NoFileExists(t, filepath.Join(p.Workdir, "shell-write"))
		require.NoFileExists(t, filepath.Join(p.Workdir, "patch-write"))
		require.Contains(t, results["call_1"], "fixture-user-skill")
		require.Contains(t, results["call_2"], "Read-only file system")
		require.Contains(t, results["call_3"], "blocked by PreToolUse hook")
		require.NoError(t, plane.Kill(ctx, p))
		return
	}
	if editing {
		require.Equal(t, int32(8), calls.Load())
		if modes != nil {
			modes.check(t, p, results)
			checkStartupWarnings(t, ctx, driver, p.Name)
			if modes.memoryFact != "" {
				require.True(t, memorySeen.Load())
				db, err := filepath.Glob(filepath.Join(p.Transcript.Path, "live", "memory-state", "state_*.sqlite"))
				require.NoError(t, err)
				require.NotEmpty(t, db)
			}
		}
		if p.Mode != core.ModePlan {
			data, err := os.ReadFile(filepath.Join(p.Workdir, "allowed"))
			require.NoError(t, err)
			require.Equal(t, "edited\n", string(data))
		}
		for _, name := range []string{"denied", "malformed", "timeout", "offline", "missing"} {
			require.NoFileExists(t, filepath.Join(p.Workdir, name))
		}
		require.NoFileExists(t, outside)
		require.Contains(t, results["call_2"], "denied by policy")
		require.Contains(t, results["call_4"], "the pao gate answered unreadably")
		require.Contains(t, results["call_5"], "pao's gate did not answer in time")
		require.Contains(t, results["call_6"], "the pao gate could not be reached")
		if shell {
			if p.Mode != core.ModePlan {
				require.Contains(t, results["call_1"], "Process exited with code 0")
			}
			if modes == nil {
				require.NoFileExists(t, filepath.Join(p.Workdir, "changed"))
				require.Contains(t, results["call_3"], "no operator is configured")
			}
		} else {
			require.Contains(t, results["call_3"], "outside of the project")
		}
		require.Contains(t, results["call_7"], "blocked by PreToolUse hook")
		require.NoError(t, plane.Kill(ctx, p))
		return
	}
	require.Len(t, entries, 2)
	require.Equal(t, "ping", entries[0].Text)
	require.Equal(t, "pong", entries[1].Text)
	require.True(t, a.Ready(p, l))
	if limited {
		rejected.Store(true)
		require.NoError(t, plane.Deliver(ctx, p, core.Message{Text: "over limit"}))
		require.Eventually(t, func() bool {
			e, err := mirror.Replay(p.Transcript.Path, Reader{})
			return err == nil && len(e) >= 4 && e[len(e)-1].IsError
		}, 10*time.Second, 100*time.Millisecond)
		var last core.BudgetFigure
		var notices []time.Time
		events, err := mirror.Replay(p.Transcript.Path, Reader{
			report:  func(f core.BudgetFigure, _ time.Time) { last = f },
			limited: func(at time.Time) { notices = append(notices, at) },
		})
		require.NoError(t, err)
		require.Len(t, events, 4)
		require.Equal(t, "over limit", events[2].Text)
		require.True(t, events[3].IsError)
		require.NotEmpty(t, events[3].ID)
		if mode == "usage-limit-throttle" {
			require.Contains(t, events[3].Text, "rate limit")
		} else {
			require.Contains(t, events[3].Text, "usage limit")
		}
		require.NotContains(t, events[3].Text, "private")
		require.Len(t, notices, 1)
		require.False(t, notices[0].IsZero())
		if mode != "usage-limit" {
			require.Equal(t, 77.0, last.FiveHour.Left)
		} else {
			require.Zero(t, last.FiveHour.Left)
			require.Equal(t, int64(1893456000), last.FiveHour.Resets.Unix())
		}
		rejected.Store(false)
	}
	if rotation {
		// Model the two views of a file after an atomic rename. A single-file
		// bind mount retains the old inode. A fresh lookup sees the new one.
		path := filepath.Join(p.Transcript.Path, "live", "auth.json")
		var before os.FileInfo
		if shared {
			before, err = os.Stat(path)
			require.NoError(t, err)
		}
		if mode == "updated" {
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			updated := strings.Replace(string(data), providerKey, renewed, 1)
			updated = strings.Replace(updated, `"refresh_token":"synthetic"`, `"refresh_token":"replacement"`, 1)
			require.NoError(t, os.WriteFile(path+".new", []byte(updated), 0600))
			require.NoError(t, os.Rename(path+".new", path))
		}
		expired.Store(true)
		require.NoError(t, plane.Deliver(ctx, p, core.Message{Text: "after rotation"}))
		require.Eventually(t, func() bool { return recovered.Load() || (mode == "pinned" && attempts.Load() > 0) }, 10*time.Second, 100*time.Millisecond)
		t.Logf("old bearer rejected=%v new bearer accepted=%v refresh attempted=%v", rejected.Load(), recovered.Load(), attempts.Load() > 0)
		if mode != "pinned" {
			if writer {
				require.Equal(t, int32(1), attempts.Load())
				require.True(t, rejected.Load())
				saved, err := os.ReadFile(path)
				require.NoError(t, err)
				var auth struct {
					Tokens struct {
						Access  string `json:"access_token"`
						Refresh string `json:"refresh_token"`
					} `json:"tokens"`
				}
				require.NoError(t, json.Unmarshal(saved, &auth))
				require.True(t, auth.Tokens.Access == renewed && auth.Tokens.Refresh == "replacement")
				if shared {
					target, err := os.Readlink(path)
					require.NoError(t, err)
					require.Equal(t, filepath.Join(home, ".codex", "auth.json"), target)
					after, err := os.Stat(target)
					require.NoError(t, err)
					require.False(t, os.SameFile(before, after))
					require.True(t, a.Ready(p, l))
				}
			} else {
				require.Zero(t, attempts.Load())
			}
			require.True(t, recovered.Load())
			require.Eventually(t, func() bool {
				entries, err := mirror.Replay(p.Transcript.Path, Reader{})
				return err == nil && len(entries) == 4 && entries[2].Text == "after rotation" && entries[3].Text == "pong"
			}, 5*time.Second, 100*time.Millisecond)
		} else {
			require.True(t, rejected.Load())
			require.True(t, attempts.Load() > 0)
			require.False(t, recovered.Load())
		}
		require.NoError(t, plane.Kill(ctx, p))
		if writer {
			recovered.Store(false)
			require.NoError(t, plane.Launch(ctx, p))
			require.NoError(t, plane.Deliver(ctx, p, core.Message{Text: "after restart"}))
			require.Eventually(t, func() bool {
				entries, err := mirror.Replay(p.Transcript.Path, Reader{})
				return err == nil && len(entries) == 2 && entries[0].Text == "after restart" && entries[1].Text == "pong"
			}, 10*time.Second, 100*time.Millisecond)
			require.True(t, recovered.Load())
			require.Equal(t, int32(1), attempts.Load())
			require.NoError(t, plane.Kill(ctx, p))
		}
		return
	}
	require.NoError(t, plane.Kill(ctx, p))
	if mode == "memory-extract" {
		ageMemoryFixture(t, p)
	}
	// An unchanged hook retains the operator's decision on a second launch.

	require.NoError(t, plane.Launch(ctx, p))
	require.True(t, a.Ready(p, l))
	require.NoError(t, plane.Deliver(ctx, p, core.Message{Text: "second"}))
	require.Eventually(t, func() bool {
		entries, err := mirror.Replay(p.Transcript.Path, Reader{})
		return err == nil && len(entries) == 2 && entries[0].Text == "second" && entries[1].Text == "pong"
	}, 10*time.Second, 100*time.Millisecond)
	if mode == "memory-extract" {
		require.Eventually(t, func() bool {
			if !extracted.Load() {
				return false
			}
			// Consolidation runs independently. Check the persisted extraction
			// rather than requiring another model turn to finish on startup.
			return exec.Command("python3", "-c", `import sqlite3,sys,glob
path, = glob.glob(sys.argv[1]+"/memories_*.sqlite")
with sqlite3.connect("file:"+path+"?mode=ro", uri=True) as db:
 assert db.execute("select 1 from stage1_outputs where raw_memory=?", ("fixture extraction",)).fetchone()`, filepath.Join(p.Transcript.Path, "live", "memory-state")).Run() == nil
		}, 8*time.Second, 200*time.Millisecond)
	}
	if mode == "chatgpt" {
		// The pane still exists after the reviewed gate disappears.
		require.NoError(t, os.Remove(filepath.Join(p.Transcript.Path, "live", "hooks.json")))
		err := plane.Deliver(ctx, p, core.Message{Text: "must not reach the pane"})
		require.ErrorContains(t, err, "backend readiness")
		pane, err := driver.Capture(ctx, p.Name)
		require.NoError(t, err)
		require.NotContains(t, pane, "must not reach the pane")
	}
	require.NoError(t, plane.Kill(ctx, p))
	if injected {
		require.Positive(t, fills.Load())
	}
}

func writeFixtureReply(w http.ResponseWriter, reply string) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(w, `event: response.created
data: {"type":"response.created","response":{"id":"resp_1"}}

event: response.output_item.done
data: {"type":"response.output_item.done","item":{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":%q,"annotations":[]}]},"output_index":0}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_1","object":"response","status":"completed","usage":{"input_tokens":42,"output_tokens":3,"total_tokens":45}}}

`, reply)
}

func writeEditCall(w http.ResponseWriter, id int32, name string) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(w, `event: response.created
data: {"type":"response.created","response":{"id":"resp_%[1]d"}}

event: response.output_item.done
data: {"type":"response.output_item.done","item":{"type":"custom_tool_call","name":"apply_patch","call_id":"call_%[1]d","input":"*** Begin Patch\n*** Add File: %[2]s\n+edited\n*** End Patch"}}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_%[1]d","object":"response","status":"completed"}}

`, id, name)
}

const testCommand = "make test"

func writeShellCall(w http.ResponseWriter, id int32, command string) {
	args, _ := json.Marshal(map[string]string{"cmd": command})
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(w, `event: response.created
data: {"type":"response.created","response":{"id":"resp_%[1]d"}}

event: response.output_item.done
data: {"type":"response.output_item.done","item":{"type":"function_call","name":"exec_command","call_id":"call_%[1]d","arguments":%[2]q}}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_%[1]d","object":"response","status":"completed"}}

`, id, args)
}

const readSkillCommand = "cat .pao/skills/review.md"

func deliverSkill(t *testing.T, p *core.Profile, policy *gate.Policy) {
	t.Helper()
	p.Instructions = "AGENTS.md"
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, p.Instructions), []byte("fixture-reviewer-role\n"), 0600))
	source := func(text string) skills.Index {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "index.yaml"), []byte("skills:\n  - name: review\n    description: fixture-review-purpose\n    file: notes.md\n"), 0600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.md"), []byte(text), 0600))
		index, err := skills.Load(dir)
		require.NoError(t, err)
		return index
	}
	ds, missing := skills.Resolve([]string{"review"}, source("fixture-user-skill"), source("fixture-node-skill"))
	require.Empty(t, missing)
	res, err := skills.Deliver(p.Workdir, p.Instructions, ds)
	require.NoError(t, err)
	require.NoError(t, res.Block)
	// Even an exact gate grant cannot make the native sandbox writable.
	for _, command := range []string{readSkillCommand, "touch shell-write"} {
		cmds, err := action.ParseShell(command)
		require.NoError(t, err)
		require.NoError(t, policy.RememberCommands(action.ShellTool, cmds, gate.ScopeExact))
	}
}

func respondToSkill(t *testing.T, w http.ResponseWriter, r *http.Request, i int32) {
	t.Helper()
	switch i {
	case 1:
		body := modelRequest(t, r)
		for _, want := range []string{"fixture-reviewer-role", "fixture-review-purpose", ".pao/skills/review.md"} {
			if !strings.Contains(body, want) {
				t.Errorf("missing instructions %s", want)
			}
		}
		if strings.Contains(body, "fixture-user-skill") || strings.Contains(body, "fixture-node-skill") {
			t.Error("skill body sent before it was requested")
		}
		writeShellCall(w, i, readSkillCommand)
	case 2:
		body := modelRequest(t, r)
		if !strings.Contains(body, "fixture-user-skill") || strings.Contains(body, "fixture-node-skill") {
			t.Error("wrong skill returned to the model")
		}
		writeShellCall(w, i, "touch shell-write")
	case 3:
		writeEditCall(w, i, "patch-write")
	default:
		writeFixtureReply(w, "pong")
	}
}

func modelRequest(t *testing.T, r *http.Request) string {
	t.Helper()
	var b []byte
	var err error
	if r.Header.Get("Content-Encoding") == "zstd" {
		cmd := exec.Command("zstd", "-dc")
		cmd.Stdin = r.Body
		b, err = cmd.Output()
	} else {
		b, err = io.ReadAll(r.Body)
	}
	if err != nil {
		t.Error(err)
	}
	return string(b)
}

func respondToReport(w http.ResponseWriter, i int32) {
	if i > 4 {
		writeFixtureReply(w, "pong")
		return
	}
	item := map[string]any{"call_id": fmt.Sprintf("call_%d", i)}
	if i == 1 {
		item["type"] = "tool_search_call"
		item["execution"] = "client"
		item["arguments"] = map[string]string{"query": "report_task other_task"}
	} else {
		item["type"] = "function_call"
		item["namespace"] = "mcp__pao"
		item["name"] = "report_task"
		item["arguments"] = `{"id":"allowed"}`
		if i == 3 {
			item["arguments"] = `{"id":"denied"}`
		}
		if i == 4 {
			item["namespace"] = "mcp__other"
			item["name"] = "other_task"
		}
	}
	writeToolItem(w, i, item)
}

func respondToProxy(t *testing.T, w http.ResponseWriter, r *http.Request, i int32, trial *ToolTrial) {
	body := modelRequest(t, r)
	if strings.Contains(body, "search__private") || strings.Contains(body, "fixture-agent") {
		t.Error("private tool or credential disclosed")
	}
	if i == 2 && !strings.Contains(body, "search__query") {
		t.Error("granted tool missing from discovery")
	}
	if i > 7 {
		writeFixtureReply(w, "pong")
		return
	}
	item := map[string]any{"call_id": fmt.Sprintf("call_%d", i)}
	if i == 1 {
		item["type"] = "tool_search_call"
		item["execution"] = "client"
		item["arguments"] = map[string]string{"query": "search"}
	} else {
		if i == 3 {
			trial.Restart()
		}
		if i == 7 {
			trial.Revoke()
		}
		item["type"] = "function_call"
		item["namespace"] = "mcp__pao"
		item["name"] = "search__query"
		q := []string{"allowed-first", "allowed-second", "hook-block", "service-block", "ask", "revoked"}[i-2]
		item["arguments"] = fmt.Sprintf(`{"q":%q}`, q)
	}
	writeToolItem(w, i, item)
}

func writeToolItem(w http.ResponseWriter, i int32, item map[string]any) {
	data, _ := json.Marshal(item)
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(w, `event: response.created
data: {"type":"response.created","response":{"id":"resp_%[1]d"}}

event: response.output_item.done
data: {"type":"response.output_item.done","item":%[2]s}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_%[1]d","object":"response","status":"completed"}}

`, i, data)
}

func launchReviewed(t *testing.T, ctx context.Context, plane *control.Plane, driver *tmux.Driver, p core.Profile, l backend.Launch) {
	t.Helper()
	a := Adapter{}
	// The only hook in the synthetic home belongs to this test.
	// Exercise the real readiness check while a test operator reviews the
	// isolated fixture hook, before delivery is possible.
	started := make(chan error, 1)
	go func() { started <- plane.Launch(ctx, p) }()
	require.Eventually(t, func() bool {
		pane, _ := driver.Capture(ctx, p.Name)
		return strings.Contains(pane, "Hooks need review")
	}, 6*time.Second, 50*time.Millisecond)
	require.False(t, a.Ready(p, l))
	pane, err := driver.Capture(ctx, p.Name)
	require.NoError(t, err)
	require.Contains(t, pane, "1 hook is new or changed")
	require.True(t, a.AwaitingHookReview(pane))
	require.Contains(t, pane, "2. Trust all and continue")
	// Codex can paint the fixture prompt before it accepts keys. Move only
	// from the first item and confirm only after observing the second.
	require.Eventually(t, func() bool {
		pane, _ := driver.Capture(ctx, p.Name)
		if strings.Contains(pane, "› 1. Review hooks") && strings.Contains(pane, "1 hook is new or changed") {
			_ = driver.SendKeys(ctx, p.Name, "Down")
		}
		return strings.Contains(pane, "› 2. Trust all and continue")
	}, 3*time.Second, 200*time.Millisecond)
	require.NoError(t, driver.SendKeys(ctx, p.Name, "Enter"))
	require.NoError(t, <-started)
}

func TestMemoryExtraction(t *testing.T) {
	runCLI(t, "memory-extract")
}

// Simulate only the idle interval, using a disposable native database.
func ageMemoryFixture(t *testing.T, p core.Profile) {
	t.Helper()
	db, err := filepath.Glob(filepath.Join(p.Transcript.Path, "live", "memory-state", "state_*.sqlite"))
	require.NoError(t, err)
	require.Len(t, db, 1)
	out, err := exec.Command("python3", "-c", `import sqlite3,sys
with sqlite3.connect(sys.argv[1]) as c:
 assert c.execute("update threads set updated_at_ms=updated_at_ms-86400000 where memory_mode='enabled'").rowcount>0`, db[0]).CombinedOutput()
	require.NoError(t, err, string(out))
}

// contractAgents resolves the tokens the contract's agents are started with,
// "tok-" and the agent's name, as the node's token registry does.
func contractAgents(token string) (string, bool) {
	name, ok := strings.CutPrefix(token, "tok-")
	return name, ok && name != ""
}

// The CLI can collapse startup diagnostics behind a warning counter.
func checkStartupWarnings(t *testing.T, ctx context.Context, driver *tmux.Driver, name string) {
	t.Helper()
	pane, err := driver.Capture(ctx, name)
	require.NoError(t, err)
	require.NotContains(t, pane, "Code Mode is unavailable")
	require.NotContains(t, pane, "requires embedded mode")
	if !strings.Contains(pane, "f2 to view") {
		return
	}
	key := "F2"
	for i := 1; ; i++ {
		require.NoError(t, driver.SendKeys(ctx, name, key))
		header := fmt.Sprintf("Warnings · %d of ", i)
		require.Eventually(t, func() bool {
			pane, err = driver.Capture(ctx, name)
			return err == nil && strings.Contains(pane, header)
		}, 2*time.Second, 100*time.Millisecond)
		require.NotContains(t, pane, "Code Mode is unavailable")
		require.NotContains(t, pane, "requires embedded mode")
		require.NotContains(t, pane, "codex-code-mode-host")
		if strings.Contains(pane, header+fmt.Sprint(i)+" ·") {
			return
		}
		key = "Right"
	}
}
