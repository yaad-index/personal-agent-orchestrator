package daemon

import (
	"crypto/rand"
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
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// Only the CLI is simulated. The fixture writes the reviewed-hook marker
// in the disposable home and emits the wire format of a completed reply.
// The opt-in CLI contract separately checks native review and real rollouts.
const rolloutCLI = `#!/bin/sh
set -eu
cd "$CODEX_HOME"
if [ -f auth.json ]; then
  read -r agent workspace < auth.json
  test "$agent" = "$PAO_AGENT"
  test -z "${OPENAI_API_KEY:-}"
  case "$*" in *"forced_chatgpt_workspace_id=$workspace"*) ;; *) exit 1 ;; esac
  case "$*" in *"login status") exit 0 ;; esac
  grep -Fq "forced_chatgpt_workspace_id = \"$workspace\"" config.toml
fi
case "$PAO_AGENT:$*" in
  east:*features.view_image=false*) ;;
  east:*|west:*features.view_image=false*) exit 1 ;;
esac
test -s hooks.json
grep -Fq "projects.\"$OLDPWD\"" config.toml
if ! grep -q trusted_hash config.toml; then
  printf '\n[hooks.state."%s/hooks.json:pre_tool_use:0:0"]\ntrusted_hash = "sha256:%064d"\n' "$CODEX_HOME" 0 >> config.toml
fi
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

func configureRollout(t *testing.T, home string, p *core.Profile) {
	p.Backend = "codex"
	p.Workdir = filepath.Join(home, p.Name)
	require.NoError(t, os.Mkdir(p.Workdir, 0700))
	p.Inherit = []string{"instructions", "mcp", "skills", "settings"}
	p.Startup.Command = "codex"
	p.Transcript.Format = p.Backend
	p.Transcript.Path = builtin.Table().TranscriptDirs()[p.Backend](home, *p)
}

// Add a profile fixture here for each runtime. All sessions share a node,
// including a second rollout writer to catch cross-session selection.
func TestRuntimeConformance(t *testing.T) {
	workspaces := map[string]string{
		"alpha": "11111111-1111-4111-8111-111111111111",
		"beta":  "22222222-2222-4222-8222-222222222222",
	}
	fixtures := map[string]func(*testing.T, string, *core.Profile){
		"fake": func(_ *testing.T, _ string, p *core.Profile) {
			p.Backend = "fake"
			for _, c := range backend.Categories {
				p.Inherit = append(p.Inherit, string(c))
			}
		},
		"legacy": func(*testing.T, string, *core.Profile) {}, // unchanged Claude profile
		"east":   configureRollout,
		"west":   configureRollout,
	}
	for name, id := range workspaces {
		fixtures[name] = func(t *testing.T, home string, p *core.Profile) {
			configureRollout(t, home, p)
			p.Startup.Command = "codex -c forced_login_method=chatgpt"
			p.Account, p.WorkspaceID = name, id
			dir := filepath.Join(p.Transcript.Path, "live")
			require.NoError(t, os.MkdirAll(dir, 0700))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "auth.json"), []byte(name+" "+id+"\n"), 0600))
		}
	}
	agents := map[string]string{}
	for name := range fixtures {
		agents[name] = ""
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	key := rand.Text()
	t.Setenv("OPENAI_API_KEY", key)
	logs := &lockedBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	writeCodexFixture(t, home, rolloutCLI)
	secret := rand.Text()
	path := filepath.Join(home, "source")
	require.NoError(t, os.WriteFile(path, []byte(secret), 0600))
	n := startNodeWith(t, agents, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.ProfileDefaults.Tools.Disable = &[]string{"view_image"}
		unmetered := false
		for name, id := range workspaces {
			cfg.Orchestrator.Accounts = append(cfg.Orchestrator.Accounts, config.Account{Name: name, WorkspaceID: id, Metered: &unmetered})
		}
		cfg.Orchestrator.Secrets = []config.Secret{{Name: "private", File: path, Tags: []string{"east"}}}
		for i := range cfg.Profiles {
			p := &cfg.Profiles[i]
			p.Tags = append(p.Tags, p.Name)
			p.Startup.ReadyTimeout = 3 * time.Second
			fixtures[p.Name](t, home, p)
			if p.Name != "east" {
				p.Tools.Disable = &[]string{}
			}
		}
	})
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
	for _, value := range sensitive {
		require.False(t, strings.Contains(logs.String(), value), "credential in node log")
	}
}

func TestAdoptionRejectsReplacedGate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	t.Setenv("OPENAI_API_KEY", "synthetic")
	writeCodexFixture(t, home, rolloutCLI)
	n := startNodeWith(t, map[string]string{"research": ""}, func(_, _ string, cfg *config.Config) {
		configureRollout(t, home, &cfg.Profiles[0])
	})
	ctx := t.Context()
	require.NoError(t, n.client.AgentAction(ctx, "research", "start"))
	pid := panePID(t, n, "research")
	token := agentToken(t, n, "research")
	hooks := filepath.Join(n.cfg.Profiles[0].Transcript.Path, "live", "hooks.json")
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

func TestRuntimeConformanceRejectsUnsupportedTools(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	n := startNodeWith(t, map[string]string{"blocked": ""}, func(_, _ string, cfg *config.Config) {
		configureRollout(t, home, &cfg.Profiles[0])
		cfg.Orchestrator.ProfileDefaults.Tools.Disable = &[]string{"Bash"}
	})
	err := n.client.AgentAction(t.Context(), "blocked", "start")
	require.ErrorContains(t, err, "tools.disable")
	require.False(t, tmuxHasSession(t, n, "blocked"))
}

func TestFailedTurnReachesAgentStderr(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	t.Setenv("OPENAI_API_KEY", "synthetic")
	cli := strings.Replace(rolloutCLI, "  n=$((n+1))", `  n=$((n+1))
  if [ "$n" = 1 ]; then
    echo '{"type":"event_msg","payload":{"type":"task_complete","turn_id":"t1","last_agent_message":null,"error":{"message":"private diagnostic","codex_error_info":"unauthorized"}}}' >> "$rollout"
    continue
  fi`, 1)
	writeCodexFixture(t, home, cli)
	n := startNodeWith(t, map[string]string{"research": ""}, func(_, _ string, cfg *config.Config) {
		configureRollout(t, home, &cfg.Profiles[0])
	})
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
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeCodexFixture(t, home, "#!/bin/sh\necho private-diagnostic >&2\nexit 7\n")
	var dir string
	n := startNodeWith(t, map[string]string{"research": ""}, func(_, _ string, cfg *config.Config) {
		p := &cfg.Profiles[0]
		configureRollout(t, home, p)
		p.Startup.Command = "codex -c forced_login_method=chatgpt"
		p.Account, p.WorkspaceID = "personal", "11111111-1111-4111-8111-111111111111"
		metered := false
		cfg.Orchestrator.Accounts = []config.Account{{Name: p.Account, WorkspaceID: p.WorkspaceID, Metered: &metered}}
		dir = filepath.Join(p.Transcript.Path, "live")
		require.NoError(t, os.MkdirAll(dir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "auth.json"), []byte("{}"), 0600))
	}, func(o *Options) { o.DispatchEvery = 100 * time.Millisecond })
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
	require.NoError(t, os.WriteFile(filepath.Join(dir, "auth.json"), []byte("research "+n.cfg.Profiles[0].WorkspaceID+"\n"), 0600))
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

func TestAssignedHomeLaunch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("OPENAI_API_KEY", rand.Text())
	writeCodexFixture(t, home, rolloutCLI)
	var dir string
	n := startNodeWith(t, map[string]string{"research": ""}, func(_, _ string, cfg *config.Config) {
		template := core.Profile{Backend: "codex", Inherit: []string{"instructions", "mcp", "settings", "skills"},
			Startup:    core.Startup{Command: "codex --sandbox workspace-write", ReadyPattern: "READY>", ReadyTimeout: 3 * time.Second},
			Transcript: core.Transcript{Format: "codex"}}
		p, err := config.ParseAgent([]byte("name: research\nuser: alice\nprofile: cx\ntags: [team, alice]\n"), config.Templates{"cx": template}, cfg.Orchestrator)
		require.NoError(t, err)
		dir = p.Workdir
		require.NoDirExists(t, dir)
		cfg.Profiles[0] = p
	})
	ctx := t.Context()
	a, ok := nodeAgent(t, n, "research")
	require.True(t, ok)
	require.Equal(t, dir, a.Workdir)
	require.NoDirExists(t, dir)
	require.NoError(t, n.client.AgentAction(ctx, "research", "start"))
	require.DirExists(t, dir)
	marker := filepath.Join(dir, "project.txt")
	require.NoError(t, os.WriteFile(marker, []byte("kept"), 0600))
	n.restartInPlace(t)
	a, ok = nodeAgent(t, n, "research")
	require.True(t, ok)
	require.Equal(t, dir, a.Workdir)
	require.NoError(t, n.client.AgentAction(ctx, "research", "restart"))
	data, err := os.ReadFile(marker)
	require.NoError(t, err)
	require.Equal(t, "kept", string(data))
	rep, err := n.client.Post(ctx, "human", "ping", "name", "research")
	require.NoError(t, err)
	require.Empty(t, rep.Results[0].Error)
	require.Equal(t, "echo: [human]: ping", n.next(t).Text)
	require.NoError(t, n.client.AgentAction(ctx, "research", "stop"))
}

func TestAssignedHomeMounts(t *testing.T) {
	confine, ok := confining(t)
	if !ok {
		t.Skip("requires user namespaces")
	}
	home, project, bin := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("OPENAI_API_KEY", "synthetic")
	probe := `test "$(ls -d "$HOME"/.pao.codex/*/live)" = "$CODEX_HOME"
grep -Fq "url = \"$PAO_MCP_URL\"" .codex/config.toml
grep -Fq 'bearer_token_env_var = "PAO_AGENT_TOKEN"' .codex/config.toml
if grep -Fq "$PAO_AGENT_TOKEN" .codex/config.toml; then exit 1; fi
test ! -w .codex/config.toml
case "$*" in *mcp_servers.*) exit 1 ;; esac
test "$(ls -d ../*)" = "../${PWD##*/}"
echo "$PWD" > "mounted/$PAO_AGENT"
`
	cli := strings.Replace(rolloutCLI, `cd "$CODEX_HOME"`, probe+`cd "$CODEX_HOME"`, 1)
	writeCodexFixture(t, bin, cli)
	dirs := map[string]string{}
	n := startNodeWith(t, map[string]string{"north": "", "south": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Tags = map[string]config.Bundle{"team": {Mounts: []config.TagMount{{Folder: project, Mode: config.MountReadWrite, At: "mounted", Concurrent: true}}}}
		template := core.Profile{Backend: "codex", Inherit: []string{"instructions", "mcp", "settings", "skills"},
			Startup:    core.Startup{Command: "codex --sandbox workspace-write --enable shell_tool", ReadyPattern: "READY>", ReadyTimeout: 4 * time.Second},
			Transcript: core.Transcript{Format: "codex"}}
		for i, agent := range cfg.Profiles {
			p, err := config.ParseAgent([]byte("name: "+agent.Name+"\nuser: alice\nprofile: cx\ntags: [team, alice]\nmode: auto\n"), config.Templates{"cx": template}, cfg.Orchestrator)
			require.NoError(t, err)
			dirs[p.Name] = p.Workdir
			cfg.Profiles[i] = p
		}
	}, confine)
	require.NotEqual(t, dirs["north"], dirs["south"])
	for name, dir := range dirs {
		require.NoError(t, n.client.AgentAction(t.Context(), name, "start"))
		got, err := os.ReadFile(filepath.Join(project, name))
		require.NoError(t, err)
		require.Equal(t, dir+"\n", string(got))
		require.NoFileExists(t, filepath.Join(dir, "mounted", name))
		require.NoFileExists(t, filepath.Join(dir, ".codex", "config.toml"))
	}
	for name := range dirs {
		require.NoError(t, n.client.AgentAction(t.Context(), name, "stop"))
	}
}

func TestReportedTurnFailureAfterAdoption(t *testing.T) {
	checkReportedFailure(t, false)
}

func TestReportedTurnFailureDuringDowntime(t *testing.T) {
	checkReportedFailure(t, true)
}

func checkReportedFailure(t *testing.T, offline bool) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	t.Setenv("OPENAI_API_KEY", "synthetic")
	writeCodexFixture(t, home, rolloutCLI)
	n := startNodeWith(t, map[string]string{"research": ""}, func(_, _ string, cfg *config.Config) {
		configureRollout(t, home, &cfg.Profiles[0])
	})
	ctx := t.Context()
	require.NoError(t, n.client.AgentAction(ctx, "research", "start"))
	p := n.cfg.Profiles[0]
	files, err := filepath.Glob(filepath.Join(p.Transcript.Path, "live", "sessions", "rollout-*.jsonl"))
	require.NoError(t, err)
	require.Len(t, files, 1)
	thread := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(files[0]), "rollout-"), ".jsonl")
	const turn = "00000000-0000-7000-8000-000000000123"
	const id = "t-20261220-123456-a45678"
	store := &task.Store{Root: filepath.Join(n.stateDir, "tasks")}
	now := time.Now().UTC()
	require.NoError(t, store.Put(task.FolderOpen, task.Task{ID: id, Title: "test", Description: "check", Done: "checked", Owner: "operator", Tags: []string{"team"}, Assignee: p.Name, Status: task.Assigned, Created: now, Updated: now}))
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
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	t.Setenv("OPENAI_API_KEY", "synthetic")
	writeCodexFixture(t, home, rolloutCLI)
	n := startNodeWith(t, map[string]string{"research": ""}, func(_, _ string, cfg *config.Config) {
		configureRollout(t, home, &cfg.Profiles[0])
	})
	ctx := t.Context()
	require.NoError(t, n.client.AgentAction(ctx, "research", "start"))
	pid := panePID(t, n, "research")
	token := agentToken(t, n, "research")
	p := n.cfg.Profiles[0]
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
	p := core.Profile{Name: "worker"}
	configureRollout(t, t.TempDir(), &p)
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

func TestWithdrawSharedLoginBeforeAdoption(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeCodexFixture(t, home, rolloutCLI)
	n := startNodeWith(t, map[string]string{"research": ""}, func(_, _ string, cfg *config.Config) {
		p := &cfg.Profiles[0]
		configureRollout(t, home, p)
		p.Startup.Command = "codex -c forced_login_method=chatgpt"
		p.Account, p.WorkspaceID, p.LoginOwner = "personal", "11111111-1111-4111-8111-111111111111", "alice"
		metered := false
		cfg.Orchestrator.Accounts = []config.Account{{Name: p.Account, WorkspaceID: p.WorkspaceID, LoginOwner: p.LoginOwner, Metered: &metered}}
		dir := filepath.Join(home, ".codex")
		require.NoError(t, os.MkdirAll(dir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "auth.json"), []byte("research "+p.WorkspaceID+"\n"), 0600))
	})
	ctx := t.Context()
	require.NoError(t, n.client.AgentAction(ctx, "research", "start"))
	pid := panePID(t, n, "research")
	n.stop(t)
	n.runAt(t, strings.TrimPrefix(n.url, "http://"))
	require.Equal(t, pid, panePID(t, n, "research"))
	token := agentToken(t, n, "research")
	n.stop(t)
	store := &task.Store{Root: filepath.Join(n.stateDir, "tasks")}
	now := time.Now().UTC()
	for i, status := range []task.Status{task.Assigned, task.Running} {
		id := []string{"t-20261220-123456-a45678", "t-20261220-123456-b45678"}[i]
		require.NoError(t, store.Put(task.FolderOpen, task.Task{ID: id, Title: "test", Description: "check", Done: "checked", Owner: "operator", Tags: []string{"team"}, Assignee: "research", Status: status, Created: now, Updated: now}))
	}
	n.cfg.Profiles[0].LoginOwner = ""
	n.runAt(t, strings.TrimPrefix(n.url, "http://"))
	require.False(t, tmuxHasSession(t, n, "research"))
	require.Equal(t, http.StatusUnauthorized, mcpStatus(t, n.url, token))
	all, err := store.In(task.FolderOpen)
	require.NoError(t, err)
	require.Len(t, all, 2)
	for _, entry := range all {
		require.Equal(t, task.Paused, entry.Task.Status)
		require.Empty(t, entry.Task.Assignee)
		require.Contains(t, entry.Task.Log[len(entry.Task.Log)-1].Text, "shared login withdrawn")
	}
	require.FileExists(t, filepath.Join(home, ".codex", "auth.json"))
	require.Error(t, n.client.AgentAction(ctx, "research", "start"))
	require.False(t, tmuxHasSession(t, n, "research"))
}

func TestWithdrawSharedLoginOnProfileSave(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeCodexFixture(t, home, rolloutCLI)
	n := startNodeWith(t, nil, func(dir, _ string, cfg *config.Config) {
		o := &cfg.Orchestrator
		o.ProfilesDir = filepath.Join(dir, "profiles")
		o.AgentsDir = filepath.Join(dir, "agents")
		require.NoError(t, os.MkdirAll(o.ProfilesDir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(o.ProfilesDir, "chat.yaml"), []byte(`backend: codex
