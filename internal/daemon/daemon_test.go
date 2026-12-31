package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi/client"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	backends "github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/claudecode"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux/tmuxtest"
)

const token = "test-token"

// reportEnv is a startup value that makes the fake agent report its environment.
const reportEnv = "report-env"

// reportToken is a startup value that makes the fake agent report the value of
// the environment variable the node's token came from.
const reportToken = "report-token"

// oldSession is a startup value for an agent whose transcript path is a
// directory that already holds an earlier session's transcript. The agent
// reports its environment first, into a new file, like a fresh session.
const oldSession = "old-session"

// fakeAgent is a stand-in backend: a shell loop that, for every line pasted into
// its terminal, writes a human-side record and an assistant record to its
// transcript file, the way a real backend would.
const fakeAgent = `printf '%s\n' "$@" > "$TRANSCRIPT.args"
env | grep '^CLAUDE_CODE_SYNC_' | sort > "$TRANSCRIPT.env"
[ -n "$REPORT_AGENT_TOKEN" ] && printf '%s' "$PAO_AGENT_TOKEN" > "$TRANSCRIPT.token"
echo 'READY>'
[ -n "$REPORT_ENV" ] && printf '{"type":"assistant","uuid":"env","message":{"role":"assistant","content":[{"type":"text","text":"agent=%s gate=%s"}]}}\n' "$PAO_AGENT" "$PAO_GATE_SOCKET" >> "$TRANSCRIPT"
[ -n "$REPORT_TOKEN" ] && printf '{"type":"assistant","uuid":"tok","message":{"role":"assistant","content":[{"type":"text","text":"token=[%s]"}]}}\n' "$PAO_TEST_NODE_TOKEN" >> "$TRANSCRIPT"
n=0
while IFS= read -r line; do
  n=$((n+1))
  printf '{"type":"user","uuid":"u%s","message":{"role":"user","content":"%s"}}\n' "$n" "$line" >> "$TRANSCRIPT"
  printf '{"type":"assistant","uuid":"a%s","message":{"role":"assistant","content":[{"type":"text","text":"echo: %s"}]}}\n' "$n" "$line" >> "$TRANSCRIPT"
done
`

// storedPathBackend is the claude-code adapter for a test node whose fake agent
// writes the transcript at the path its profile stores; a profile with none has it
// derived from the agent's home, as the backend does.
type storedPathBackend struct{ claudecode.Adapter }

func (storedPathBackend) TranscriptDir(home string, p core.Profile) string {
	if p.Transcript.Path != "" {
		return p.Transcript.Path
	}
	return claudecode.TranscriptDir(home, p)
}

func testBackends() backend.Table {
	t := backend.Table{}
	for k, v := range backends.Table() {
		t[k] = v
	}
	t[claudecode.Name] = storedPathBackend{}
	return t
}

type node struct {
	dir        string
	sock       string
	scriptPath string
	gateSock   string
	stateDir   string
	url        string
	client     *client.Client
	cancel     context.CancelFunc
	done       chan error
	events     chan apitypes.MessageJSON

	// askErrs are the errors of gate questions that could not be asked, kept so
	// a test waiting for a question that never came can say why.
	askMu   sync.Mutex
	askErrs []error

	// What a run of the daemon needs, kept so the node can be restarted.
	cfg      *testConfig
	token    string
	optFns   []func(*Options)
	streamWG sync.WaitGroup
}

// testTags are the tags the tests give agents and tasks, registered empty. The
// owner tag alice is left out: it is listed as defined nowhere.
var testTags = []string{"team", "temp", "night", "extra", "review", "old", "opus", "vault", "reports", "research",
	"reviewer", "ops", "fast", "slow", "solo", "home", "books", "writing", "data", "plain", "secret", "mail", "docs", "elsewhere", "m1", "m2", "admin"}

// testConfig is a test node's configuration and the agents the operator
// launched on it before it starts. Every agent starts from a profile
// (ADR-0146): each of Profiles is recorded as an agent launched from the
// writer template, onto the local channel, by the operator, and taken back
// stopped at start, as an agent whose session did not outlive a restart is
// (ADR-0121 point 7). Its first message starts it.
type testConfig struct {
	*config.Config
	Profiles []core.Profile
	// Launchers names who launched an agent, by name, where it is not
	// agent:elsewhere, such as "operator".
	Launchers map[string]string
}

