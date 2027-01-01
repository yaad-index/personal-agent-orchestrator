package codex

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/compact"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
)

// testWorkspace is a synthetic ChatGPT workspace id.
const testWorkspace = "11111111-1111-4111-8111-111111111111"

// fixture is a codex agent as every agent now is: started from a profile on
// the shared ChatGPT login of its owner, with pao's MCP project. The login
// itself is a synthetic file in the given home.
func fixture(t *testing.T, home string) (core.Profile, backend.Launch) {
	t.Helper()
	t.Setenv("HOME", home)
	login := filepath.Join(home, ".codex")
	require.NoError(t, os.MkdirAll(login, 0700))
	if _, err := os.Lstat(filepath.Join(login, "auth.json")); os.IsNotExist(err) {
		require.NoError(t, os.WriteFile(filepath.Join(login, "auth.json"), []byte("synthetic-login"), 0600))
	}
	wd := t.TempDir()
	p := core.Profile{Name: "probe", Backend: Name, Workdir: wd, Inherit: []string{"mcp", "skills", "instructions", "settings"},
		ProvisionedLogin: true, User: "alice", LoginOwner: "alice", Account: "work", WorkspaceID: testWorkspace,
		Startup:    core.Startup{Command: "codex" + chatLogin + " --model gpt-5.4", ReadyPattern: "for shortcuts", ReadyTimeout: 8 * time.Second},
		Transcript: core.Transcript{Format: Name, Path: Adapter{}.TranscriptDir(home, core.Profile{Workdir: wd})}}
	return p, backend.Launch{Home: home, MCPServer: "pao", MCPURL: "http://127.0.0.1:7433/mcp", Hook: "false", HookTimeout: 10 * time.Second}
}

// mountPolicy marks the gate's managed policy for p as mounted, as the
// egress plane does for a running agent; a launch with a different gate then
// is not ready until its own policy is.
func mountPolicy(t *testing.T, p core.Profile, l *backend.Launch) {
	t.Helper()
	policy, err := managedPolicy(p, *l)
	require.NoError(t, err)
	l.PolicyMounted = func(want backend.SystemPolicy) bool {
		return want.Path == policy.Path && string(want.Data) == string(policy.Data)
	}
}

// fakeCodex puts a codex on PATH whose login status succeeds, so a launch
// command runs past the login check.
func fakeCodex(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0700))
	return bin
}

func TestTerminalTurnError(t *testing.T) {
	for _, code := range []string{`"unauthorized"`, `{"http_connection_failed":{"http_status_code":500}}`, `null`} {
		line := []byte(`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn","last_agent_message":"private reply","error":{"message":"private diagnostic","codex_error_info":` + code + `}}}`)
		entries, err := (Reader{}).Parse(line)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		e := entries[0]
		require.Equal(t, core.KindOther, e.Kind)
		require.True(t, e.IsError)
		require.Equal(t, "turn", e.ID)
		require.Empty(t, e.Role)
		require.NotContains(t, e.Text, "private")
		require.Equal(t, code == `"unauthorized"`, strings.Contains(e.Text, "authorization failed"))
		reading, ok := (Reader{}).Read(line)
		require.True(t, ok)
		require.True(t, reading.TurnEnded)
	}
	for _, line := range []string{
		`{"type":"event_msg","payload":{"type":"task_complete","error":null}}`,
		`{"type":"event_msg","payload":{"type":"task_complete","error":"private provider text"}}`,
		`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"done"}}`,
		`{"type":"event_msg","payload":{"type":"error","error":{"message":"transient"}}}`,
		`{"type":"response_item","payload":{"type":"task_complete","error":{"message":"noise"}}}`,
	} {
		got, err := (Reader{}).Parse([]byte(line))
		require.NoError(t, err)
		require.Empty(t, got)
	}
}

