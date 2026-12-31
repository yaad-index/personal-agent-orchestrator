package daemon

import (
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodelog"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// Only the CLI is simulated. Every codex agent signs in with its owner's
// shared ChatGPT login (ADR-0146), linked into its private home. The fixture
// checks that link and the pinned workspace, and emits the wire format of a
// completed reply. The gate is the managed policy the sandbox mounts, so the
// agents run confined. The opt-in CLI contract separately checks real rollouts.
const rolloutCLI = `#!/bin/sh
set -eu
cd "$CODEX_HOME"
test -L auth.json
test "$(cat auth.json)" = shared-login
test -z "${OPENAI_API_KEY:-}"
workspace=$(sed -n 's/^forced_chatgpt_workspace_id = "\(.*\)"$/\1/p' config.toml)
test -n "$workspace"
case "$*" in *"forced_chatgpt_workspace_id=$workspace"*) ;; *) exit 1 ;; esac
case "$*" in *"login status") exit 0 ;; esac
case "$PAO_AGENT:$*" in
  east:*features.view_image=false*) ;;
  east:*|west:*features.view_image=false*) exit 1 ;;
esac
test -s hooks.json
grep -Fq "projects.\"$OLDPWD\"" config.toml
mkdir -p sessions
id=$(printf "00000000-0000-7000-8000-%012d" "$$")
rollout=sessions/rollout-$id.jsonl
printf '{"type":"session_meta","payload":{"id":"%s","cwd":"%s","source":"cli"}}\n' "$id" "$OLDPWD" > "$rollout"
echo 'READY>'
n=0
while IFS= read -r line; do
  n=$((n+1))
  printf '{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"%s","content":[{"text":"echo: %s"}]}}}\n' "$n" "$line" >> "$rollout"
done
`

// chatWorkspace is a synthetic ChatGPT workspace id.
const chatWorkspace = "11111111-1111-4111-8111-111111111111"

// configureRollout lays out p as a codex agent in its own workdir under
// home, with the transcript directory codex requires.
func configureRollout(t *testing.T, home string, p *core.Profile) {
	p.Backend = "codex"
	p.Workdir = filepath.Join(home, p.Name)
	require.NoError(t, os.Mkdir(p.Workdir, 0700))
	p.Inherit = []string{"instructions", "mcp", "skills", "settings"}
	p.Startup.Command = "codex"
	p.Transcript.Format = p.Backend
	p.Transcript.Path = builtin.Table().TranscriptDirs()[p.Backend](home, *p)
}

// chatAgent makes p a codex agent as every one now is (ADR-0146): alice's,
// on her shared ChatGPT login (share_login) under an account named for the
// agent, pinned to p.WorkspaceID or chatWorkspace, and the shared login is
// seeded in home. Given a node's orchestrator, the account is added to it
// and p works in the workdir pao gives the agent it launched.
func chatAgent(t *testing.T, home string, o *config.Orchestrator, p *core.Profile) {
	t.Helper()
	if o == nil {
		configureRollout(t, home, p)
	} else {
		p.Backend = "codex"
		p.Workdir = filepath.Join(o.StateDir, "temp", p.Name)
		require.NoError(t, os.MkdirAll(p.Workdir, 0700))
		p.Inherit = []string{"instructions", "mcp", "skills", "settings"}
		p.Transcript.Format = p.Backend
		p.Transcript.Path = builtin.Table().TranscriptDirs()[p.Backend](home, *p)
	}
	if p.WorkspaceID == "" {
		p.WorkspaceID = chatWorkspace
	}
	if o != nil {
		unmetered := false
		o.Accounts = append(o.Accounts, config.Account{Name: p.Name, WorkspaceID: p.WorkspaceID, LoginOwner: "alice", Metered: &unmetered})
	}
	p.Startup.Command = "codex -c forced_login_method=chatgpt"
	p.ProvisionedLogin, p.User, p.LoginOwner, p.Account = true, "alice", "alice", p.Name
	seedSharedLogin(t, home, "shared-login")
}

// recordAgents records cfg's agents as launched, as the harness does, but
// with the shared login each was launched on, which pao checks again before
// it takes one back. It hands the profiles back for the test to use.
func recordAgents(t *testing.T, cfg *testConfig) []core.Profile {
	t.Helper()
	book := map[string]temp.Record{}
	for _, p := range cfg.Profiles {
		require.NoError(t, os.MkdirAll(filepath.Join(cfg.Orchestrator.StateDir, "temp", p.Name), 0o700))
		template := p.TemplateName
		if template == "" {
			template = "writer"
		}
		book[p.Name] = temp.Record{LoginOwner: p.LoginOwner, WorkspaceID: p.WorkspaceID, Profile: p, Info: registry.TempInfo{
			Created: time.Now(), Channel: "local", Profile: template, Launcher: "operator",
		}}
	}
	data, err := json.Marshal(book)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.StateDir, "temps.json"), data, 0o600))
	ps := cfg.Profiles
	cfg.Profiles = nil
	return ps
}