// recordLaunched writes the records of the node's launched agents into its
// state, with a workdir each, so the node's first run takes them back.
func (c *testConfig) recordLaunched(t *testing.T) {
	t.Helper()
	// A binding a test gives in the config is one set at runtime before the
	// node starts: configuration names no agent (ADR-0146 point 3).
	if bs := c.Orchestrator.Bindings; len(bs) > 0 {
		require.NoError(t, os.MkdirAll(c.Orchestrator.StateDir, 0o700))
		data, err := json.Marshal(bs)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(c.Orchestrator.StateDir, "bindings.json"), data, 0o600))
		c.Orchestrator.Bindings = nil
	}
	if len(c.Profiles) == 0 {
		return
	}
	book := map[string]temp.Record{}
	for _, p := range c.Profiles {
		require.NoError(t, os.MkdirAll(filepath.Join(c.Orchestrator.StateDir, "temp", p.Name), 0o700))
		template := p.TemplateName
		if template == "" {
			template = "writer"
		}
		// Another launched it, so the operator reaches it only as its grants
		// say: the launcher reaches its own agent with no grant (ADR-0078).
		launcher := "agent:elsewhere"
		if l, ok := c.Launchers[p.Name]; ok {
			launcher = l
		}
		book[p.Name] = temp.Record{Profile: p, Info: registry.TempInfo{
			Created: time.Now(), Channel: "local", Profile: template, Launcher: launcher,
		}}
	}
	data, err := json.Marshal(book)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(c.Orchestrator.StateDir, "temps.json"), data, 0o600))
}

// editRecord changes the profile pao keeps on record for the agent name, as
// a record changed while pao was down would be. The node must be stopped.
func (n *node) editRecord(t *testing.T, name string, change func(*core.Profile)) {
	t.Helper()
	path := filepath.Join(n.stateDir, "temps.json")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	book := map[string]temp.Record{}
	require.NoError(t, json.Unmarshal(data, &book))
	rec, ok := book[name]
	require.True(t, ok, "no record of %q", name)
	change(&rec.Profile)
	book[name] = rec
	data, err = json.Marshal(book)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o600))
}

// startNode runs a daemon over real tmux with one agent per name.
func startNode(t *testing.T, agents map[string]string) *node {
	t.Helper()
	return startNodeWith(t, agents, nil)
}