func TestAdapter(t *testing.T) {
	a := Adapter{}
	table := backend.Table{Name: a}
	p, l := fixture(t, t.TempDir())
	t.Setenv("OPENAI_API_KEY", "test-provider-secret")
	t.Setenv(backend.EnvAgentToken, "test-agent-secret")
	s, err := table.Command(p, l)
	require.NoError(t, err)
	home := strings.TrimPrefix(s.Env[0], "CODEX_HOME=")
	for _, file := range []string{"config.toml", "hooks.json"} {
		data, err := os.ReadFile(filepath.Join(home, file))
		require.NoError(t, err)
		for _, secret := range []string{"test-provider-secret", "test-agent-secret"} {
			require.NotContains(t, string(data)+s.Command+strings.Join(s.Env, " "), secret)
		}
	}
	require.Contains(t, s.Command, "--model gpt-5.4")
	require.Contains(t, s.Command, backend.EnvAgentToken)
	require.NotContains(t, s.Command, "approval_mode")
	for _, cmd := range []string{"codex resume --last", "codex -m --help", "codex -c x=1", "codex; true", "codex exec"} {
		q := p
		q.Startup.Command = cmd
		require.Error(t, table.Check(q))
	}
	noMCP := l
	noMCP.MCPURL = ""
	_, err = a.Command(p, noMCP)
	require.ErrorContains(t, err, "confined MCP project", "every agent needs pao's MCP project")
	q := p
	q.Name = "other"
	_, err = table.Command(q, l)
	require.Error(t, err)
	q = p
	q.Inherit = nil
	require.Error(t, table.Check(q))
}

const (
	firstThread  = "00000000-0000-7000-8000-000000000001"
	secondThread = "00000000-0000-7000-8000-000000000002"
	childThread  = "00000000-0000-7000-8000-000000000003"
)