// seedSharedLogin writes the service user's native Codex login, which
// share_login links into each agent's home.
func seedSharedLogin(t *testing.T, home, content string) string {
	t.Helper()
	dir := filepath.Join(home, ".codex")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "auth.json"), []byte(content), 0600))
	return dir
}

// confineCodex is the option that runs a node's agents confined: a codex
// agent's gate is the policy the sandbox mounts, so it is never ready outside.
func confineCodex(t *testing.T) func(*Options) {
	t.Helper()
	confine, ok := confining(t)
	if !ok {
		t.Skip("codex agents run confined, which requires user namespaces")
	}
	return confine
}

// Add a profile fixture here for each runtime. All sessions share a node,
// including a second rollout writer to catch cross-session selection.
func TestRuntimeConformance(t *testing.T) {
	workspaces := map[string]string{
		"alpha": "11111111-1111-4111-8111-111111111111",
		"beta":  "22222222-2222-4222-8222-222222222222",
	}
	fixtures := map[string]func(*testing.T, string, *config.Orchestrator, *core.Profile){
		"fake": func(_ *testing.T, _ string, _ *config.Orchestrator, p *core.Profile) {
			p.Backend = "fake"
			for _, c := range backend.Categories {
				p.Inherit = append(p.Inherit, string(c))
			}
		},
		"legacy": func(*testing.T, string, *config.Orchestrator, *core.Profile) {}, // unchanged Claude profile
		"east":   chatAgent,
		"west":   chatAgent,
	}
	// Two more codex agents on the same shared login, each pinned to its
	// own workspace.
	for name, id := range workspaces {
		fixtures[name] = func(t *testing.T, home string, o *config.Orchestrator, p *core.Profile) {
			p.WorkspaceID = id
			chatAgent(t, home, o, p)
		}
	}
	agents := map[string]string{}
	for name := range fixtures {
		agents[name] = ""
	}
	confine := confineCodex(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	key := rand.Text()
	t.Setenv("OPENAI_API_KEY", key)
	logs := &lockedBuffer{}
	old := slog.Default()
	logDir := t.TempDir()
	slog.SetDefault(nodelog.New(logDir, logs))
	t.Cleanup(func() { slog.SetDefault(old) })
	writeCodexFixture(t, home, rolloutCLI)
	secret := rand.Text()
	path := filepath.Join(home, "source")
	require.NoError(t, os.WriteFile(path, []byte(secret), 0600))
	n := startNodeWith(t, agents, func(_, _ string, cfg *testConfig) {
		cfg.Orchestrator.ProfileDefaults.Tools.Disable = &[]string{"view_image"}
		cfg.Orchestrator.Secrets = []config.Secret{{Name: "private", File: path, Tags: []string{"east"}}}
		for i := range cfg.Profiles {
			p := &cfg.Profiles[i]
			p.Tags = append(p.Tags, p.Name)
			p.Startup.ReadyTimeout = 3 * time.Second
			fixtures[p.Name](t, home, &cfg.Orchestrator, p)
			if p.Name != "east" {
				p.Tools.Disable = &[]string{}
			}
		}
		recordAgents(t, cfg)
	}, confine)
	ctx := t.Context()
	exchange := func(round string) {
		t.Helper()
		expected := map[string]string{}
		for name := range fixtures {
			text := round + " " + name
			rep, err := n.client.Post(ctx, "human", text, "name", name)
			require.NoError(t, err)
			require.Len(t, rep.Results, 1)
			require.Empty(t, rep.Results[0].Error)
			expected[name] = "echo: [human]: " + text
		}
		for len(expected) > 0 {
			msg := n.next(t)
			// An agent launched onto a chat announces its restart there.
			if msg.Sender == "pao" && strings.HasPrefix(msg.Text, "Agent restarted with a fresh session.") {
				continue
			}
			require.Contains(t, expected, msg.Sender)
			require.Equal(t, expected[msg.Sender], msg.Text)
			delete(expected, msg.Sender)
		}
	}
	exchange("first")
	// An operator leaves a different pane active in both a subscription
	// session and a legacy session. After adoption only the original agent
	// can produce the expected transcript reply.
	for _, name := range []string{"alpha", "legacy"} {
		require.NoError(t, exec.CommandContext(ctx, "tmux", "-L", n.sock, "split-window", "-t", "=pao-"+name+":", "cat").Run())
	}
	pids, tokens := map[string]string{}, map[string]string{}
	for name := range fixtures {
		pids[name] = panePID(t, n, name)
		tok := agentToken(t, n, name)
		for _, other := range tokens {
			require.False(t, tok == other, "agents share a token")
		}
		tokens[name] = tok
		file := filepath.Join(n.stateDir, "run-secrets", name, "private")
		if name == "east" {
			data, err := os.ReadFile(file)
			require.NoError(t, err)
			require.True(t, string(data) == secret)
		} else {
			require.NoFileExists(t, file)
		}
	}
	n.restartInPlace(t)
	for name := range fixtures {
		require.Equal(t, pids[name], panePID(t, n, name))
		require.Equal(t, http.StatusOK, mcpStatus(t, n.url, tokens[name]))
	}
	exchange("adopted")
	for name := range fixtures {
		require.NoError(t, n.client.AgentAction(ctx, name, "restart"))
		require.NotEqual(t, pids[name], panePID(t, n, name))
		require.Equal(t, http.StatusUnauthorized, mcpStatus(t, n.url, tokens[name]))
	}
	exchange("restarted")
	sensitive := []string{secret, key}
	for name := range fixtures {
		sensitive = append(sensitive, tokens[name], agentToken(t, n, name))
		require.NoError(t, n.client.AgentAction(ctx, name, "stop"))
		require.False(t, tmuxHasSession(t, n, name))
	}
	n.stop(t)
	disk, err := os.ReadFile(filepath.Join(logDir, "node.log"))
	require.NoError(t, err)
	for _, value := range sensitive {
		require.False(t, strings.Contains(logs.String(), value), "credential on stderr")
		require.False(t, strings.Contains(string(disk), value), "credential in node log")
	}
}

func TestAdoptionRejectsReplacedGate(t *testing.T) {
	confine := confineCodex(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	writeCodexFixture(t, home, rolloutCLI)
	var p core.Profile
	n := startNodeWith(t, map[string]string{"research": ""}, func(_, _ string, cfg *testConfig) {
		chatAgent(t, home, &cfg.Orchestrator, &cfg.Profiles[0])
		p = recordAgents(t, cfg)[0]
	}, confine)
	ctx := t.Context()
	require.NoError(t, n.client.AgentAction(ctx, "research", "start"))
	pid := panePID(t, n, "research")
	token := agentToken(t, n, "research")
	hooks := filepath.Join(p.Transcript.Path, "live", "hooks.json")
	original, err := os.ReadFile(hooks)
	require.NoError(t, err)
	n.stop(t)
	require.NoError(t, os.WriteFile(hooks, []byte(`{"hooks":{}}`), 0600))
	n.runAt(t, strings.TrimPrefix(n.url, "http://"))
	require.Equal(t, pid, panePID(t, n, "research"))
	require.Equal(t, http.StatusUnauthorized, mcpStatus(t, n.url, token))
	rep, err := n.client.Post(ctx, "human", "blocked", "name", "research")
	require.NoError(t, err)
	require.Len(t, rep.Results, 1)
	require.NotEmpty(t, rep.Results[0].Error)
	require.NoError(t, n.client.AgentAction(ctx, "research", "restart"))
	restored, err := os.ReadFile(hooks)
	require.NoError(t, err)
	require.Equal(t, original, restored)
	require.NotEqual(t, pid, panePID(t, n, "research"))
}

// A launched agent whose tools.disable names a tool its runtime does not
// have is refused before any session starts: pao does not take it back at
// start, and says why.
func TestRuntimeConformanceRejectsUnsupportedTools(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	logs := &lockedBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	n := startNodeWith(t, map[string]string{"blocked": ""}, func(_, _ string, cfg *testConfig) {
		chatAgent(t, home, &cfg.Orchestrator, &cfg.Profiles[0])
		cfg.Orchestrator.ProfileDefaults.Tools.Disable = &[]string{"Bash"}
		recordAgents(t, cfg)
	})
	require.Contains(t, logs.String(), `tools.disable names \"Bash\"`)
	require.Error(t, n.client.AgentAction(t.Context(), "blocked", "start"))
	require.False(t, tmuxHasSession(t, n, "blocked"))
}

func TestFailedTurnReachesAgentStderr(t *testing.T) {
	confine := confineCodex(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	cli := strings.Replace(rolloutCLI, "  n=$((n+1))", `  n=$((n+1))
  if [ "$n" = 1 ]; then
    echo '{"type":"event_msg","payload":{"type":"task_complete","turn_id":"t1","last_agent_message":null,"error":{"message":"private diagnostic","codex_error_info":"unauthorized"}}}' >> "$rollout"
    continue
  fi`, 1)
	writeCodexFixture(t, home, cli)
	n := startNodeWith(t, map[string]string{"research": ""}, func(_, _ string, cfg *testConfig) {
		chatAgent(t, home, &cfg.Orchestrator, &cfg.Profiles[0])
		recordAgents(t, cfg)
	}, confine)
	post := func(text string) {
		rep, err := n.client.Post(t.Context(), "human", text, "name", "research")
		require.NoError(t, err)
		require.Empty(t, rep.Results[0].Error)
	}
	post("first")
	m := n.next(t)
	require.Equal(t, "pao", m.Sender)
	require.Equal(t, string(core.MessageSystemEvent), m.Kind)
	require.Contains(t, m.Text, "research")
	require.Contains(t, m.Text, "authorization failed")
	require.NotContains(t, m.Text, "private")
	post("second")
	require.Equal(t, "echo: [human]: second", n.next(t).Text)
}

func TestSubscriptionLoginFailureReachesOperator(t *testing.T) {
	confine := confineCodex(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeCodexFixture(t, home, "#!/bin/sh\necho private-diagnostic >&2\nexit 7\n")
	// The shared login is there but signed out: the native status check
	// fails, and the operator is told where to sign in again.
	var dir string
	n := startNodeWith(t, map[string]string{"research": ""}, func(_, _ string, cfg *testConfig) {
		chatAgent(t, home, &cfg.Orchestrator, &cfg.Profiles[0])
		dir = seedSharedLogin(t, home, "{}")
		recordAgents(t, cfg)
	}, confine, func(o *Options) { o.DispatchEvery = 100 * time.Millisecond })
	err := n.client.AgentAction(t.Context(), "research", "start")
	require.ErrorContains(t, err, "ChatGPT login")
	require.ErrorContains(t, err, dir)
	require.ErrorContains(t, err, "login --device-auth")
	require.NotContains(t, err.Error(), "private-diagnostic")
	node, err := n.client.Node(t.Context())
	require.NoError(t, err)
	require.Len(t, node.Agents, 1)
	require.Contains(t, node.Agents[0].LoginIssue, "login --device-auth")
	require.NotContains(t, node.Agents[0].LoginIssue, "private-diagnostic")
	require.False(t, tmuxHasSession(t, n, "research"))
	checkNotice := func() {
		t.Helper()
		m := n.next(t)
		require.Equal(t, "pao", m.Sender)
		require.Equal(t, string(core.MessageSystemEvent), m.Kind)
		require.Contains(t, m.Text, "research")
		require.Contains(t, m.Text, "stopped")
		require.Contains(t, m.Text, "Sign-in help")
		require.NotContains(t, m.Text, "private-diagnostic")
		require.NotContains(t, m.Text, dir)
		require.NotContains(t, m.Text, "CODEX_HOME")
	}
	checkNotice()

	// Repeated attempts must not flood the operator. A successful
	// launch makes the next failure worth reporting again.
	require.ErrorContains(t, n.client.AgentAction(t.Context(), "research", "start"), "ChatGPT login")
	writeCodexFixture(t, home, rolloutCLI)
	seedSharedLogin(t, home, "shared-login")
	require.NoError(t, n.client.AgentAction(t.Context(), "research", "start"))
	require.NoError(t, n.client.AgentAction(t.Context(), "research", "stop"))
	select {
	case m := <-n.events:
		t.Fatalf("unexpected repeated notice: %s", m.Text)
	case <-time.After(150 * time.Millisecond):
	}

	// No pane is created when the login is missing. A delivery that
	// triggers startup still needs to reach the operator separately.
	require.NoError(t, os.Remove(filepath.Join(dir, "auth.json")))
	_, err = n.client.SetTrigger(t.Context(), manualTrigger("check", "team"))
	require.NoError(t, err)
	_, err = n.client.FireTrigger(t.Context(), "check", trigger.FireInput{})
	require.NoError(t, err)
	checkNotice()
	require.False(t, tmuxHasSession(t, n, "research"))
}

func TestReportedTurnFailureAfterAdoption(t *testing.T) {
	checkReportedFailure(t, false)
}

func TestReportedTurnFailureDuringDowntime(t *testing.T) {
	checkReportedFailure(t, true)
}

func checkReportedFailure(t *testing.T, offline bool) {
	t.Helper()
	confine := confineCodex(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	writeCodexFixture(t, home, rolloutCLI)
	var p core.Profile
	n := startNodeWith(t, map[string]string{"research": ""}, func(_, _ string, cfg *testConfig) {
		chatAgent(t, home, &cfg.Orchestrator, &cfg.Profiles[0])
		p = recordAgents(t, cfg)[0]
	}, confine)
	ctx := t.Context()
	require.NoError(t, n.client.AgentAction(ctx, "research", "start"))
	files, err := filepath.Glob(filepath.Join(p.Transcript.Path, "live", "sessions", "rollout-*.jsonl"))
	require.NoError(t, err)
	require.Len(t, files, 1)
	thread := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(files[0]), "rollout-"), ".jsonl")
	const turn = "00000000-0000-7000-8000-000000000123"
	const id = "t-20261220-123456-a45678"
	store := &task.Store{Root: filepath.Join(n.stateDir, "tasks")}
	now := time.Now().UTC()
	require.NoError(t, store.Put(task.FolderOpen, task.Task{ID: id, Title: "test", Description: "check", Done: "checked", Owner: "person:" + p.User, Grantor: "operator", Tags: []string{"team"}, Assignee: p.Name, Status: task.Assigned, Created: now, Updated: now}))
	cs := mcpSession(t, n, agentToken(t, n, p.Name))
	result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "report_task", Arguments: map[string]string{"id": id, "status": "running"}, Meta: mcp.Meta{"x-codex-turn-metadata": map[string]string{"thread_id": thread, "turn_id": turn}}})
	require.NoError(t, err)
	require.False(t, result.IsError)
	before, _, err := store.Get(id)
	require.NoError(t, err)
	require.NotEmpty(t, before.ReportTurn)
	pid := panePID(t, n, p.Name)
	if offline {
		n.stop(t)
	} else {
		n.restartInPlace(t)
		require.Equal(t, pid, panePID(t, n, p.Name))
	}
	f, err := os.OpenFile(files[0], os.O_APPEND|os.O_WRONLY, 0600)
	require.NoError(t, err)
	_, err = f.WriteString(`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"` + turn + `","error":{"message":"private diagnostic"}}}` + "\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())
	if offline {
		n.runAt(t, strings.TrimPrefix(n.url, "http://"))
		require.Equal(t, pid, panePID(t, n, p.Name))
	}
	require.Eventually(t, func() bool {
		got, _, err := store.Get(id)
		return err == nil && got.Status == task.Running && got.Interrupted && len(got.Log) == len(before.Log)+1 && strings.Contains(got.Log[len(before.Log)].Text, "ended in error")
	}, 5*time.Second, 50*time.Millisecond)
}

func TestAmbiguousRolloutBlocksDeliveryAndAdoption(t *testing.T) {
	confine := confineCodex(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	writeCodexFixture(t, home, rolloutCLI)
	var p core.Profile
	n := startNodeWith(t, map[string]string{"research": ""}, func(_, _ string, cfg *testConfig) {
		chatAgent(t, home, &cfg.Orchestrator, &cfg.Profiles[0])
		p = recordAgents(t, cfg)[0]
	}, confine)
	ctx := t.Context()
	require.NoError(t, n.client.AgentAction(ctx, "research", "start"))
	pid := panePID(t, n, "research")
	token := agentToken(t, n, "research")
	const id = "00000000-0000-7000-8000-000000000000"
	extra := filepath.Join(p.Transcript.Path, "live", "sessions", "rollout-"+id+".jsonl")
	meta := `{"type":"session_meta","payload":{"id":"` + id + `","cwd":"` + p.Workdir + `","source":"cli"}}` + "\n"
	require.NoError(t, os.WriteFile(extra, []byte(meta), 0600))
	rep, err := n.client.Post(ctx, "human", "blocked", "name", "research")
	require.NoError(t, err)
	require.Len(t, rep.Results, 1)
	require.Contains(t, rep.Results[0].Error, "readiness")
	n.restartInPlace(t)
	require.Equal(t, pid, panePID(t, n, "research"))
	require.Equal(t, http.StatusUnauthorized, mcpStatus(t, n.url, token))
	require.NoError(t, n.client.AgentAction(ctx, "research", "restart"))
	require.NotEqual(t, pid, panePID(t, n, "research"))
	require.NoFileExists(t, extra)
	require.Contains(t, n.next(t).Text, "Agent restarted with a fresh session.")
	rep, err = n.client.Post(ctx, "human", "fresh", "name", "research")
	require.NoError(t, err)
	require.Len(t, rep.Results, 1)
	require.Empty(t, rep.Results[0].Error)
	require.Equal(t, "echo: [human]: fresh", n.next(t).Text)
}

type taskSelection struct {
	core.TranscriptReader
	file string
}

func (r *taskSelection) LocateTranscript(string) (string, error) {
	if r.file == "" {
		return "", os.ErrNotExist
	}
	return r.file, nil
}

// A valid private rollout can coexist with the selected launch. The
// terminal event belongs only to the selection, even with the same turn ID.
func TestReportedTurnUsesSelectedSession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	p := core.Profile{Name: "worker"}
	chatAgent(t, home, nil, &p)
	const old = "00000000-0000-7000-8000-000000000001"
	const active = "00000000-0000-7000-8000-000000000002"
	const turn = "00000000-0000-7000-8000-000000000003"
	sessions := filepath.Join(p.Transcript.Path, "live", "sessions")
	require.NoError(t, os.MkdirAll(sessions, 0700))
	write := func(dir, thread string) string {
		file := filepath.Join(dir, "rollout-"+thread+".jsonl")
		meta := `{"type":"session_meta","payload":{"id":"` + thread + `","cwd":"` + p.Workdir + `","source":"cli"}}` + "\n"
		require.NoError(t, os.WriteFile(file, []byte(meta), 0600))
		return file
	}
	oldFile := write(sessions, old)
	file := write(t.TempDir(), active)
	rd := &taskSelection{TranscriptReader: compiledBackends().formats[p.Transcript.Format], file: file}
	store := &task.Store{Root: t.TempDir()}
	f := followers{tasks: &task.Service{Store: store}}
	key := func(thread string) string {
		return builtin.Table().ReportTurn(p, map[string]any{"x-codex-turn-metadata": map[string]any{"thread_id": thread, "turn_id": turn}})
	}
	ids := []string{"t-20261220-123456-a45678", "t-20261220-123456-a45679"}
	for i, thread := range []string{old, active} {
		require.NoError(t, store.Put(task.FolderOpen, task.Task{ID: ids[i], Title: "verify", Description: "check", Done: "checked", Owner: "operator", Tags: []string{"team"}, Created: time.Now().UTC(), Updated: time.Now().UTC(), Status: task.Running, Assignee: p.Name, ReportTurn: key(thread)}))
	}
	line := []byte(`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"` + turn + `","error":{"message":"private"}}}`)
	live := rd
	entries, err := live.Parse(line)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.NotEqual(t, key(old), key(active))
	require.Equal(t, key(old), builtin.Table().FailedTurn(p, compiledBackends().formats[p.Transcript.Format], oldFile, entries[0]))
	require.Equal(t, key(active), builtin.Table().FailedTurn(p, live, file, entries[0]))
	// Simulate a launch change between parsing the old batch and handling it.
	require.Empty(t, builtin.Table().FailedTurn(p, live, oldFile, entries[0]))
	f.reportHistory(p, live, oldFile, nil)(entries[0])
	history := f.reportHistory(p, live, file, nil)
	require.NotNil(t, history)
	rd.file = ""
	require.Empty(t, builtin.Table().FailedTurn(p, live, file, entries[0]))
	history(entries[0])
	for _, id := range ids {
		got, _, err := store.Get(id)
		require.NoError(t, err)
		require.Empty(t, got.Log)
	}
	rd.file = file
	history(entries[0])
	history(entries[0])
	for i, id := range ids {
		got, _, err := store.Get(id)
		require.NoError(t, err)
		require.Len(t, got.Log, i)
		if i == 1 {
			require.Contains(t, got.Log[0].Text, "ended in error")
			require.NotContains(t, got.Log[0].Text, "private")
		}
	}
}

func writeCodexFixture(t *testing.T, dir, cli string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "codex"), []byte(cli), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "codex-code-mode-host"), []byte("#!/bin/sh\nexit 1\n"), 0700))
}
