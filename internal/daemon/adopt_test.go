package daemon

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/msgstore"
)

// noticesAfterStop stops the node and returns the text of every notice pao
// stored, oldest first. A notice sent at start can go out before a test's
// stream is open again, so it is read from the store.
func noticesAfterStop(t *testing.T, n *node) []string {
	t.Helper()
	n.stop(t)
	store, err := msgstore.Open(filepath.Join(n.stateDir, "messages.db"), n.cfg.Orchestrator.MessageWindow)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	var out []string
	for i := 1; i <= n.cfg.Orchestrator.MessageWindow; i++ {
		m, err := store.Get(fmt.Sprintf("m%d", i))
		if err != nil {
			continue
		}
		if m.Kind == core.MessageSystemEvent {
			out = append(out, m.Text)
		}
	}
	return out
}

func TestARestartedPaoTakesBackARunningAgentAsItWas(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *testConfig) {
		cfg.Orchestrator.Temp.UnusedAfter = time.Nanosecond
		cfg.Orchestrator.Temp.IdleAfter = time.Nanosecond
	})
	_, err := n.client.Post(context.Background(), "human", "hi", "name", "a")
	require.NoError(t, err)
	assert.Equal(t, "echo: [human]: hi", n.next(t).Text)
	pid := panePID(t, n, "a")
	token := agentToken(t, n, "a")

	n.restart(t)

	a, ok := nodeAgent(t, n, "a")
	require.True(t, ok)
	assert.Equal(t, "unused", a.Flag, "an adopted session is judged by its launch record, as every agent is, until its next delivery")

	assert.Equal(t, pid, panePID(t, n, "a"), "the agent was not started again")
	assert.Equal(t, token, agentToken(t, n, "a"), "it keeps the token it was started with")
	assert.Equal(t, http.StatusOK, mcpStatus(t, n.url, token), "and pao accepts its calls with it")

	_, err = n.client.Post(context.Background(), "human", "again", "name", "a")
	require.NoError(t, err)
	assert.Equal(t, "echo: [human]: again", n.next(t).Text, "its transcript is followed from where it stood, nothing replayed")

	require.NoError(t, n.client.AgentAction(context.Background(), "a", "start"))
	assert.Equal(t, pid, panePID(t, n, "a"), "pao counts it as running: a start leaves it be")
}

func TestASessionPaoHasNoRecordOfIsReportedAndLeftRunning(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	out, err := exec.Command("tmux", "-L", n.sock, "new-session", "-d", "-s", "pao-ghost", "sleep 60").CombinedOutput()
	require.NoError(t, err, string(out))
	stale := filepath.Join(n.stateDir, "agent-tokens", "ghost")
	require.NoError(t, os.WriteFile(stale, []byte(strings.Repeat("ab", 32)), 0o600))

	n.restart(t)

	_, err = exec.Command("tmux", "-L", n.sock, "has-session", "-t", "=pao-ghost").CombinedOutput()
	assert.NoError(t, err, "left running, never killed")
	assert.NoFileExists(t, stale, "a token of no agent pao took back is let go")
	notices := strings.Join(noticesAfterStop(t, n), "\n")
	assert.Contains(t, notices, "could not take back")
	assert.Contains(t, notices, ": ghost.", "the operator is told which session")
}

func TestAnAgentTakenBackWithoutItsTokenIsCalledOut(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	_, err := n.client.Post(context.Background(), "human", "hi", "name", "a")
	require.NoError(t, err)
	n.next(t)
	token := agentToken(t, n, "a")
	pid := panePID(t, n, "a")
	require.NoError(t, os.Remove(filepath.Join(n.stateDir, "agent-tokens", "a")))

	n.restart(t)

	assert.Equal(t, pid, panePID(t, n, "a"), "still taken back, not started again")
	assert.Equal(t, http.StatusUnauthorized, mcpStatus(t, n.url, token), "a token pao no longer holds is refused")
	assert.Contains(t, strings.Join(noticesAfterStop(t, n), "\n"), "without its token, so its calls to pao are refused until it is restarted: a.", "and the operator is told")
}