func rolloutMeta(id, wd, source string) string {
	return fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q,"source":%s}}`+"\n", id, wd, source)
}

func TestBoundRollout(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	a := Adapter{}
	s, err := a.Command(p, l)
	require.NoError(t, err)
	dir := p.Transcript.Path
	rd := Reader{}
	_, err = rd.LocateTranscript(dir)
	require.ErrorIs(t, err, os.ErrNotExist)
	root := filepath.Join(strings.TrimPrefix(s.Env[0], "CODEX_HOME="), "sessions", "2026", "12", "21")
	require.NoError(t, os.MkdirAll(root, 0700))
	file := filepath.Join(root, "rollout-"+firstThread+".jsonl")
	const lines = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"text":"private context"}]}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"text":"ping"}]}}}
{"type":"response_item","payload":{"type":"tool_search_call","call_id":"search","execution":"client","arguments":{"query":"report_task"}}}
{"type":"response_item","payload":{"type":"tool_search_output","call_id":"search","tools":[{"type":"namespace","name":"mcp__pao"}]}}
{"type":"response_item","payload":{"type":"function_call","namespace":"mcp__pao","name":"report_task","call_id":"c","arguments":"{\"status\":\"done\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"c","output":[{"type":"input_image","image_url":"private"},{"type":"input_text","text":"ok"}]}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"text":"pong"}]}}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"text":"pong"}]}}
{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":999},"last_token_usage":{"total_tokens":45}}}}
{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"pong"}}
`
	require.NoError(t, os.WriteFile(file, []byte(rolloutMeta(firstThread, p.Workdir, `"cli"`)+lines), 0600))
	var gauge compact.Gauge
	tapped := compact.Tap(rd, rd, func(r core.ContextReading) { gauge.Record(p.Name, 100, r) })
	entries, err := mirror.Replay(dir, tapped)
	require.NoError(t, err)
	require.Len(t, entries, 4)
	require.Equal(t, "ping", entries[0].Text)
	require.Equal(t, core.KindToolCall, entries[1].Kind)
	require.Equal(t, "report_task", entries[1].Tool)
	require.JSONEq(t, `{"status":"done"}`, entries[1].Text)
	require.Equal(t, entries[1].ToolID, entries[2].ToolID)
	require.Equal(t, "ok", entries[2].Text)
	require.Equal(t, "pong", entries[3].Text)
	last, ok, err := compact.Last(dir, rd)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, core.ContextReading{Tokens: 45, TurnEnded: true}, last)
	usage, ok := gauge.Latest(p.Name)
	require.True(t, ok)
	require.Equal(t, last, usage.ContextReading)
	_, err = tapped.Parse([]byte(`{"type":"compacted"}`))
	require.NoError(t, err)
	usage, _ = gauge.Latest(p.Name)
	require.True(t, usage.Compacted)
	require.Zero(t, usage.Tokens)
	require.NoError(t, os.WriteFile(filepath.Join(root, "rollout-"+secondThread+".jsonl"), []byte(rolloutMeta(secondThread, p.Workdir, `"cli"`)+lines), 0600))
	_, err = mirror.Replay(dir, rd)
	require.ErrorContains(t, err, "ambiguous")
	_, err = a.Command(p, l)
	require.NoError(t, err)
	_, err = rd.LocateTranscript(dir)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestHook(t *testing.T) {
	a := Adapter{}
	require.JSONEq(t, `{}`, string(a.HookReply(true, "ok")))
	call, err := a.ParseHook(strings.NewReader(`{"hook_event_name":"PreToolUse","tool_name":"mcp__pao__list","tool_input":{}}`))
	require.NoError(t, err)
	require.Equal(t, "mcp__pao__list", call.Tool)
	for _, bad := range []string{"{", `{"hook_event_name":"PreToolUse","tool_name":"apply_patch","tool_input":{}}`, `{"tool_name":"Bash","tool_input":{}}`} {
		_, err = a.ParseHook(strings.NewReader(bad))
		require.Error(t, err)
	}
	require.JSONEq(t, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"no"}}`, string(a.HookReply(false, "no")))
}

func TestWorkspaceEditOptIn(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	a := Adapter{}
	table := backend.Table{Name: a}
	for _, suffix := range []string{" --sandbox danger-full-access", editOption + editOption, editOption + " -c features.hooks=false", " --ask-for-approval never"} {
		q := p
		q.Startup.Command += suffix
		require.Error(t, table.Check(q))
	}
	readonly := p
	p.Startup.Command += editOption
	s, err := table.Command(p, l)
	require.NoError(t, err)
	require.Contains(t, s.Command, "--sandbox workspace-write ")
	require.Contains(t, s.Command, "--ask-for-approval never")
	require.Contains(t, s.Command, `default_tools_approval_mode=\"approve\"`)
	cmd := exec.Command("sh", "-c", s.Command)
	cmd.Env = []string{"PATH=" + fakeCodex(t) + ":/usr/bin:/bin", "CODEX_HOME=" + t.TempDir(), "PAO_MCP_URL=http://localhost"}
	output, err := cmd.CombinedOutput()
	require.Error(t, err)
	require.Contains(t, string(output), "missing agent token")
	require.Contains(t, s.Command, "features.hooks=true")
	require.Contains(t, s.Command, "features.shell_tool=false")
	require.Contains(t, s.Command, "sandbox_workspace_write.writable_roots=[]")
	require.Contains(t, s.Command, "sandbox_workspace_write.exclude_slash_tmp=true")
	require.Contains(t, s.Command, "sandbox_workspace_write.exclude_tmpdir_env_var=true")
	home := filepath.Join(p.Transcript.Path, "live")
	path := filepath.Join(home, "config.toml")
	config, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(config), `sandbox_mode = "workspace-write"`)
	require.Contains(t, string(config), `approval_policy = "never"`)
	hooks, err := os.ReadFile(filepath.Join(home, "hooks.json"))
	require.NoError(t, err)
	require.Contains(t, string(hooks), editHookEnv+"=1 false || exit 2")
	require.False(t, a.Ready(p, l), "not ready until its gate's policy is mounted")
	mountPolicy(t, p, &l)
	require.True(t, a.Ready(p, l))
	require.False(t, a.Ready(readonly, l))
	_, err = table.Command(readonly, l)
	require.NoError(t, err)
	require.False(t, a.Ready(readonly, l), "changing write access needs the new gate's policy")
	config, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(config), `sandbox_mode = "read-only"`)
	mountPolicy(t, readonly, &l)
	require.True(t, a.Ready(readonly, l))
	require.False(t, a.Ready(p, l))
}

