package daemon

import (
	"context"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
)

const stuckAgent = `sh -c "echo please log in to continue; exec cat"`

// panePID is the process id of the agent's pane, which changes when the session is
// started again.
func panePID(t *testing.T, n *node, name string) string {
	t.Helper()
	out, err := exec.Command("tmux", "-L", n.sock, "list-panes", "-t", "=pao-"+name, "-F", "#{pane_pid}").Output()
	require.NoError(t, err, "no session for %s", name)
	return strings.TrimSpace(string(out))
}

func TestTheOperatorStartsStopsAndRestartsAnAgentOnThisNode(t *testing.T) {
	n := startNode(t, map[string]string{"bee": ""})
	ctx := context.Background()
	require.False(t, tmuxHasSession(t, n, "bee"), "an agent starts with its first message")

	require.NoError(t, n.client.AgentAction(ctx, "bee", "start"))
	require.True(t, tmuxHasSession(t, n, "bee"))
	info, err := n.client.Node(ctx)
	require.NoError(t, err)
	require.Len(t, info.Agents, 1)
	assert.Equal(t, "writer", info.Agents[0].Profile)
	assert.Equal(t, "active", info.Agents[0].Flag)
	assert.False(t, info.Agents[0].LastActivity.IsZero())
	first := panePID(t, n, "bee")
	require.NoError(t, n.client.AgentAction(ctx, "bee", "start"), "starting a running agent is not an error")
	assert.Equal(t, first, panePID(t, n, "bee"), "and does not start it twice")

	require.NoError(t, n.client.AgentAction(ctx, "bee", "restart"))
	second := panePID(t, n, "bee")
	assert.NotEqual(t, first, second, "a restart is a new session")
	assert.Equal(t, "Agent restarted with a fresh session. Earlier conversation is not carried over.", n.next(t).Text, "and its channel is told")

	require.NoError(t, n.client.AgentAction(ctx, "bee", "stop"))
	assert.False(t, tmuxHasSession(t, n, "bee"))
	info, err = n.client.Node(ctx)
	require.NoError(t, err)
	require.Len(t, info.Agents, 1)
	assert.Equal(t, "stopped", info.Agents[0].Flag)

	rep, err := n.client.Post(ctx, "human", "back", "name", "bee")
	require.NoError(t, err)
	assert.True(t, rep.Results[0].Launched, "the next message starts it again")
	assert.Equal(t, "echo: [human]: back", n.next(t).Text)
}

func TestAnAgentActionThatCannotBeDoneIsRefusedWithAReason(t *testing.T) {
	n := startNode(t, map[string]string{"bee": ""})
	ctx := context.Background()

	for _, c := range []struct {
		name, agent, action, code, words string
	}{
		{"unknown", "ghost", "start", "404", `no agent "ghost"`},
		{"unknown stop", "ghost", "stop", "404", "no agent"},
		{"no such action", "bee", "explode", "404", "start, stop or restart"},
	} {
		err := n.client.AgentAction(ctx, c.agent, c.action)
		require.Error(t, err, c.name)
		assert.Contains(t, err.Error(), c.code, c.name)
		assert.Contains(t, err.Error(), c.words, c.name)
	}
}

// TestTheOperatorStopsRestartsAndCollectsAnAgentItLaunched: an agent the
// operator launched has restart, stop and end, and a collect of its stopped
// home that ends nothing (ADR-0121 point 3).
func TestTheOperatorStopsRestartsAndCollectsAnAgentItLaunched(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{})
	ctx := context.Background()
	_, err := n.client.Spawn(ctx, "fake", "tmp-a", "")
	require.NoError(t, err)
	first := panePID(t, n, "tmp-a")

	require.NoError(t, n.client.AgentAction(ctx, "tmp-a", "restart"))
	assert.NotEqual(t, first, panePID(t, n, "tmp-a"), "a restart is a new session")

	_, err = n.client.Collect(ctx, "tmp-a")
	require.Error(t, err, "a running agent is not collected")
	assert.Contains(t, err.Error(), "stop it first")

	require.NoError(t, n.client.AgentAction(ctx, "tmp-a", "stop"))
	assert.False(t, tmuxHasSession(t, n, "tmp-a"))
	m, err := n.client.Collect(ctx, "tmp-a")
	require.NoError(t, err)
	assert.NotEmpty(t, m.ID)

	agents, err := n.client.Agents(ctx)
	require.NoError(t, err)
	assert.True(t, slices.ContainsFunc(agents, func(a apitypes.AgentJSON) bool { return a.Name == "tmp-a" }), "collecting ended nothing")

	require.NoError(t, n.client.AgentAction(ctx, "tmp-a", "start"))
	assert.True(t, tmuxHasSession(t, n, "tmp-a"), "a stopped agent starts again, in the home it kept")
}

func TestAnAgentThatIsStartedButNeverReadyIsReportedAndStaysStoppable(t *testing.T) {
	n := startNode(t, map[string]string{"stuck": stuckAgent})
	ctx := context.Background()

	err := n.client.AgentAction(ctx, "stuck", "start")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "502")
	assert.Contains(t, n.next(t).Text, "not ready", "the operator is shown its pane, as for any agent")
	assert.True(t, tmuxHasSession(t, n, "stuck"), "it exists, so it can be inspected")
	require.NoError(t, n.client.AgentAction(ctx, "stuck", "stop"))
	assert.False(t, tmuxHasSession(t, n, "stuck"))
}