// fakeFollow records the agents whose transcripts are followed.
type fakeFollow struct{ started []string }

func (f *fakeFollow) Follow(p core.Profile) { f.started = append(f.started, p.Name) }

// fakeRecords is the records of a set of launched agents, by name.
type fakeRecords map[string]core.Profile

func (f fakeRecords) Restore(name string) (core.Profile, bool, error) {
	p, ok := f[name]
	return p, ok, nil
}

type fakeTokens map[string]string

func (f fakeTokens) Restore(agent, token string) { f[agent] = token }

func TestAdoptionTakesBackOnlyRecordedAgentsWithALiveSession(t *testing.T) {
	files := egress.AgentTokenFiles{Dir: t.TempDir()}
	tok := strings.Repeat("cd", 32)
	require.NoError(t, files.Write("a", tok))
	require.NoError(t, files.Write("ghost", tok))
	follow, tokens := &fakeFollow{}, fakeTokens{}
	var running []string
	found, err := adopter{
		sessions: func(context.Context) ([]string, error) { return []string{"ghost", "b", "a"}, nil },
		tokens:   tokens,
		files:    files,
		follow:   follow,
		running:  func(a string) error { running = append(running, a); return nil },
		temps:    fakeRecords{"a": {Name: "a"}, "b": {Name: "b"}, "c": {Name: "c"}},
	}.adopt(context.Background())
	require.NoError(t, err)

	assert.Equal(t, []string{"a", "b"}, found.adopted, "recorded agents with a session; c has none")
	assert.Equal(t, []string{"b"}, found.tokenless)
	assert.Equal(t, []string{"a", "b"}, found.stale, "every agent taken back: no MCP session outlives the process")
	assert.Equal(t, []string{"ghost"}, found.unknown, "a session of no recorded agent")
	assert.ElementsMatch(t, []string{"a", "b"}, follow.started)
	assert.ElementsMatch(t, []string{"a", "b"}, running)
	assert.Equal(t, fakeTokens{"a": tok}, tokens, "a token is restored only from the agent's own file")
	assert.Equal(t, map[string]bool{"a": true}, found.keep())

	notice := found.notice()
	assert.Contains(t, notice, "link to pao's tools was held by the old process")
	assert.Contains(t, notice, "until it is restarted: a, b.")
	assert.Contains(t, notice, "without its token")
	assert.Contains(t, notice, ": b.")
	assert.Contains(t, notice, "could not take back")
	assert.Contains(t, notice, ": ghost.")
	assert.Contains(t, notice, "Left by a restart")
	assert.Empty(t, adoption{}.notice(), "a start that found nothing running tells no one")
}

func TestATokenFileThatHoldsNoTokenIsNotRestored(t *testing.T) {
	files := egress.AgentTokenFiles{Dir: t.TempDir()}
	require.NoError(t, os.WriteFile(files.Path("a"), []byte("not a token"), 0o600))
	tokens := fakeTokens{}
	found, err := adopter{
		sessions: func(context.Context) ([]string, error) { return []string{"a"}, nil },
		tokens:   tokens, files: files, follow: &fakeFollow{},
		running: func(string) error { return nil },
		temps:   fakeRecords{"a": {Name: "a"}},
	}.adopt(context.Background())
	require.NoError(t, err)
	assert.Empty(t, tokens)
	assert.Equal(t, []string{"a"}, found.tokenless)
}

func TestPruneKeepsOnlyTheNamedTokens(t *testing.T) {
	files := egress.AgentTokenFiles{Dir: t.TempDir()}
	require.NoError(t, files.Write("a", "x"))
	require.NoError(t, files.Write("b", "y"))
	require.NoError(t, files.Prune(map[string]bool{"a": true}))
	assert.FileExists(t, files.Path("a"))
	assert.NoFileExists(t, files.Path("b"))
}