// startNodeWith is startNode with a hook to adjust the config before the node
// starts. The node's directory is created first, so the hook can use it.
func startNodeWith(t *testing.T, agents map[string]string, adjust func(dir, script string, cfg *testConfig), optFns ...func(*Options)) *node {
	t.Helper()
	tmuxtest.Need(t)
	// Its state holds the node's sockets, so its path is kept short.
	dir := testdir.Short(t)
	scriptPath := filepath.Join(dir, "agent.sh")
	require.NoError(t, os.WriteFile(scriptPath, []byte(fakeAgent), 0o700))
	transcripts := filepath.Join(dir, "transcripts")
	require.NoError(t, os.MkdirAll(transcripts, 0o755))

	sock := fmt.Sprintf("pao-daemon-test-%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = exec.Command("tmux", "-L", sock, "kill-server").Run() })

	cfg := &testConfig{Config: &config.Config{Orchestrator: config.Orchestrator{
		Node: "n1", Owner: "alice", StateDir: filepath.Join(dir, "state"), TmuxSocket: sock,
		MessageWindow: 100, Level: 1,
		Gate: config.Gate{AutoAllow: []string{"read"}, AskTimeout: 5 * time.Second},
		// The test agents echo what they read; the sender before it shows whose
		// words reached them.
		MessagePrefix: core.PrefixName,
	}}}
	for name, startup := range agents {
		file := filepath.Join(transcripts, name+".jsonl")
		tpath := file
		cmd := startup
		switch startup {
		case oldSession:
			tdir := filepath.Join(transcripts, name+"-dir")
			require.NoError(t, os.MkdirAll(tdir, 0o755))
			old := filepath.Join(tdir, "earlier-session.jsonl")
			require.NoError(t, os.WriteFile(old, []byte(`{"type":"assistant","uuid":"old","message":{"role":"assistant","content":[{"type":"text","text":"STALE earlier session"}]}}`+"\n"), 0o600))
			require.NoError(t, os.Chtimes(old, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)))
			file = filepath.Join(tdir, "new-session.jsonl")
			tpath = tdir
			cmd = fmt.Sprintf("env REPORT_ENV=1 TRANSCRIPT=%s sh %s", file, scriptPath)
		case "":
			cmd = fmt.Sprintf("env TRANSCRIPT=%s sh %s", file, scriptPath)
		case reportToken:
			cmd = fmt.Sprintf("env REPORT_TOKEN=1 TRANSCRIPT=%s sh %s", file, scriptPath)
		case reportEnv:
			cmd = fmt.Sprintf("env REPORT_ENV=1 TRANSCRIPT=%s sh %s", file, scriptPath)
		}
		cfg.Profiles = append(cfg.Profiles, core.Profile{
			Name: name, TemplateName: "writer", Tags: []string{"team", "alice"}, Backend: "claude-code", Workdir: dir, User: "alice",
			Startup:    core.Startup{Command: cmd, ReadyPattern: `READY>`, ReadyTimeout: 700 * time.Millisecond},
			Transcript: core.Transcript{Format: "claude-code", Path: tpath},
		})
	}

	// The operator reaches the test agents (tag team) and the agents spawned from
	// the test profiles (tag temp) through grants, as an operator does once it has
	// granted itself in. A hook may write its own grants over these.
	require.NoError(t, os.MkdirAll(cfg.Orchestrator.StateDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.StateDir, grantsFile), []byte(operatorTestGrants), 0o600))
	// And it has once answered "always" to an agent's message to another: pao's
	// sending is judged on pao's side, and the tests about something else should
	// not wait on that question. A hook may write its own policy over this.
	require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.StateDir, "policy.json"), []byte(`[{"tool":"pao.route","effect":"allow"}]`), 0o600))

	// A test node is one that converted to carrying tags (ADR-0065 point 14);
	// the conversion itself is tested on its own.
	require.NoError(t, os.MkdirAll(cfg.Orchestrator.StateDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.StateDir, config.ConferralMarker), nil, 0o600))
	if adjust != nil {
		adjust(dir, scriptPath, cfg)
	}
	seedOwnerAtInfo(t, cfg.Orchestrator.StateDir, cfg.Orchestrator.Owner)
	// The registry alone defines a tag (ADR-0136): the tags the test agents
	// and tasks use are in it, empty unless a test gave one a bundle. A node
	// that runs a configuration file keeps the file's registry.
	var opts Options
	for _, f := range optFns {
		f(&opts)
	}
	if opts.ConfigPath == "" {
		if cfg.Orchestrator.Tags == nil {
			cfg.Orchestrator.Tags = map[string]config.Bundle{}
		}
		for _, tag := range testTags {
			if _, ok := cfg.Orchestrator.Tags[tag]; !ok {
				cfg.Orchestrator.Tags[tag] = config.Bundle{}
			}
		}
	}
	if cfg.Orchestrator.ProfilesDir == "" {
		cfg.Orchestrator.ProfilesDir = filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(cfg.Orchestrator.ProfilesDir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.ProfilesDir, "writer.yaml"), []byte(tempProfileYAML(scriptPath, "writer", "READY>", "claude-code")), 0600))
	}

	cfg.recordLaunched(t)
	n := &node{
		dir: dir, sock: sock, scriptPath: scriptPath,
		gateSock: filepath.Join(cfg.Orchestrator.StateDir, egress.SocketsDir, "gate.sock"),
		stateDir: cfg.Orchestrator.StateDir,
		cfg:      cfg, token: token, optFns: optFns,
	}
	n.run(t)
	// One cleanup, in the order that works: stop the daemon first (which also
	// ends the stream's context), then wait for the stream reader. It stops
	// whichever run is current, so a restarted node is stopped too.
	t.Cleanup(func() { n.stop(t) })
	return n
}