func TestTheAgentActionRouteNeedsTheToken(t *testing.T) {
	n := startNode(t, map[string]string{"bee": ""})
	for _, auth := range []string{"", "Bearer wrong", token} {
		req, err := http.NewRequest("POST", n.url+"/v1/agents/bee/start", nil)
		require.NoError(t, err)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "with %q", auth)
	}
	assert.False(t, tmuxHasSession(t, n, "bee"), "nothing started")
}

func TestATemplatesPromptAnswersAQuestionItsBackendStopsAt(t *testing.T) {
	const question = `sh -c 'echo Choose the text style that looks best with your terminal; read x; echo "READY>"; exec sleep 300' sh`
	for name, prompts := range map[string][]core.StartPrompt{
		"answered":   {{About: "choose the theme", Match: "Choose the text style that looks best", Keys: []string{"Enter"}, Tries: 2}},
		"unanswered": nil,
	} {
		t.Run(name, func(t *testing.T) {
			n := startNodeWith(t, map[string]string{"bee": question}, func(_, _ string, cfg *testConfig) {
				cfg.Profiles[0].Prompts = prompts
				cfg.Profiles[0].Startup.ReadyTimeout = 3 * time.Second
			})
			err := n.client.AgentAction(context.Background(), "bee", "start")
			if prompts == nil {
				require.Error(t, err, "the question is never answered, so it never becomes ready")
				return
			}
			require.NoError(t, err, "the template's prompt answered it")
		})
	}
}

func TestATasksOneOffHasEndOnly(t *testing.T) {
	oneOff := registry.AgentView{Info: registry.TempInfo{OneOff: true}}
	launched := registry.AgentView{Info: registry.TempInfo{Launcher: "operator"}}
	for _, verb := range []string{"started", "stopped", "restarted"} {
		err := refuseOneOff("t1", oneOff, verb)
		require.ErrorIs(t, err, errOneOff, verb)
		assert.Contains(t, err.Error(), "end only", verb)
		assert.Contains(t, err.Error(), verb)
		assert.NoError(t, refuseOneOff("t1", launched, verb), "an agent the operator launched is "+verb)
	}
}

type restartProbe struct {
	launchErr error
	launched  core.Profile
	core.SessionControl
	events []string
}

func (*restartProbe) Alive(context.Context, string) bool { return true }
func (s *restartProbe) Kill(_ context.Context, p core.Profile) error {
	s.events = append(s.events, "kill "+p.Name)
	return nil
}
func (s *restartProbe) Stop(name string) { s.events = append(s.events, "stop following "+name) }
func (s *restartProbe) Launch(_ context.Context, p core.Profile) error {
	s.launched = p
	s.events = append(s.events, "launch "+p.Name)
	return s.launchErr
}

func TestRestartSessionForOneOff(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "task-1"}, registry.TempInfo{OneOff: true}))
	require.NoError(t, reg.SetState("task-1", core.Running))
	probe := &restartProbe{}
	l := lifecycle{reg: reg, plane: probe, follow: probe, router: route.New(reg, probe, nil)}
	require.ErrorIs(t, l.Restart(t.Context(), "task-1"), errOneOff)
	l.session = func(core.Profile) (string, error) { return "conversation", nil }
	require.ErrorIs(t, l.Resume(t.Context(), "task-1"), errOneOff)
	require.Empty(t, probe.events)
	require.NoError(t, l.restartSession(t.Context(), "task-1"))
	assert.Equal(t, []string{"kill task-1", "stop following task-1", "launch task-1"}, probe.events)
}