func TestARestartAskedOfTheNodeStopsItGracefullyForTheCallerToStartAgain(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	_, err := n.client.Post(context.Background(), "human", "hi", "name", "a")
	require.NoError(t, err)
	n.next(t)
	pid := panePID(t, n, "a")

	require.NoError(t, n.client.RestartNode(context.Background()))
	select {
	case err := <-n.done:
		assert.ErrorIs(t, err, ErrRestart)
	case <-time.After(10 * time.Second):
		t.Fatal("the node did not stop")
	}
	n.cancel, n.done = nil, make(chan error, 1)
	n.streamWG.Wait()
	n.run(t)
	assert.Equal(t, pid, panePID(t, n, "a"), "the agent ran on through the restart")
}

func TestAdoptionLeavesUnreadySessionUnknown(t *testing.T) {
	files := egress.AgentTokenFiles{Dir: t.TempDir()}
	require.NoError(t, files.Write("a", strings.Repeat("cd", 32)))
	follow, tokens := &fakeFollow{}, fakeTokens{}
	found, err := adopter{
		sessions: func(context.Context) ([]string, error) { return []string{"a"}, nil },
		ready:    func(core.Profile) bool { return false },
		tokens:   tokens,
		files:    files,
		follow:   follow,
		running:  func(string) error { t.Error("unready agent marked running"); return nil },
		temps:    fakeRecords{"a": {Name: "a"}},
	}.adopt(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, found.unknown)
	assert.Empty(t, found.adopted)
	assert.Empty(t, follow.started)
	assert.Empty(t, tokens)
}

// TestRestartDoesNotReassignLiveSession pins that a live session is taken back
// only by the agent it was started for: one whose record now names another
// user or workdir is left running, refused, and restarted only when asked.
func TestRestartDoesNotReassignLiveSession(t *testing.T) {
	for _, change := range []string{"owner", "workdir"} {
		t.Run(change, func(t *testing.T) {
			n := startNode(t, map[string]string{"a": ""})
			ctx := t.Context()
			require.NoError(t, n.client.AgentAction(ctx, "a", "start"))
			pid := panePID(t, n, "a")
			token := agentToken(t, n, "a")
			if change == "owner" {
				require.NoError(t, n.client.AddSubject(ctx, "bob"))
			}
			n.stop(t)
			n.editRecord(t, "a", func(p *core.Profile) {
				switch change {
				case "owner":
					p.User = "bob"
					p.Tags = []string{"team", "bob"}
				case "workdir":
					p.Workdir = t.TempDir()
				}
			})
			n.runAt(t, strings.TrimPrefix(n.url, "http://"))
			assert.Equal(t, http.StatusUnauthorized, mcpStatus(t, n.url, token))
			assert.ErrorContains(t, n.client.AgentAction(ctx, "a", "start"), "session")
			rep, err := n.client.Post(ctx, "human", "new work", "name", "a")
			require.NoError(t, err)
			require.Len(t, rep.Results, 1)
			assert.Contains(t, rep.Results[0].Error, "session")
			assert.Equal(t, pid, panePID(t, n, "a"))
			require.NoError(t, n.client.AgentAction(ctx, "a", "restart"))
			assert.NotEqual(t, pid, panePID(t, n, "a"))
			assert.NotEqual(t, token, agentToken(t, n, "a"))
		})
	}
}

func TestSessionLabelFollowsAccountAndWorkspace(t *testing.T) {
	p := core.Profile{Name: "research", Account: "owner", WorkspaceID: "one"}
	label := sessionLabel(p)
	p.Startup.Command = "updated"
	assert.Equal(t, label, sessionLabel(p), "startup edits wait for an explicit restart")
	p.LoginOwner = "alice"
	assert.NotEqual(t, label, sessionLabel(p))
	p.LoginOwner = ""
	p.Account = "second"
	assert.NotEqual(t, label, sessionLabel(p))
	p.Account, p.WorkspaceID = "owner", "two"
	assert.NotEqual(t, label, sessionLabel(p))
}