// seedOwnerAtInfo adds the node's owner with their chat level at info, so the
// tests about something else see every notice of pao's on the stream, as they
// did before chat levels (ADR-0148 point 3). A test that wrote its own identity
// store, such as one about the default chat level, keeps it.
func seedOwnerAtInfo(t *testing.T, stateDir, owner string) {
	t.Helper()
	path := filepath.Join(stateDir, "identity.db")
	if owner == "" || stateDir == "" {
		return
	}
	if _, err := os.Stat(path); err == nil {
		return
	}
	require.NoError(t, os.MkdirAll(stateDir, 0o700))
	ids, err := identity.Open(path)
	require.NoError(t, err)
	defer func() { require.NoError(t, ids.Close()) }()
	require.NoError(t, ids.AddOperator(owner))
	require.NoError(t, ids.SetChatLevel(owner, core.NoticeInfo.String()))
}

// run starts the daemon on the node's config and waits until its stream and
// gate are open.
func (n *node) run(t *testing.T) {
	t.Helper()
	n.runAt(t, "127.0.0.1:0")
}

// runAt is run listening on addr.
func (n *node) runAt(t *testing.T, addr string) {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	n.url = "http://" + ln.Addr().String()
	n.client = &client.Client{URL: n.url, Token: n.token}
	n.cancel = cancel
	n.done = make(chan error, 1)
	n.events = make(chan apitypes.MessageJSON, 64)
	done, events, client := n.done, n.events, n.client
	go func() {
		// A test node has no pao binary to sandbox with, so it runs its agents
		// outside the sandbox; one given a binary, or told not to, sandboxes.
		o := Options{Listener: ln, MirrorPoll: 10 * time.Millisecond, PollInterval: 20 * time.Millisecond, Unsandboxed: true,
			ServerEnvKept: testServerEnvKept}
		for _, f := range n.optFns {
			f(&o)
		}
		if o.Self != "" {
			o.Unsandboxed = false
		}
		done <- run(ctx, n.cfg.Config, n.token, o, testBackends())
	}()

	// Stream from the start: the test goes on once the server has taken the
	// stream, so nothing sent from here on is missed.
	n.streamWG.Add(1)
	opened := make(chan struct{})
	streamErr := make(chan error, 1)
	go func() {
		defer n.streamWG.Done()
		streamErr <- client.StreamOpened(ctx, func() { close(opened) }, func(m apitypes.MessageJSON) { events <- m })
	}()
	select {
	case <-opened:
	case err := <-streamErr:
		t.Fatalf("the stream did not open: %v", err)
	case err := <-done:
		t.Fatalf("the node did not start: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the stream did not open")
	}
	// The gate's socket is made a little after the server starts; a hook that
	// asks before it exists is denied.
	require.Eventually(t, func() bool {
		conn, err := net.Dial("unix", n.gateSock)
		if err == nil {
			_ = conn.Close()
		}
		return err == nil
	}, 10*time.Second, 10*time.Millisecond, "the gate's socket did not open")
}

// stop ends the current run of the daemon, leaving the multiplexer's sessions
// as they are, as a pao that stops does (ADR-0051 point 1).
func (n *node) stop(t *testing.T) {
	t.Helper()
	if n.cancel == nil {
		return
	}
	n.cancel()
	n.cancel = nil
	select {
	case err := <-n.done:
		assert.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Error("daemon did not stop")
	}
	n.streamWG.Wait()
}

// restart stops the daemon and starts it again on the same config and state.
func (n *node) restart(t *testing.T) {
	t.Helper()
	n.stop(t)
	n.run(t)
}

// restartInPlace is restart on the same address, as a node with a configured
// address comes back: a client that holds the old address reaches the new run.
func (n *node) restartInPlace(t *testing.T) {
	t.Helper()
	addr := strings.TrimPrefix(n.url, "http://")
	n.stop(t)
	n.runAt(t, addr)
}

const operatorTestGrants = `{"version":1,"grants":[{"subject":"operator","kind":"agent","tag":"team"},{"subject":"operator","kind":"agent","tag":"temp"}]}`

func (n *node) next(t *testing.T) apitypes.MessageJSON {
	t.Helper()
	select {
	case m := <-n.events:
		return m
	case <-time.After(10 * time.Second):
		n.askMu.Lock()
		defer n.askMu.Unlock()
		t.Fatalf("no message on the stream (gate asks that failed: %v)", n.askErrs)
		return apitypes.MessageJSON{}
	}
}