func TestBrowserStartReportsPendingAndKeepsTimedOutSessionStoppable(t *testing.T) {
	n := startNodeWith(t, map[string]string{"stuck": stuckAgent}, func(_, _ string, c *testConfig) {
		c.Profiles[0].Startup.ReadyTimeout = 2 * time.Second
	})
	ctx := t.Context()
	start := func() {
		req, err := http.NewRequestWithContext(ctx, "POST", n.url+"/v1/agents/stuck/start?wait=false", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = res.Body.Close()
		require.Equal(t, http.StatusAccepted, res.StatusCode)
	}
	start()
	require.Eventually(t, func() bool {
		info, err := n.client.Node(ctx)
		return err == nil && info.Agents[0].Starting && info.Agents[0].SessionPending
	}, time.Second, 20*time.Millisecond)
	start()
	require.Eventually(t, func() bool {
		info, err := n.client.Node(ctx)
		return err == nil && !info.Agents[0].Starting && info.Agents[0].SessionPending && strings.Contains(info.Agents[0].StartError, "not ready")
	}, 4*time.Second, 30*time.Millisecond)
	require.NoError(t, n.client.AgentAction(ctx, "stuck", "stop"))
	info, err := n.client.Node(ctx)
	require.NoError(t, err)
	assert.False(t, info.Agents[0].SessionPending)
	assert.Empty(t, info.Agents[0].StartError)
}

func TestRunningStateClearsOnlyObservedStartFailure(t *testing.T) {
	failed := &startResult{done: true, problem: "timeout"}
	s := &startTracker{entries: map[string]*startResult{"bee": failed}}
	a := lifecycleAPI{starts: s}
	running := func() apitypes.NodeJSON {
		return apitypes.NodeJSON{Agents: []apitypes.NodeAgentJSON{{Name: "bee", State: "running"}}}
	}
	a.withStarts(running)()
	require.Empty(t, s.entries)
	s.entries["bee"] = failed
	next := &startResult{done: true, problem: "retry failed"}
	a.withStarts(func() apitypes.NodeJSON {
		s.entries["bee"] = next
		return running()
	})()
	require.Same(t, next, s.entries["bee"])
}

func TestResumeChecksBeforeStoppingAndKeepsFollower(t *testing.T) {
	reg := registry.New()
	p := core.Profile{Name: "agent", Tags: []string{"team"}, Workdir: t.TempDir()}
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{}))
	require.NoError(t, reg.SetState(p.Name, core.Running))
	probe := &restartProbe{}
	l := lifecycle{reg: reg, plane: probe, follow: probe, router: route.New(reg, probe, nil)}
	l.session = func(core.Profile) (string, error) { return "", apitypes.ErrConflict }
	require.ErrorIs(t, l.Resume(t.Context(), p.Name), apitypes.ErrConflict)
	require.Empty(t, probe.events)
	l.session = func(core.Profile) (string, error) { return "conversation", nil }
	require.NoError(t, l.Resume(t.Context(), p.Name))
	require.Equal(t, []string{"kill agent", "launch agent"}, probe.events)
	current, state, _ := reg.Lookup(p.Name)
	require.Equal(t, core.Running, state)
	require.Equal(t, p, current)
	p.ResumeID = "conversation"
	require.Equal(t, p, probe.launched)
}

func TestALaunchedAgentOffersResumeAndKeepsItsLaunch(t *testing.T) {
	reg := registry.New()
	p := core.Profile{Name: "agent", Workdir: t.TempDir(), Tags: []string{"team"}}
	info := registry.TempInfo{Launcher: "operator", Profile: "template", Channel: "local"}
	require.NoError(t, reg.AddTemp(p, info))
	require.NoError(t, reg.SetState(p.Name, core.Running))
	probe := &restartProbe{}
	id := ""
	life := lifecycle{
		reg: reg, plane: probe, follow: probe, router: route.New(reg, probe, nil),
		session: func(core.Profile) (string, error) { return id, nil },
	}
	api := lifecycleAPI{starts: &startTracker{}, life: life}
	view := api.withStarts(func() apitypes.NodeJSON {
		return apitypes.NodeJSON{Agents: []apitypes.NodeAgentJSON{{Name: p.Name, State: "running"}}}
	})
	require.False(t, view().Agents[0].CanResume)
	require.Error(t, api.Resume(t.Context(), access.Operator, p.Name))
	require.Empty(t, probe.events)
	id = "conversation"
	require.True(t, view().Agents[0].CanResume)
	require.NoError(t, api.Resume(t.Context(), access.Operator, p.Name))
	require.Equal(t, []string{"kill agent", "launch agent"}, probe.events)
	current, ok := reg.TempOf(p.Name)
	require.True(t, ok)
	require.Equal(t, core.Running, current.State)
	require.Equal(t, info, current.Info)
	require.Equal(t, p, current.Profile)
	p.ResumeID = id
	require.Equal(t, p, probe.launched)
}

func TestRestartChatAfterReadiness(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "agent"}, registry.TempInfo{}))
	require.NoError(t, reg.SetState("agent", core.Running))
	probe := &restartProbe{}
	l := lifecycle{reg: reg, plane: probe, follow: probe, router: route.New(reg, probe, nil)}
	l.session = func(core.Profile) (string, error) { return "conversation", nil }
	var lines []string
	l.restartChat.send = func(_ context.Context, name, line string) error {
		require.Equal(t, "agent", name)
		_, state, _ := reg.Lookup(name)
		require.Equal(t, core.Running, state)
		lines = append(lines, line)
		return nil
	}
	require.NoError(t, l.Resume(t.Context(), "agent"))
	require.Equal(t, []string{"Agent restarted. The conversation continues."}, lines)
	lines = nil
	l.restartChat.held = func(string) ([]config.Mount, string, bool) {
		if probe.launched.ResumeID != "" {
			return []config.Mount{{At: "old", Folder: "private"}}, "", true
		}
		return []config.Mount{{At: "new"}}, "", true
	}
	require.NoError(t, l.Restart(t.Context(), "agent"))
	require.Equal(t, []string{"Agent restarted with a fresh session. Earlier conversation is not carried over. Mounts updated: added new, removed old."}, lines)
	lines = nil
	probe.launchErr = apitypes.ErrConflict
	require.Error(t, l.Resume(t.Context(), "agent"))
	require.Error(t, l.Restart(t.Context(), "agent"))
	assert.Empty(t, lines)
}