func TestPatchHook(t *testing.T) {
	const input = `{"command":"*** Begin Patch\n*** Add File: a\n+one\n*** Add File: b\n+two\n*** End Patch"}`
	const prefix = `{"hook_event_name":"PreToolUse","tool_name":"apply_patch","tool_input":`
	a := Adapter{}
	t.Setenv(editHookEnv, "")
	_, err := a.ParseHook(strings.NewReader(prefix + input + "}"))
	require.Error(t, err)
	t.Setenv(editHookEnv, "1")
	call, err := a.ParseHook(strings.NewReader(prefix + input + "}"))
	require.NoError(t, err)
	require.Equal(t, "apply_patch", call.Tool)
	require.JSONEq(t, input, string(call.Input))
	for _, data := range []string{`{}`, `{"command":true}`, `{"command":"echo hello"}`, `{"command":"*** Begin Patch\ntruncated"}`} {
		_, err = a.ParseHook(strings.NewReader(prefix + data + "}"))
		require.Error(t, err)
	}
}

func TestWorkspaceShellOptIn(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	a := Adapter{}
	table := backend.Table{Name: a}
	for _, suffix := range []string{shellOption, readShellOption + editOption, readShellOption + " -c features.hooks=false", editOption + shellOption + shellOption, editOption + shellOption + " -c allow_login_shell=true"} {
		q := p
		q.Startup.Command += suffix
		require.Error(t, table.Check(q))
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	exe := filepath.Join(bin, "codex")
	require.NoError(t, os.WriteFile(exe, nil, 0700))
	read := p
	read.Startup.Command += readShellOption
	p.Startup.Command += editOption
	edit := p
	p.Startup.Command += shellOption
	unsafe := p
	unsafe.Workdir = l.Home
	unsafe.Transcript.Path = a.TranscriptDir(l.Home, unsafe)
	_, err := a.Command(unsafe, l)
	require.ErrorContains(t, err, "overlaps the service login directory")
	unsafe.Workdir = filepath.Join(l.Home, ".pao.codex")
	require.NoError(t, os.MkdirAll(unsafe.Workdir, 0700))
	unsafe.Transcript.Path = a.TranscriptDir(l.Home, unsafe)
	_, err = a.Command(unsafe, l)
	require.ErrorContains(t, err, "dedicated")
	start, err := table.Command(p, l)
	require.NoError(t, err)
	require.NotContains(t, start.Command, "--sandbox")
	for _, flag := range []string{"--no-daemon", "default_permissions=pao", "features.shell_tool=true", "features.hooks=true", "features.unified_exec_tty=false", "shell_environment_policy.inherit=core", "features.shell_snapshot=false", "features.shell_snapshot_v2=false", "allow_login_shell=false"} {
		require.Contains(t, start.Command, flag)
	}
	home := filepath.Join(p.Transcript.Path, "live")
	path := filepath.Join(home, "config.toml")
	cfg, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(cfg), "code_mode_host = true")
	require.Contains(t, string(cfg), `":minimal" = "read"`)
	require.Contains(t, string(cfg), `"`+p.Workdir+`" = "write"`)
	require.Contains(t, string(cfg), `"`+exe+`" = "read"`)
	require.Contains(t, string(cfg), "[permissions.pao.network]\nenabled = false")
	hooks, err := os.ReadFile(filepath.Join(home, "hooks.json"))
	require.NoError(t, err)
	require.Contains(t, string(hooks), shellHookEnv+"="+backend.ShellQuote(p.Workdir))
	mountPolicy(t, p, &l)
	require.True(t, a.Ready(p, l))
	require.False(t, a.Ready(edit, l))
	require.False(t, a.Ready(read, l))
	start, err = table.Command(read, l)
	require.NoError(t, err)
	require.Contains(t, start.Command, "default_permissions=pao-read")
	require.Contains(t, start.Command, `default_tools_approval_mode=\"approve\"`)
	require.False(t, a.Ready(read, l), "switching to read-only commands needs the new gate's policy")
	cfg, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(cfg), `"`+p.Workdir+`" = "read"`)
	require.NotContains(t, string(cfg), `= "write"`)
	mountPolicy(t, read, &l)
	require.True(t, a.Ready(read, l))
	require.False(t, a.Ready(p, l))
	require.False(t, a.Ready(edit, l))
	_, err = table.Command(edit, l)
	require.NoError(t, err)
	require.False(t, a.Ready(edit, l))
}