func TestEndToEndHumanToAgentAndBack(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()

	rep, err := n.client.Post(ctx, "human", "hello there", "name", "a")
	require.NoError(t, err)
	require.Len(t, rep.Results, 1)
	assert.True(t, rep.Results[0].Launched, "the first input starts the agent")
	assert.Empty(t, rep.Results[0].Error)

	got := n.next(t)
	assert.Equal(t, "a", got.Sender)
	assert.Equal(t, "echo: [human]: hello there", got.Text, "the agent read the one sender-tagged line and answered")
	assert.Equal(t, "content", got.Kind)

	rep, err = n.client.Post(ctx, "human", "second", "name", "a")
	require.NoError(t, err)
	assert.False(t, rep.Results[0].Launched, "the agent is already up")
	got = n.next(t)
	assert.Equal(t, "echo: [human]: second", got.Text)

	select {
	case extra := <-n.events:
		t.Fatalf("unexpected extra message (the human side of the transcript must not be echoed): %+v", extra)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestAFreshSessionsFirstLinesArriveWholeAndAnOldSessionIsNotReplayed(t *testing.T) {
	n := startNode(t, map[string]string{"a": oldSession})

	_, err := n.client.Post(context.Background(), "human", "hi", "name", "a")
	require.NoError(t, err)

	// The agent wrote its environment line while Launch was still polling for
	// readiness, into a file that did not exist when following began: it must
	// arrive whole. The earlier session's content, already in the directory
	// when following began, must not.
	first := n.next(t)
	assert.Equal(t, "agent=a gate="+n.gateSock, first.Text)
	second := n.next(t)
	assert.Equal(t, "echo: [human]: hi", second.Text)

	select {
	case m := <-n.events:
		t.Fatalf("unexpected message, an earlier session must not be replayed: %+v", m)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestEndToEndALongReplyReachesTheHumanWhole(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	long := strings.Repeat("word ", maxRendered/5) + "and the end of it"
	_, err := n.client.Post(context.Background(), "human", long, "name", "a")
	require.NoError(t, err)
	got := n.next(t)
	assert.Equal(t, "echo: [human]: "+long, got.Text, "the agent's words past the cap for other entries, uncut")
}

func TestEndToEndTagFansOutToEveryAgent(t *testing.T) {
	n := startNode(t, map[string]string{"a": "", "b": ""})

	rep, err := n.client.Post(context.Background(), "human", "all hands", "tag", "team")
	require.NoError(t, err)
	require.Len(t, rep.Results, 2)

	senders := map[string]string{}
	for range 2 {
		m := n.next(t)
		senders[m.Sender] = m.Text
	}
	assert.Equal(t, map[string]string{
		"a": "echo: [human]: all hands",
		"b": "echo: [human]: all hands",
	}, senders)
}

func TestEndToEndUnknownTarget(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})

	_, err := n.client.Post(context.Background(), "human", "x", "name", "nobody")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "404")
}

func TestEndToEndReadinessTimeoutShowsTheOperatorThePane(t *testing.T) {
	n := startNode(t, map[string]string{"stuck": "sh -c \"echo please log in to continue; exec cat\""})

	rep, err := n.client.Post(context.Background(), "human", "hi", "name", "stuck")
	require.NoError(t, err)
	require.Len(t, rep.Results, 1)
	assert.Contains(t, rep.Results[0].Error, "not ready")
	assert.NotContains(t, rep.Results[0].Error, "please log in", "the pane is not in the routed result")

	got := n.next(t)
	assert.Equal(t, "system_event", got.Kind)
	assert.Equal(t, "pao", got.Sender)
	assert.Contains(t, got.Text, "please log in to continue", "the operator sees the raw pane")
}

func TestTheAgentIsStartedKnowingWhoItIsAndWhereTheGateIs(t *testing.T) {
	n := startNode(t, map[string]string{"a": reportEnv})

	_, err := n.client.Post(context.Background(), "human", "hi", "name", "a")
	require.NoError(t, err)

	// The fake agent reports its environment first, then echoes.
	got := n.next(t)
	assert.Equal(t, "agent=a gate="+n.gateSock, got.Text)

	// An agent started before the sockets moved still reaches the gate where
	// it was told it is, and pao's MCP too.
	d, err := gate.Ask(context.Background(), filepath.Join(n.stateDir, "gate.sock"), gate.Call{Token: n.agentToken("a"), Tool: "Read", Input: json.RawMessage(`{"file_path":"/etc/hostname"}`)})
	require.NoError(t, err)
	assert.True(t, d.Allow, "through the link at its former place")
	c, err := net.Dial("unix", filepath.Join(n.stateDir, "mcp.sock"))
	require.NoError(t, err)
	_ = c.Close()
}

func TestTheBackendAdapterStartsTheAgentWithOnlyPaosContext(t *testing.T) {
	var transcripts string
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, _ string, _ *testConfig) {
		transcripts = filepath.Join(dir, "transcripts")
	})
	_, err := n.client.Post(context.Background(), "human", "hi", "name", "a")
	require.NoError(t, err)
	n.next(t)

	b, err := os.ReadFile(filepath.Join(transcripts, "a.jsonl.args"))
	require.NoError(t, err)
	args := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	assert.Contains(t, args, "--strict-mcp-config")
	assert.NotContains(t, args, "--disable-slash-commands", "slash commands stay on: pao compacts through one (ADR-0117 point 1)")
	value := func(opt string) string {
		i := slices.Index(args, opt)
		require.GreaterOrEqual(t, i, 0, "no %s", opt)
		require.Less(t, i+1, len(args), "%s has no value", opt)
		return args[i+1]
	}
	assert.Equal(t, "", value("--setting-sources"), "no settings file is read: neither the user's nor the agent directory's")
	assert.Contains(t, value("--mcp-config"), `"pao":`, "pao's MCP server, under the name the gate's rules use")

	var settings struct {
		Hooks struct {
			PreToolUse []struct {
				Hooks []struct {
					Command string `json:"command"`
					Timeout int    `json:"timeout"`
				} `json:"hooks"`
			} `json:"PreToolUse"`
		} `json:"hooks"`
		Excludes   []string `json:"claudeMdExcludes"`
		AutoMemory *bool    `json:"autoMemoryEnabled"`
	}
	require.NoError(t, json.Unmarshal([]byte(value("--settings")), &settings))
	require.Len(t, settings.Hooks.PreToolUse, 1)
	require.Len(t, settings.Hooks.PreToolUse[0].Hooks, 1)
	h := settings.Hooks.PreToolUse[0].Hooks[0]
	exe, err := os.Executable()
	require.NoError(t, err)
	assert.Equal(t, "'"+exe+"' hook --within=35s --backend='claude-code' || exit 2", h.Command, "this program is the gate hook, bounded, told its backend's format and failing closed")
	assert.Equal(t, 65, h.Timeout, "the gate's ask timeout (5s) and the margin")
	assert.NotEmpty(t, settings.Excludes)
	require.NotNil(t, settings.AutoMemory)
	assert.False(t, *settings.AutoMemory)

	env, err := os.ReadFile(filepath.Join(transcripts, "a.jsonl.env"))
	require.NoError(t, err)
	assert.Equal(t, "CLAUDE_CODE_SYNC_PLUGINS=0\nCLAUDE_CODE_SYNC_SKILLS=0\n", string(env), "the adapter's environment reaches the agent")
}