account: work
inherit: [instructions, mcp, skills, settings]
startup:
  command: codex -c forced_login_method=chatgpt
  ready_pattern: READY>
  ready_timeout: 3s
transcript:
  format: codex
`), 0600))
		metered := false
		const workspace = "11111111-1111-4111-8111-111111111111"
		o.Accounts = []config.Account{{Name: "work", WorkspaceID: workspace, LoginOwner: "alice", Metered: &metered}}
		login := filepath.Join(home, ".codex")
		require.NoError(t, os.MkdirAll(login, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(login, "auth.json"), []byte("research "+workspace+"\n"), 0600))
	})
	ctx := t.Context()
	const text = "name: research\nprofile: chat\nuser: alice\ntags: [team, alice]\n"
	_, err := n.client.CreateProfile(ctx, text+"share_login: true\n")
	require.NoError(t, err)
	require.NoError(t, n.client.AgentAction(ctx, "research", "start"))
	require.True(t, tmuxHasSession(t, n, "research"))
	saved, err := n.client.SaveProfile(ctx, "research.yaml", text)
	require.NoError(t, err)
	require.False(t, saved.Running)
	require.Contains(t, n.next(t).Text, "Shared login withdrawn for research")
	require.False(t, tmuxHasSession(t, n, "research"))
	require.Error(t, n.client.AgentAction(ctx, "research", "start"))
}

func writeCodexFixture(t *testing.T, dir, cli string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "codex"), []byte(cli), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "codex-code-mode-host"), []byte("#!/bin/sh\nexit 1\n"), 0700))
}

// A saved profile takes effect during restart, after the old session stops.
// Exercise the actual namespace and writer claim, not just the registry view.
func TestRestartAppliesSavedMountTags(t *testing.T) {
	confine, ok := confining(t)
	if !ok {
		t.Skip("requires user namespaces")
	}
	home, project, bin := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("OPENAI_API_KEY", "synthetic")
	require.NoError(t, os.WriteFile(filepath.Join(project, "marker"), nil, 0600))
	probe := `if test -f mounted/marker; then
  echo "$PAO_AGENT" >> mounted/visits