func TestShellHookRequiresLocalCommand(t *testing.T) {
	t.Setenv(shellHookEnv, "/work")
	a := Adapter{}
	valid := `{"hook_event_name":"PreToolUse","tool_name":"Bash","cwd":"/work","tool_target_is_remote":false,"tool_input":{"command":"make test"}}`
	call, err := a.ParseHook(strings.NewReader(valid))
	require.NoError(t, err)
	require.Equal(t, "Bash", call.Tool)
	require.JSONEq(t, `{"command":"make test"}`, string(call.Input))
	for _, invalid := range []string{strings.ReplaceAll(valid, "/work", "/other"), strings.ReplaceAll(valid, "false", "true"), strings.ReplaceAll(valid, "make test", " ")} {
		_, err := a.ParseHook(strings.NewReader(invalid))
		require.Error(t, err)
	}
}

func TestFunctionCallRequiresStringArguments(t *testing.T) {
	_, err := (Reader{}).Parse([]byte(`{"type":"response_item","payload":{"type":"function_call","name":"report_task","arguments":{"status":"done"}}}`))
	require.Error(t, err)
}

func TestToolOutputText(t *testing.T) {
	for _, kind := range []string{"function_call_output", "custom_tool_call_output"} {
		for _, tc := range []struct{ output, want string }{
			{`"plain"`, "plain"},
			{`[{"type":"input_text","text":"first"},{"type":"input_image","image_url":"private"},{"type":"input_text","text":"second"}]`, "first\nsecond"},
			{`[{"type":"input_audio","audio_url":"private"},{"type":"encrypted_content","encrypted_content":"private"},{"type":"unknown","text":"private"}]`, ""},
		} {
			line := `{"type":"response_item","payload":{"type":"` + kind + `","call_id":"c","output":` + tc.output + `}}`
			entries, err := (Reader{}).Parse([]byte(line))
			require.NoError(t, err)
			require.Len(t, entries, 1)
			require.Equal(t, core.KindToolResult, entries[0].Kind)
			require.Equal(t, "c", entries[0].ToolID)
			require.Equal(t, tc.want, entries[0].Text)
		}
	}
}

func TestProjectMCPSettings(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	l.MCPURL = "http://127.0.0.1:2345/mcp"
	t.Setenv(backend.EnvAgentToken, "never-store-me")
	for _, option := range []string{"", editOption} {
		p.Startup.Command = "codex" + chatLogin + option
		s, err := Adapter{}.Command(p, l)
		require.NoError(t, err)
		require.Contains(t, s.Command, "mcp_servers.pao")
		require.NotNil(t, s.Project, "every agent is given its project settings")
		require.Equal(t, ".codex", s.Project.Dir)
		require.NotNil(t, s.Project.Policy)
		require.NotContains(t, s.Project.Command, "mcp_servers.")
		require.NotContains(t, s.Project.Command, "never-store-me")
		data := string(s.Project.Files["config.toml"])
		require.Contains(t, data, `[mcp_servers.pao]`)
		require.Contains(t, data, l.MCPURL)
		require.Contains(t, data, `bearer_token_env_var = "PAO_AGENT_TOKEN"`)
		require.Contains(t, data, "required = true")
		require.Equal(t, option != "", strings.Contains(data, `default_tools_approval_mode = "approve"`))
		require.NotContains(t, data, "never-store-me")
	}
}