// askGate is what the backend's hook does: ask the gate about an action and
// block for the decision.
func askGate(t *testing.T, n *node, tool, input string) <-chan gate.Decision {
	t.Helper()
	return askGateAs(t, n, "a", tool, input)
}

// askGateAs is askGate from agent's hook.
func askGateAs(t *testing.T, n *node, agent, tool, input string) <-chan gate.Decision {
	t.Helper()
	out := make(chan gate.Decision, 1)
	go func() {
		d, err := gate.Ask(context.Background(), n.gateSock, gate.Call{Token: n.agentToken(agent), Tool: tool, Input: json.RawMessage(input)})
		if err != nil {
			n.askMu.Lock()
			n.askErrs = append(n.askErrs, fmt.Errorf("asking the gate about %s: %w", tool, err))
			n.askMu.Unlock()
		}
		out <- d
	}()
	return out
}

// nextQuestion reads the stream until the gate's question arrives and returns
// its id.
func nextQuestion(t *testing.T, n *node) string {
	t.Helper()
	for {
		m := n.next(t)
		if m.Kind != "system_event" || m.Sender != "pao" {
			continue
		}
		require.Contains(t, m.Text, "/pao allow ")
		i := strings.Index(m.Text, "/pao allow ")
		return strings.Fields(m.Text[i+len("/pao allow "):])[0]
	}
}