fi
`
	writeCodexFixture(t, bin, strings.Replace(rolloutCLI, `cd "$CODEX_HOME"`, probe+`cd "$CODEX_HOME"`, 1))
	n := startNodeWith(t, map[string]string{"seed": ""}, func(dir, _ string, cfg *config.Config) {
		o := &cfg.Orchestrator
		o.ProfilesDir = filepath.Join(dir, "profiles")
		o.AgentsDir = filepath.Join(dir, "agents")
		require.NoError(t, os.MkdirAll(o.ProfilesDir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(o.ProfilesDir, "cx.yaml"), []byte(`backend: codex
inherit: [instructions, mcp, settings, skills]
startup:
  command: codex --sandbox workspace-write --enable shell_tool
  ready_pattern: READY>
  ready_timeout: 4s
transcript:
  format: codex
`), 0600))
		o.Tags = map[string]config.Bundle{"home-rw": {Mounts: []config.TagMount{{Folder: project, Mode: config.MountReadWrite, At: "mounted"}}}}
	}, confine)
	ctx := t.Context()
	plain := "name: north\nuser: alice\nprofile: cx\ntags: [team, alice]\nmode: auto\n"
	tagged := strings.Replace(plain, "[team, alice]", "[team, alice, home-rw]", 1)
	_, err := n.client.CreateProfile(ctx, plain)
	require.NoError(t, err)
	require.NoError(t, n.client.AgentAction(ctx, "north", "start"))
	visits := filepath.Join(project, "visits")
	require.NoFileExists(t, visits)
	_, err = n.client.SaveProfile(ctx, "north.yaml", tagged)
	require.NoError(t, err)
	require.NoError(t, n.client.AgentAction(ctx, "north", "restart"))
	got, err := os.ReadFile(visits)
	require.NoError(t, err)
	require.Equal(t, "north\n", string(got))
	_, err = n.client.SaveProfile(ctx, "north.yaml", plain)
	require.NoError(t, err)
	require.NoError(t, n.client.AgentAction(ctx, "north", "restart"))
	_, err = n.client.CreateProfile(ctx, strings.Replace(tagged, "north", "south", 1))
	require.NoError(t, err)
	require.NoError(t, n.client.AgentAction(ctx, "south", "start"))
	got, err = os.ReadFile(visits)
	require.NoError(t, err)
	require.Equal(t, "north\nsouth\n", string(got))
}