func TestRolloutIdentity(t *testing.T) {
	p, _ := fixture(t, t.TempDir())
	dir := filepath.Join(p.Transcript.Path, "live", "sessions")
	require.NoError(t, os.MkdirAll(dir, 0700))
	const id = firstThread
	path := filepath.Join(dir, "rollout-"+id+".jsonl")
	meta := rolloutMeta(id, p.Workdir, `"cli"`)
	for _, header := range []string{
		strings.TrimSuffix(meta, "\n"),
		"invalid\n",
		rolloutMeta(id, t.TempDir(), `"cli"`),
		rolloutMeta(secondThread, p.Workdir, `"cli"`),
		rolloutMeta("000000000001", p.Workdir, `"cli"`),
	} {
		require.NoError(t, os.WriteFile(path, []byte(header), 0600))
		got, err := (Reader{}).LocateTranscript(p.Transcript.Path)
		require.Error(t, err)
		require.Empty(t, got)
	}
	require.NoError(t, os.WriteFile(path, []byte(meta), 0600))
	got, err := (Reader{}).LocateTranscript(p.Transcript.Path)
	require.NoError(t, err)
	require.Equal(t, path, got)
}

func TestReportTurnNeedsMatchingPrimaryRollout(t *testing.T) {
	p, _ := fixture(t, t.TempDir())
	dir := filepath.Join(p.Transcript.Path, "live", "sessions")
	require.NoError(t, os.MkdirAll(dir, 0700))
	a := Adapter{}
	source := filepath.Join(dir, "rollout-"+firstThread+".jsonl")
	const turn = "00000000-0000-7000-8000-000000000123"
	e := core.Entry{Kind: core.KindOther, IsError: true, Type: "task_complete", ID: turn}
	report := func(thread, id string) string {
		return a.ReportTurn(map[string]any{"x-codex-turn-metadata": map[string]any{"thread_id": thread, "turn_id": id}})
	}
	require.Empty(t, a.ReportTurn(nil))
	require.Empty(t, report("bad", turn))
	require.Empty(t, report(firstThread, ""))
	require.Empty(t, a.FailedTurn(p, Reader{}, source, e))
	write := func(id string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "rollout-"+id+".jsonl"), []byte(rolloutMeta(id, p.Workdir, `"cli"`)), 0600))
	}
	write(firstThread)
	require.Empty(t, a.FailedTurn(p, Reader{}, filepath.Join(dir, "rollout-"+secondThread+".jsonl"), e))
	key := a.FailedTurn(p, Reader{}, source, e)
	require.NotEmpty(t, key)
	require.Equal(t, report(firstThread, turn), key)
	require.NotEqual(t, report(secondThread, turn), key)
	require.NotEqual(t, report(firstThread, secondThread), key)
	e.Sidechain = true
	require.Empty(t, a.FailedTurn(p, Reader{}, source, e))
	e.Sidechain = false
	write(secondThread)
	require.Empty(t, a.FailedTurn(p, Reader{}, source, e))
}

func TestTerminalLimitRequiresTurnIdentity(t *testing.T) {
	var reports []time.Time
	rd := Reader{limited: func(at time.Time) { reports = append(reports, at) }}
	const line = `{"timestamp":"2026-01-01T00:00:00Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn","error":{"codex_error_info":"usage_limit_exceeded"}}}`
	for _, raw := range []string{strings.Replace(line, `"turn_id":"turn",`, "", 1), strings.Replace(line, `"turn"`, `""`, 1)} {
		entries, err := rd.Parse([]byte(raw))
		require.NoError(t, err)
		require.Len(t, entries, 1)
		require.True(t, entries[0].IsError)
		require.Empty(t, reports)
	}
	_, err := rd.Parse([]byte(line))
	require.NoError(t, err)
	require.Equal(t, []time.Time{time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}, reports)
}