func decisionWithin(t *testing.T, ch <-chan gate.Decision) gate.Decision {
	t.Helper()
	select {
	case d := <-ch:
		return d
	case <-time.After(10 * time.Second):
		t.Fatal("the gate did not decide")
		return gate.Decision{}
	}
}

func TestEndToEndGateAsksTheOperatorAndAbidesByTheAnswer(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()

	// A read needs no question.
	d := decisionWithin(t, askGate(t, n, "Read", `{"file_path":"/x"}`))
	assert.True(t, d.Allow, d.Reason)

	// An action no rule covers is held until the operator answers: allow.
	res := askGate(t, n, "Bash", `{"command":"make"}`)
	id := nextQuestion(t, n)
	select {
	case <-res:
		t.Fatal("the hook must stay blocked until the operator answers")
	case <-time.After(150 * time.Millisecond):
	}
	require.NoError(t, n.client.Decide(ctx, id, "allow", ""))
	d = decisionWithin(t, res)
	assert.True(t, d.Allow)
	assert.Equal(t, "operator", d.Via)

	// Deny, with a reason the agent is shown.
	res = askGate(t, n, "Bash", `{"command":"rm -rf /"}`)
	id = nextQuestion(t, n)
	require.NoError(t, n.client.Decide(ctx, id, "deny", "not on this box"))
	d = decisionWithin(t, res)
	assert.False(t, d.Allow)
	assert.Equal(t, "not on this box", d.Reason)

	// A late answer to a question already decided is refused.
	err := n.client.Decide(ctx, id, "allow", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "404")
}

func TestEndToEndAlwaysWritesTheApprovalBackIntoThePolicy(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()

	res := askGate(t, n, "Bash", `{"command":"make test"}`)
	id := nextQuestion(t, n)
	require.NoError(t, n.client.Decide(ctx, id, "always", ""))
	assert.True(t, decisionWithin(t, res).Allow)

	// The same action is now covered without the operator.
	d := decisionWithin(t, askGate(t, n, "Bash", `{"command":"make test"}`))
	assert.True(t, d.Allow)
	assert.Equal(t, "rule", d.Via)

	// A different action still asks.
	res = askGate(t, n, "Bash", `{"command":"make test && rm -rf /"}`)
	id = nextQuestion(t, n)
	require.NoError(t, n.client.Decide(ctx, id, "deny", ""))
	assert.False(t, decisionWithin(t, res).Allow)

	b, err := os.ReadFile(filepath.Join(n.stateDir, "policy.json"))
	require.NoError(t, err)
	assert.Contains(t, string(b), `"binary": "make"`, "remembered as the command's components")
	assert.NotContains(t, string(b), `"match"`)
	assert.Contains(t, string(b), `"source": "operator"`)
}

func TestAgentsDoNotInheritTheOperatorsToken(t *testing.T) {
	t.Setenv("PAO_TEST_NODE_TOKEN", "operator-secret")
	n := startNodeWith(t, map[string]string{"a": reportToken}, func(_, _ string, cfg *testConfig) {
		cfg.Orchestrator.TokenEnv = "PAO_TEST_NODE_TOKEN"
	})

	_, err := n.client.Post(context.Background(), "human", "hi", "name", "a")
	require.NoError(t, err)

	got := n.next(t)
	assert.Equal(t, "token=[]", got.Text, "the variable the node's token came from is not in the agent's environment")
	assert.NotContains(t, got.Text, "operator-secret")
}

func TestAnAgentGetsItsTokenWithoutItOnAnyCommandLine(t *testing.T) {
	t.Setenv("REPORT_AGENT_TOKEN", "1")
	n := startNode(t, map[string]string{"a": ""})
	_, err := n.client.Post(context.Background(), "human", "hi", "name", "a")
	require.NoError(t, err)
	n.next(t)

	file := filepath.Join(n.stateDir, "agent-tokens", "a")
	info, err := os.Stat(file)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "readable by the node user alone")
	dirInfo, err := os.Stat(filepath.Dir(file))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())

	want, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Regexp(t, `^[0-9a-f]{64}$`, string(want))
	got, err := os.ReadFile(filepath.Join(n.dir, "transcripts", "a.jsonl.token"))
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got), "the agent starts with its token in its environment")

	procs, err := filepath.Glob("/proc/[0-9]*/cmdline")
	require.NoError(t, err)
	require.NotEmpty(t, procs)
	for _, p := range procs {
		b, err := os.ReadFile(p)
		if err != nil {
			continue // gone, or another user's
		}
		assert.NotContains(t, string(b), string(want), "%s carries the token on its command line", p)
	}
	out, err := exec.Command("tmux", "-L", n.sock, "show-environment", "-t", "=pao-a").CombinedOutput()
	require.NoError(t, err, string(out))
	assert.NotContains(t, string(out), string(want), "nor the session's environment, which the multiplexer was given on its command line")
}