func TestLaunchProfileGateRequiresExactLivePolicy(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	l.Hook = "pao hook --agent=\"reviewer\""
	require.False(t, managedGateReady(p, l))
	policy, err := managedPolicy(p, l)
	require.NoError(t, err)
	require.Contains(t, string(policy.Data), `command = "pao hook --agent=\"reviewer\" || exit 2"`)
	require.Contains(t, string(policy.Data), "allow_managed_hooks_only = true")
	l.PolicyMounted = func(want backend.SystemPolicy) bool {
		return want.Path == policy.Path && string(want.Data) == string(policy.Data)
	}
	require.True(t, managedGateReady(p, l))
	l.HookTimeout += time.Second
	require.False(t, managedGateReady(p, l))
	l.HookTimeout -= time.Second
	l.Hook = ""
	require.False(t, managedGateReady(p, l))
	l.Hook = "other hook"
	require.False(t, managedGateReady(p, l))
}

func TestShellProxyPolicy(t *testing.T) {
	for _, key := range []string{"*", "TOKEN?", "PAO_AGENT_TOKEN", "pao_gate_socket", "A=B"} {
		_, err := shellEnvironment([]string{key})
		require.Error(t, err)
	}
	for _, option := range []string{readShellOption, editOption + shellOption} {
		p, l := fixture(t, t.TempDir())
		p.Startup.Command += option
		t.Setenv("GH_TOKEN", "fixture-placeholder")
		t.Setenv("PATH", l.Home)
		require.NoError(t, os.WriteFile(filepath.Join(l.Home, "codex"), nil, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(l.Home, "codex-code-mode-host"), nil, 0700))
		l.ProxyEnv = []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "GH_TOKEN", "WORK_CREDENTIAL"}
		l.ProxyFiles = []string{"/run/example/bundle.pem", "/run/example/ca.pem"}
		start, err := (Adapter{}).Command(p, l)
		require.NoError(t, err)
		require.Contains(t, start.Command, "shell_environment_policy.include_only=")
		for _, key := range l.ProxyEnv {
			require.Contains(t, start.Command, `"`+key+`"`)
		}
		cfg, err := os.ReadFile(filepath.Join(p.Transcript.Path, "live", "config.toml"))
		require.NoError(t, err)
		require.Contains(t, string(cfg), ".network]\nenabled = true")
		for _, path := range l.ProxyFiles {
			require.Contains(t, string(cfg), `"`+path+`" = "read"`)
		}
		require.NotContains(t, start.Command+string(cfg), "fixture-placeholder")
		require.NotContains(t, string(cfg), "allow_local_binding")
		l.Loopback = true
		_, err = (Adapter{}).Command(p, l)
		require.NoError(t, err)
		cfg, err = os.ReadFile(filepath.Join(p.Transcript.Path, "live", "config.toml"))
		require.NoError(t, err)
		require.Contains(t, string(cfg), "enabled = true\nallow_local_binding = true")
	}
}

func TestResumeKeepsActiveRollout(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	a := Adapter{}
	_, err := a.Command(p, l)
	require.NoError(t, err)
	dir := filepath.Join(p.Transcript.Path, "live", "sessions")
	require.NoError(t, os.MkdirAll(dir, 0700))
	file := filepath.Join(dir, "rollout-"+firstThread+".jsonl")
	require.NoError(t, os.WriteFile(file, []byte(rolloutMeta(firstThread, p.Workdir, `"cli"`)), 0600))
	p.ResumeID, err = a.ResumeSession(p, l)
	require.NoError(t, err)
	require.Equal(t, firstThread, p.ResumeID)
	s, err := a.Command(p, l)
	require.NoError(t, err)
	require.True(t, strings.HasSuffix(s.Command, " resume "+firstThread))
	got, err := (Reader{}).LocateTranscript(p.Transcript.Path)
	require.NoError(t, err)
	require.Equal(t, file, got)
	require.NoError(t, os.Remove(file))
	_, err = a.Command(p, l)
	require.Error(t, err)
}