func TestAStoppedAgentsTokenIsGone(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	_, err := n.client.Post(context.Background(), "human", "hi", "name", "a")
	require.NoError(t, err)
	n.next(t)
	file := filepath.Join(n.stateDir, "agent-tokens", "a")
	require.FileExists(t, file)
	require.NoError(t, n.client.AgentAction(context.Background(), "a", "stop"))
	assert.NoFileExists(t, file)
}

func TestWithTheNodesDefaultPrefixTheAgentReadsTheTextAloneAndAProfileMaySayOtherwise(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": "", "b": ""}, func(_, _ string, cfg *testConfig) {
		cfg.Orchestrator.MessagePrefix = core.PrefixOff
		for i := range cfg.Profiles {
			if cfg.Profiles[i].Name == "b" {
				cfg.Profiles[i].MessagePrefix = core.PrefixChannel
			}
		}
	})
	ctx := context.Background()
	_, err := n.client.Post(ctx, "human", "hello there", "name", "a")
	require.NoError(t, err)
	assert.Equal(t, "echo: hello there", n.next(t).Text, "no sender before it")
	_, err = n.client.Post(ctx, "human", "hello b", "name", "b")
	require.NoError(t, err)
	assert.Equal(t, "echo: [human@local]: hello b", n.next(t).Text, "its own setting, naming the channel it came in on")
}

func TestTheGateHookAnswersBeforeTheBackendStopsWaitingForIt(t *testing.T) {
	l, err := backendLaunch(15 * time.Minute)
	require.NoError(t, err)
	_, within, ok := strings.Cut(l.Hook, " hook --within=")
	require.True(t, ok, l.Hook)
	d, err := time.ParseDuration(within)
	require.NoError(t, err)
	assert.Greater(t, d, 15*time.Minute, "it outlasts the operator's time to answer")
	assert.Less(t, d, l.HookTimeout, "and answers before the backend gives up on it, which would let the call through")
}

func TestFollowerShutdown(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	f := &followers{
		ctx: t.Context(), seen: make(map[string]context.CancelFunc),
		watch: func(ctx context.Context, p core.Profile) {
			if p.Name != "running" {
				t.Errorf("started a late watcher for %s", p.Name)
				return
			}
			close(started)
			<-ctx.Done()
			close(stopped)
		},
	}
	p := core.Profile{Name: "running", Transcript: core.Transcript{Path: filepath.Join(t.TempDir(), "rollout.jsonl")}}
	f.Follow(p)
	<-started
	f.shutdown()
	select {
	case <-stopped:
	default:
		t.Fatal("shutdown returned with a watcher still running")
	}
	p.Name = "late"
	f.Follow(p)
	require.Empty(t, f.seen)
}

// agentToken is agent's token as pao handed it to its session, which the gate hook
// sends: it waits a while for a session still starting, and is empty for an
// agent pao started none for.
func (n *node) agentToken(agent string) string {
	path := filepath.Join(n.stateDir, "agent-tokens", agent)
	if _, err := os.Stat(path); err != nil {
		// A configured agent not yet up is started, as a hook only ever runs
		// in a live session.
		_ = n.client.AgentAction(context.Background(), agent, "start")
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		b, err := os.ReadFile(filepath.Join(n.stateDir, "agent-tokens", agent))
		if err == nil || time.Now().After(deadline) {
			return string(b)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// testServerEnvKept is what a test node's agents' tmux server keeps: what pao
// keeps, and the variables the tests' stand-in harnesses read from it.
func testServerEnvKept(name string) bool {
	return paneEnvKept(name) || name == "OPENAI_API_KEY" || name == "REPORT_AGENT_TOKEN"
}