// A writable shell may write the agent's temp folder, where its TMPDIR
// points, with and without proxy networking; a read-only shell may not (#1153).
func TestShellTempFolder(t *testing.T) {
	for _, network := range []bool{false, true} {
		for _, option := range []string{readShellOption, editOption + shellOption} {
			p, l := fixture(t, t.TempDir())
			p.TempDir = t.TempDir()
			p.Startup.Command += option
			t.Setenv("PATH", l.Home)
			require.NoError(t, os.WriteFile(filepath.Join(l.Home, "codex"), nil, 0700))
			require.NoError(t, os.WriteFile(filepath.Join(l.Home, "codex-code-mode-host"), nil, 0700))
			if network {
				l.ProxyEnv = []string{"HTTPS_PROXY"}
			}
			start, err := (Adapter{}).Command(p, l)
			require.NoError(t, err)
			if network {
				require.Contains(t, start.Command, `"TMPDIR"`, "the proxy list passes TMPDIR")
			} else {
				require.Contains(t, start.Command, "shell_environment_policy.inherit=core", "core passes TMPDIR")
			}
			cfg, err := os.ReadFile(filepath.Join(p.Transcript.Path, "live", "config.toml"))
			require.NoError(t, err)
			if option == readShellOption {
				require.NotContains(t, string(cfg), `"`+p.TempDir+`"`)
				require.NotContains(t, string(cfg), `= "write"`)
			} else {
				require.Contains(t, string(cfg), `"`+p.Workdir+`" = "write"`)
				require.Contains(t, string(cfg), `"`+p.TempDir+`" = "write"`)
			}
		}
	}
	p, l := fixture(t, t.TempDir())
	p.Startup.Command += editOption + shellOption
	t.Setenv("PATH", l.Home)
	require.NoError(t, os.WriteFile(filepath.Join(l.Home, "codex"), nil, 0700))
	gone := filepath.Join(l.Home, ".pao.codex", "tmp", "gone")
	for _, bad := range []string{"relative", filepath.Join(l.Home, ".pao.codex", "tmp"), filepath.Join(l.Home, ".codex"), gone} {
		require.NoError(t, os.MkdirAll(filepath.Join(l.Home, ".pao.codex", "tmp"), 0700))
		p.TempDir = bad
		_, err := (Adapter{}).Command(p, l)
		require.Error(t, err, bad)
	}
	require.NoDirExists(t, gone, "a rejected temp folder is not made")
}

// A restart keeps the workdir but may have lost the temp folder. The launch
// makes it again instead of failing the path check (#1153).
func TestShellTempFolderMissingAtRestart(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	p.Startup.Command += editOption + shellOption
	t.Setenv("PATH", l.Home)
	require.NoError(t, os.WriteFile(filepath.Join(l.Home, "codex"), nil, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(l.Home, "codex-code-mode-host"), nil, 0700))
	root := t.TempDir()
	p.TempDir = filepath.Join(root, "agent")
	require.NoError(t, os.Mkdir(p.TempDir, 0700))
	_, err := (Adapter{}).Command(p, l)
	require.NoError(t, err, "first start")

	require.NoError(t, os.Remove(p.TempDir))
	require.DirExists(t, p.Workdir)
	_, err = (Adapter{}).Command(p, l)
	require.NoError(t, err, "restart with the temp folder gone")
	fi, err := os.Stat(p.TempDir)
	require.NoError(t, err)
	require.True(t, fi.IsDir())
	require.Equal(t, os.FileMode(0o700), fi.Mode().Perm())
	cfg, err := os.ReadFile(filepath.Join(p.Transcript.Path, "live", "config.toml"))
	require.NoError(t, err)
	require.Contains(t, string(cfg), `"`+p.TempDir+`" = "write"`)

	// A missing temp folder under a symlink is still not canonical.
	link := filepath.Join(t.TempDir(), "link")
	require.NoError(t, os.Symlink(root, link))
	p.TempDir = filepath.Join(link, "other")
	_, err = (Adapter{}).Command(p, l)
	require.Error(t, err)
	require.NoDirExists(t, filepath.Join(root, "other"))
}
