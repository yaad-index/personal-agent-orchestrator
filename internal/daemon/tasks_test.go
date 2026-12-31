package daemon

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/claudecode"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

func TestTheOperatorCreatesListsAndReadsTasksOnTheNode(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *testConfig) {
		cfg.Orchestrator.Secrets = []config.Secret{{Name: "report-api", Env: "PAO_TEST_REPORT_SECRET"}}
	})
	ctx := context.Background()

	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "writer",
		Title: "Weekly report", Description: "Write the weekly report.", Done: "It is posted.", Tags: []string{"team"},
		Attachments: task.Attachments{Secret: "report-api"}, StillAsk: true,
	})
	require.NoError(t, err)
	assert.Equal(t, task.Open, created.Status)
	assert.True(t, created.StillAsk, "the operator's choice to watch it is kept")
	assert.Equal(t, "operator", created.Owner)
	assert.Equal(t, task.FolderOpen, created.Folder)
	assert.FileExists(t, filepath.Join(n.stateDir, "tasks", "open", created.ID+".yaml"), "a task is a file in the node's state")

	_, err = n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "writer", Title: "x", Description: "y", Done: "z"})
	assert.ErrorContains(t, err, "400")
	assert.ErrorContains(t, err, "at least one tag")

	list, err := n.client.Tasks(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, created.ID, list[0].ID)

	got, err := n.client.Task(ctx, created.ID)
	require.NoError(t, err)
	// Dispatch may have noted why it waits (the agent names no account): the
	// task is otherwise what was created.
	got.Log, got.Updated = nil, created.Updated
	assert.Equal(t, created, got)
	_, err = n.client.Task(ctx, "t-20991231-000000-000000")
	assert.ErrorContains(t, err, "404")
	_, err = n.client.Task(ctx, "../grants")
	assert.ErrorContains(t, err, "404")

	// Over MCP the operator sees the same task, and may make one from it.
	op := mcpSession(t, n, token)
	listed := mcpCall[struct{ Tasks []mcpsrv.TaskInfo }](t, op, mcpsrv.ToolListTasks, nil)
	require.Len(t, listed.Tasks, 1)
	assert.Equal(t, created.ID, listed.Tasks[0].ID)
	child := mcpCall[struct{ Task mcpsrv.TaskInfo }](t, op, mcpsrv.ToolCreateTask, map[string]any{
		"profile": "writer", "title": "Review the report", "description": "Review it.", "done": "Reviewed.", "tags": []string{"team"}, "parent": created.ID,
	})
	assert.Equal(t, created.ID, child.Task.Parent)

	// The file holds the secret's name, which is all a task ever holds.
	b, err := os.ReadFile(filepath.Join(n.stateDir, "tasks", "open", created.ID+".yaml"))
	require.NoError(t, err)
	assert.True(t, strings.Contains(string(b), "secret: report-api"))
}

func TestTheOperatorCancelsATaskWhichGoesToTheArchive(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "writer", Title: "x", Description: "y", Done: "z", Tags: []string{"team"}})
	require.NoError(t, err)

	got, err := n.client.CancelTask(ctx, created.ID, "not needed")
	require.NoError(t, err)
	assert.Equal(t, task.Canceled, got.Status)
	assert.Equal(t, task.FolderArchive, got.Folder)
	assert.FileExists(t, filepath.Join(n.stateDir, "tasks", "archive", created.ID+".yaml"))
	assert.NoFileExists(t, filepath.Join(n.stateDir, "tasks", "open", created.ID+".yaml"))
	require.NotEmpty(t, got.Log)
	assert.Equal(t, "not needed", got.Log[len(got.Log)-1].Text)

	_, err = n.client.CancelTask(ctx, created.ID, "")
	assert.ErrorContains(t, err, "400", "already over")
	_, err = n.client.CancelTask(ctx, "t-20991231-000000-000000", "")
	assert.ErrorContains(t, err, "404")
}

func TestAnOpenTaskIsDispatchedToAnAgentWithHeadroomAndTheAgentIsTold(t *testing.T) {
	no := false
	n := startNodeWith(t, map[string]string{"a": "", "b": ""}, func(_, _ string, cfg *testConfig) {
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		for i := range cfg.Profiles {
			if cfg.Profiles[i].Name == "a" {
				cfg.Profiles[i].Account = "local"
			}
		}
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()

	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "writer", Title: "Weekly report", Description: "Write it.", Done: "Posted.", Tags: []string{"team"}})
	require.NoError(t, err)
	var got local.TaskJSON
	require.Eventually(t, func() bool {
		got, err = n.client.Task(ctx, created.ID)
		return err == nil && got.Assignee != ""
	}, 10*time.Second, 20*time.Millisecond)
	assert.Equal(t, "a", got.Assignee, "b names no account, so it has no headroom")
	assert.Equal(t, task.Assigned, got.Status)

	// The agent was told: the fake agent echoes the brief's first line.
	for {
		m := n.next(t)
		if m.Sender == "a" && strings.Contains(m.Text, "You are assigned task "+created.ID) {
			break
		}
	}
}

// TestTheOperatorCommentsOnEditsAndReleasesADispatchedTask runs ADR-0072's
// acts over the operator's surface: the comment and the edit reach the agent
// working the task as labelled notices, and a release hands it back.
func TestTheOperatorCommentsOnEditsAndReleasesADispatchedTask(t *testing.T) {
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *testConfig) {
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Profiles[0].Account = "local"
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "writer", Title: "Weekly report", Description: "Write it.", Done: "Posted.", Tags: []string{"team"}})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		got, err := n.client.Task(ctx, created.ID)
		return err == nil && got.Assignee == "a"
	}, 10*time.Second, 20*time.Millisecond)
	heard := func(want string) {
		t.Helper()
		for {
			if m := n.next(t); m.Sender == "a" && strings.Contains(m.Text, want) {
				return
			}
		}
	}
	heard("You are assigned task " + created.ID)

	got, err := n.client.CommentTask(ctx, created.ID, "use the staging bucket")
	require.NoError(t, err)
	assert.Equal(t, task.EntryComment, got.Log[len(got.Log)-1].Kind)
	heard(config.DefaultNotifyLabel + " Task " + created.ID + " (Weekly report): operator commented on it.")

	desc := "Write it twice."
	got, err = n.client.EditTask(ctx, created.ID, local.EditTaskJSON{Description: &desc})
	require.NoError(t, err)
	assert.Equal(t, "Write it twice.", got.Description)
	heard(config.DefaultNotifyLabel + " Task " + created.ID + " (Weekly report): operator edited it.")
	_, err = n.client.EditTask(ctx, created.ID, local.EditTaskJSON{})
	assert.ErrorContains(t, err, "400", "an edit that changes nothing")

	_, err = n.client.AcceptTask(ctx, created.ID)
	assert.ErrorContains(t, err, "400", "the operator's own text leaves nothing to accept")
	_, err = n.client.RejectTask(ctx, created.ID, "")
	assert.ErrorContains(t, err, "400", "the operator's own text leaves nothing to reject")

	got, err = n.client.ReleaseTask(ctx, created.ID, "stuck")
	require.NoError(t, err)
	assert.Equal(t, "released from a: stuck", got.Log[len(got.Log)-1].Text)
	heard("You are assigned task " + created.ID)

	_, err = n.client.CommentTask(ctx, "t-20991231-000000-000000", "x")
	assert.ErrorContains(t, err, "404")
}

func TestTheFleetLeavesOutRemoteAgents(t *testing.T) {
	reg := registry.New()
	for _, p := range []core.Profile{{Name: "a", Tags: []string{"team"}, Account: "x"}, {Name: "b", Tags: []string{"team"}}} {
		require.NoError(t, reg.AddTemp(p, registry.TempInfo{}))
	}
	var names []string
	for _, c := range (taskFleet{reg: reg}).Candidates() {
		names = append(names, c.Name)
	}
	assert.Equal(t, []string{"a", "b"}, names)
	assert.Error(t, (taskFleet{reg: reg}).Deliver(context.Background(), "nobody", "operator", "x"))
}

// turnsFor records each message about a task delivered through the layer,
// and the owner it was for.
type turnsFor struct {
	got  []string
	fail error
}

func (f *turnsFor) DeliverForTask(_ context.Context, p core.Profile, m core.Message, owner access.Subject) []route.Result {
	f.got = append(f.got, p.Name+" for "+owner.String()+": "+m.Sender+": "+m.Text)
	return []route.Result{{Agent: p.Name, Err: f.fail}}
}

// The fleet hands pao's message about a task to the layer with the task's
// owner, so what the agent says to it is for the owner (ADR-0088). An owner
// that is no subject is the operators'.
func TestTheFleetDeliversATasksMessageForItsOwner(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "a"}, registry.TempInfo{}))
	turns := &turnsFor{}
	fleet := taskFleet{reg: reg, turns: turns}
	ctx := context.Background()
	require.NoError(t, fleet.Deliver(ctx, "a", "agent:boss", "brief"))
	require.NoError(t, fleet.Deliver(ctx, "a", "operator", "cancel"))
	require.NoError(t, fleet.Deliver(ctx, "a", "junk", "edit"))
	assert.Equal(t, []string{"a for agent:boss: pao: brief", "a for operator: pao: cancel", "a for operator: pao: edit"}, turns.got)

	turns.fail = fmt.Errorf("pane gone")
	assert.ErrorContains(t, fleet.Deliver(ctx, "a", "operator", "x"), "pane gone")
}

func TestATaskNoAgentCanRunGetsAOneOffWhichIsKilledWhenTheTaskIsOver(t *testing.T) {
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		body := strings.Replace(goodProfileYAML("fake"), "backend: claude-code\n", "backend: claude-code\naccount: local\n", 1)
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()

	// Only the profile's agents carry "temp"; the configured agent does not.
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "fake", Title: "Scratch work", Description: "Do it.", Done: "Done.", Tags: []string{"temp"}})
	require.NoError(t, err)
	var got local.TaskJSON
	require.Eventually(t, func() bool {
		got, err = n.client.Task(ctx, created.ID)
		return err == nil && got.Assignee != ""
	}, 15*time.Second, 50*time.Millisecond)
	assert.True(t, got.OneOff)
	assert.True(t, strings.HasPrefix(got.Assignee, "fake-"), got.Assignee)
	one := got.Assignee
	assert.True(t, tmuxHasSession(t, n, one), "the one-off runs")

	_, err = n.client.CancelTask(ctx, created.ID, "no longer needed")
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		got, err = n.client.Task(ctx, created.ID)
		return err == nil && got.Removed
	}, 15*time.Second, 50*time.Millisecond)
	assert.False(t, tmuxHasSession(t, n, one), "and is killed once its task is over")
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "one-off "+one+" removed; its outputs are in harvest ")
	hs, err := n.client.Harvests(ctx)
	require.NoError(t, err)
	require.Len(t, hs, 1)
	assert.Equal(t, one, hs[0].Agent)
	// The harvest is in the task's log; no one is sent a report of the kill.
	for {
		select {
		case m := <-n.events:
			assert.NotContains(t, m.Text, hs[0].ID, "the kill is reported to no one")
			continue
		case <-time.After(300 * time.Millisecond):
		}
		break
	}
}

func TestATaskWhoseOwnerHoldsNoneOfItsTagsIsPausedAndNoOneOffIsSpawned(t *testing.T) {
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		body := strings.Replace(goodProfileYAML("fake"), "backend: claude-code\n", "backend: claude-code\naccount: local\n", 1)
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	// A task owned by an agent with no grants: before a one-off would be spawned
	// for it, as that agent, the owner's hold on its tags is checked, and it
	// holds none (ADR-0060 point 3).
	id, err := task.NewID(time.Now())
	require.NoError(t, err)
	st := &task.Store{Root: filepath.Join(n.stateDir, "tasks")}
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, st.Put(task.FolderOpen, task.Task{ID: id, Title: "x", Description: "y", Done: "z", Tags: []string{"temp"}, Owner: "agent:nobody", Status: task.Open, Created: now, Updated: now}))
	require.Eventually(t, func() bool {
		got, err := n.client.Task(context.Background(), id)
		return err == nil && got.Status == task.Paused
	}, 15*time.Second, 50*time.Millisecond)
	got, err := n.client.Task(context.Background(), id)
	require.NoError(t, err)
	assert.Empty(t, got.Assignee)
	assert.Contains(t, got.Log[len(got.Log)-1].Text, `its owner agent:nobody no longer holds tag "temp"`)
	agents, err := n.client.Agents(context.Background())
	require.NoError(t, err)
	for _, a := range agents {
		assert.Equal(t, "a", a.Name, "no one-off was spawned for it")
	}
}

func paneEnv(t *testing.T, n *node, agent string) string {
	t.Helper()
	out, err := osexec.Command("tmux", "-L", n.sock, "display-message", "-p", "-t", "=pao-"+agent+":", "#{pane_pid}").Output()
	require.NoError(t, err)
	b, err := os.ReadFile("/proc/" + strings.TrimSpace(string(out)) + "/environ")
	require.NoError(t, err)
	return strings.ReplaceAll(string(b), "\x00", "\n")
}

// TestAHostlessSecretIsAFileForEachAgentCarryingItsTag pins ADR-0109 point
// 1 for a secret that names no hosts: the agent carrying its tag takes the
// task, as any task routes, and holds the value in a file of its own, named
// by its path in a variable and in the brief, never by the value.
func TestAHostlessSecretIsAFileForEachAgentCarryingItsTag(t *testing.T) {
	const value = "sk-TEST-SECRET-VALUE-0451"
	t.Setenv("PAO_TEST_REPORT_SECRET", value)
	no := false
	n := startNodeWith(t, map[string]string{"a": "", "b": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		body := strings.Replace(goodProfileYAML("fake"), "backend: claude-code\n", "backend: claude-code\naccount: local\n", 1)
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Orchestrator.Secrets = []config.Secret{{Name: "report-api", Env: "PAO_TEST_REPORT_SECRET", Tags: []string{"reports"}}}
		for i := range cfg.Profiles {
			cfg.Profiles[i].TemplateName = "fake"
			cfg.Profiles[i].Account = "local"
			if cfg.Profiles[i].Name == "a" {
				cfg.Profiles[i].Tags = append(cfg.Profiles[i].Tags, "reports")
			}
		}
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()
	_, err := n.client.Post(ctx, "human", "hello", "name", "a")
	require.NoError(t, err)
	for m := n.next(t); m.Sender != "a"; m = n.next(t) {
	}
	_, err = n.client.Post(ctx, "human", "hello", "name", "b")
	require.NoError(t, err)
	for m := n.next(t); m.Sender != "b"; m = n.next(t) {
	}
	bEnv := paneEnv(t, n, "b")
	assert.NotContains(t, bEnv, "PAO_SECRET_REPORT_API", "b carries no tag of the secret, so its environment does not name it")
	assert.NoFileExists(t, filepath.Join(n.stateDir, "run-secrets", "b", "report-api"))

	path := filepath.Join(n.stateDir, "run-secrets", "a", "report-api")
	b, err := os.ReadFile(path)
	require.NoError(t, err, "a carries reports, so it has the secret from its launch, task or not")
	assert.Equal(t, value, string(b))
	env := paneEnv(t, n, "a")
	assert.Contains(t, env, "PAO_SECRET_REPORT_API="+path+"\n", "the agent is given the path")
	assert.NotContains(t, env, value, "never the value")

	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "fake", Title: "Post the report", Description: "Post it.", Done: "Posted.", Tags: []string{"team", "reports"},
		Attachments: task.Attachments{Secret: "report-api"}})
	require.NoError(t, err)
	var got local.TaskJSON
	require.Eventually(t, func() bool {
		got, err = n.client.Task(ctx, created.ID)
		return err == nil && got.Assignee != ""
	}, 15*time.Second, 50*time.Millisecond)
	assert.Equal(t, "a", got.Assignee, "the running agent carrying its tag, not a one-off (ADR-0109 point 2)")
	// Its brief names the file, for an agent that has no shell to read a
	// variable with: the fake agent echoes each line it is given.
	for m := n.next(t); m.Sender != "a" || !strings.Contains(m.Text, "the file "+path); m = n.next(t) {
		assert.NotContains(t, m.Text, value)
	}

	// The value is in no task file.
	files, err := filepath.Glob(filepath.Join(n.stateDir, "tasks", "*", "*.yaml"))
	require.NoError(t, err)
	for _, f := range files {
		fb, err := os.ReadFile(f)
		require.NoError(t, err)
		assert.NotContains(t, string(fb), value, f)
	}
	_, err = n.client.CancelTask(ctx, created.ID, "")
	require.NoError(t, err)
	assert.FileExists(t, path, "the task's end takes nothing from an agent that still carries the tag")
}

func TestLeftoverRunSecretsAreSweptAtStart(t *testing.T) {
	var leftover string
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, _ string, cfg *testConfig) {
		leftover = filepath.Join(cfg.Orchestrator.StateDir, "run-secrets", "tmp-gone", "report-api")
		require.NoError(t, os.MkdirAll(filepath.Dir(leftover), 0o700))
		require.NoError(t, os.WriteFile(leftover, []byte("old value"), 0o600))
	})
	_ = n
	assert.NoFileExists(t, leftover)
}

func TestASecretIsResolvedFromWhatWasReadAtStartOrFromItsFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "deploy")
	require.NoError(t, os.WriteFile(f, []byte("file-value"), 0o600))
	o := config.Orchestrator{Secrets: []config.Secret{{Name: "api", Env: "X_API"}, {Name: "empty", Env: "X_EMPTY"}, {Name: "deploy", File: f}, {Name: "gone", File: filepath.Join(dir, "missing")}}}
	t.Setenv("X_API", "not-this")
	resolve := egress.ResolveSecret(o, map[string]string{"api": "env-value"})
	v, err := resolve("api")
	require.NoError(t, err)
	assert.Equal(t, "env-value", string(v), "the value read at start, not the environment as it is now")
	v, err = resolve("deploy")
	require.NoError(t, err)
	assert.Equal(t, "file-value", string(v))
	for name, want := range map[string]string{"empty": "variable X_EMPTY is empty", "gone": `secret "gone"`, "nope": `no secret named "nope"`} {
		_, err := resolve(name)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), want, name)
	}
}

func TestASecretIsWipedWhenItsOneOffFailsToStart(t *testing.T) {
	t.Setenv("PAO_TEST_REPORT_SECRET", "sk-WIPED-WHEN-SPAWN-FAILS")
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		// The profile loads, but the process never emits the readiness marker.
		// The one-off fails after the secret was put in place.
		body := strings.Replace(tempProfileYAML("@@SCRIPT@@", "broken", "NEVER_READY>", "claude-code"), "backend: claude-code\n", "backend: claude-code\naccount: local\n", 1)
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "broken.yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Orchestrator.Secrets = []config.Secret{{Name: "report-api", Env: "PAO_TEST_REPORT_SECRET", Tags: []string{"team"}}}
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "broken", Title: "x", Description: "y", Done: "z", Tags: []string{"team", "solo"}, Attachments: task.Attachments{Secret: "report-api"}})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		got, err := n.client.Task(ctx, created.ID)
		return err == nil && len(got.Log) > 0 && strings.Contains(got.Log[len(got.Log)-1].Text, "a one-off from profile broken could not be started")
	}, 15*time.Second, 50*time.Millisecond)
	left, err := filepath.Glob(filepath.Join(n.stateDir, "run-secrets", "broken-*"))
	require.NoError(t, err)
	assert.Empty(t, left, "nothing of the secret is left behind")
}

func TestTaskToolsKnowPaosProxiedToolsAndWhoReachesThem(t *testing.T) {
	ups := []config.MCPUpstream{{Name: "search", URL: "https://x/mcp", Tools: map[string]config.UpstreamTool{"query": {Tags: []string{"research"}}}}}
	g := toolGrants{access.Grant{Subject: access.Agent("bee"), Kind: access.ResourceTool, Tag: "research"}}
	tt := newTaskTools(access.Matrix{Grants: g}, ups)
	assert.True(t, tt.Proxied("search__query"))
	assert.False(t, tt.Proxied("Read"))
	assert.True(t, tt.Reaches("bee", "search__query"))
	assert.False(t, tt.Reaches("wasp", "search__query"), "an agent without the tool's tag")
	assert.False(t, tt.Reaches("bee", "Read"), "a tool pao does not proxy is reached by no grant")
}

type toolGrants []access.Grant

func (g toolGrants) Of(s access.Subject) []access.Grant {
	var out []access.Grant
	for _, x := range g {
		if x.Subject == s {
			out = append(out, x)
		}
	}
	return out
}

func TestAOneOffThatNeverBecomesReadyIsKilledWithNoReport(t *testing.T) {
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		body := strings.Replace(tempProfileYAML("@@SCRIPT@@", "stuck", "NEVER-READY>", "claude-code"), "backend: claude-code\n", "backend: claude-code\naccount: local\n", 1)
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "stuck.yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "stuck", Title: "x", Description: "y", Done: "z", Tags: []string{"temp"}})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		got, err := n.client.Task(ctx, created.ID)
		return err == nil && len(got.Log) > 0 && strings.Contains(got.Log[len(got.Log)-1].Text, "could not be started")
	}, 15*time.Second, 50*time.Millisecond)
	hs, err := n.client.Harvests(ctx)
	require.NoError(t, err)
	require.Len(t, hs, 1, "the agent that never became ready was killed, harvesting first")
	for {
		select {
		case m := <-n.events:
			assert.NotContains(t, m.Text, "harvested", "its kill is reported to no one")
			continue
		case <-time.After(300 * time.Millisecond):
		}
		break
	}
}

func TestForgetRemovesOnlyTheAgentsOwnTranscriptAndConfirmsIt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(t.TempDir(), "temp")
	o := taskOneOffs{nb: compiledBackends(), mgr: &temp.Manager{Workdirs: &workdir.Provisioner{Root: root}}, quiet: 30 * time.Millisecond, poll: 5 * time.Millisecond}
	workdirOf := filepath.Join(root, "tmp-a")
	harness := claudecode.TranscriptDir(home, core.Profile{Name: "tmp-a", Workdir: workdirOf})

	require.NoError(t, os.MkdirAll(harness, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(harness, "s.jsonl"), []byte("the value"), 0o600))
	require.NoError(t, o.Forget("tmp-a", harness))
	assert.NoDirExists(t, harness, "the harness's directory for the agent is removed")

	err := o.Forget("tmp-a", harness)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no transcript at", "one that is not where its backend keeps it is a failure, said aloud")

	other := filepath.Join(home, "notes")
	require.NoError(t, os.WriteFile(other, []byte("keep"), 0o600))
	err = o.Forget("tmp-a", other)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is not the agent's own transcript")
	assert.FileExists(t, other, "a path that is not the agent's own is never removed")
	assert.Error(t, o.Forget("tmp-a", claudecode.TranscriptDir(home, core.Profile{Name: "tmp-b", Workdir: filepath.Join(root, "tmp-b")})), "nor another agent's")
	assert.Error(t, o.Forget("tmp-a", ""))

	require.NoError(t, os.MkdirAll(workdirOf, 0o700))
	inside := filepath.Join(workdirOf, "t.jsonl")
	require.NoError(t, os.WriteFile(inside, []byte("the value"), 0o600))
	require.NoError(t, o.Forget("tmp-a", inside))
	assert.NoFileExists(t, inside)
	require.NoError(t, o.Forget("tmp-a", inside), "kept in the working directory, it went with it")
}

func TestATranscriptThatIsNotThereIsToldToTheOperator(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PAO_TEST_REPORT_SECRET", "sk-TRANSCRIPT-CHECK")
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		// No transcript path: the node locates it where the harness keeps one,
		// under the home directory, where the fake agent never writes.
		body := strings.Replace(goodProfileYAML("fake"), "backend: claude-code\n", "backend: claude-code\naccount: local\n", 1)
		body = strings.Replace(body, "transcript:\n  path: \"{workdir}/t.jsonl\"\n", "transcript:\n", 1)
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Orchestrator.Secrets = []config.Secret{{Name: "report-api", Env: "PAO_TEST_REPORT_SECRET", Tags: []string{"temp"}}}
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "fake", Title: "x", Description: "y", Done: "z", Tags: []string{"temp"}, Attachments: task.Attachments{Secret: "report-api"}})
	require.NoError(t, err)
	var got local.TaskJSON
	require.Eventually(t, func() bool { got, err = n.client.Task(ctx, created.ID); return err == nil && got.Assignee != "" }, 15*time.Second, 50*time.Millisecond)
	_, err = n.client.CancelTask(ctx, created.ID, "")
	require.NoError(t, err)
	require.Eventually(t, func() bool { got, err = n.client.Task(ctx, created.ID); return err == nil && got.Removed }, 15*time.Second, 50*time.Millisecond)
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "its transcript could NOT be removed: no transcript at")
	for m := n.next(t); !strings.Contains(m.Text, "could not be removed"); m = n.next(t) {
	}
}

func TestATranscriptWrittenAgainAfterTheKillIsRemovedAgain(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(t.TempDir(), "temp")
	o := taskOneOffs{nb: compiledBackends(), mgr: &temp.Manager{Workdirs: &workdir.Provisioner{Root: root}}, quiet: 60 * time.Millisecond, poll: 5 * time.Millisecond}
	harness := claudecode.TranscriptDir(home, core.Profile{Name: "tmp-a", Workdir: filepath.Join(root, "tmp-a")})
	require.NoError(t, os.MkdirAll(harness, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(harness, "s.jsonl"), []byte("the value"), 0o600))
	// The harness writes its last record as it exits, just after the removal.
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Twice, 40ms then 30ms apart: the quiet time starts over at each
		// return, so the second, after a quiet time counted from the first
		// removal would have ended, is caught too.
		for _, at := range []time.Duration{40 * time.Millisecond, 30 * time.Millisecond} {
			time.Sleep(at)
			_ = os.MkdirAll(harness, 0o700)
			_ = os.WriteFile(filepath.Join(harness, "last.jsonl"), []byte("summary"), 0o600)
		}
	}()
	require.NoError(t, o.Forget("tmp-a", harness))
	<-done
	assert.NoDirExists(t, harness, "removed again when it came back, and gone at the end")
}

func TestATranscriptThatKeepsComingBackIsAFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(t.TempDir(), "temp")
	o := taskOneOffs{nb: compiledBackends(), mgr: &temp.Manager{Workdirs: &workdir.Provisioner{Root: root}}, quiet: 30 * time.Millisecond, poll: 2 * time.Millisecond}
	harness := claudecode.TranscriptDir(home, core.Profile{Name: "tmp-a", Workdir: filepath.Join(root, "tmp-a")})
	require.NoError(t, os.MkdirAll(harness, 0o700))
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(3 * time.Millisecond):
				_ = os.MkdirAll(harness, 0o700)
			}
		}
	}()
	err := o.Forget("tmp-a", harness)
	close(stop)
	<-done
	require.Error(t, err)
	assert.Contains(t, err.Error(), "kept coming back")
}

func TestATranscriptAlwaysThereStillEndsInAFailureOnTime(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(t.TempDir(), "temp")
	harness := claudecode.TranscriptDir(home, core.Profile{Name: "tmp-a", Workdir: filepath.Join(root, "tmp-a")})
	require.NoError(t, os.MkdirAll(harness, 0o700))
	info, err := os.Lstat(harness)
	require.NoError(t, err)
	stats := 0
	// A backend that has rewritten it before every single look: it is never
	// seen gone, so only the deadline can end the loop.
	o := taskOneOffs{nb: compiledBackends(), mgr: &temp.Manager{Workdirs: &workdir.Provisioner{Root: root}}, quiet: 20 * time.Millisecond, poll: time.Millisecond,
		statFn: func(string) (fs.FileInfo, error) { stats++; return info, nil }}
	start := time.Now()
	err = o.Forget("tmp-a", harness)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "kept coming back")
	assert.Less(t, time.Since(start), time.Second, "ended by the deadline (80ms here), not by luck")
	assert.Less(t, stats, 200, "and it sleeps a poll between passes rather than spinning")
}

func TestTheOperatorResumesOnlyAPausedTask(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "writer", Title: "x", Description: "y", Done: "z", Tags: []string{"team"}})
	require.NoError(t, err)
	_, err = n.client.ResumeTask(ctx, created.ID)
	assert.ErrorContains(t, err, "400")
	assert.ErrorContains(t, err, "not paused")
	_, err = n.client.ResumeTask(ctx, "t-20991231-000000-000000")
	assert.ErrorContains(t, err, "404")
}

func TestTheOperatorRetriesACanceledTask(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "writer", Title: "x", Description: "y", Done: "z", Tags: []string{"team"}})
	require.NoError(t, err)
	_, err = n.client.RetryTask(ctx, created.ID)
	assert.ErrorContains(t, err, "400")
	assert.ErrorContains(t, err, "not failed or canceled")
	_, err = n.client.CancelTask(ctx, created.ID, "by mistake")
	require.NoError(t, err)
	got, err := n.client.RetryTask(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, "open", string(got.Status))
	assert.Equal(t, "open", got.Folder)
	_, err = n.client.RetryTask(ctx, "t-20991231-000000-000000")
	assert.ErrorContains(t, err, "404")
}

type noticeFleet struct {
	running map[string]bool
	fail    error
	got     []string
	owners  []string
}

func (f *noticeFleet) Running(agent string) bool { return f.running[agent] }
func (f *noticeFleet) Deliver(_ context.Context, agent, owner, text string) error {
	if f.fail != nil {
		return f.fail
	}
	f.got = append(f.got, agent+": "+text)
	f.owners = append(f.owners, owner)
	return nil
}

func TestATaskNoticeGoesIntoARunningOwnersSessionElseToTheOperators(t *testing.T) {
	fleet := &noticeFleet{running: map[string]bool{"boss": true}}
	inbox := operatorInbox{got: make(chan core.Message, 4)}
	notify := notifyOwner(fleet, inbox, func() string { return "[auto]" })
	ctx := context.Background()

	notify(ctx, "agent:boss", core.Notice{}, "Task t-1 (x): picked up by agent bee.")
	assert.Equal(t, []string{"boss: [auto] Task t-1 (x): picked up by agent bee."}, fleet.got, "into the owner agent's own session")
	assert.Equal(t, []string{"agent:boss"}, fleet.owners, "for the owner: its own task")
	assert.Empty(t, inbox.got)

	notify(ctx, "operator", core.Notice{}, "Task t-2 (y): agent:bee reported it done.")
	m := <-inbox.got
	assert.Equal(t, task.Pao, m.Sender)
	assert.Equal(t, "[auto] Task t-2 (y): agent:bee reported it done.", m.Text)

	notify(ctx, "agent:sleepy", core.Notice{}, "Task t-3 (z): agent:bee reported it done.")
	assert.Equal(t, "[auto] For agent:sleepy, which is not running: Task t-3 (z): agent:bee reported it done.", (<-inbox.got).Text, "a stopped owner is neither woken nor queued for")

	fleet.fail = fmt.Errorf("pane gone")
	notify(ctx, "agent:boss", core.Notice{}, "Task t-4 (w): agent:bee reported it done.")
	assert.Equal(t, "[auto] For agent:boss, which could not be told: Task t-4 (w): agent:bee reported it done.", (<-inbox.got).Text)
	assert.Len(t, fleet.got, 1)
}

func TestAOneOffIsChosenByItsLaunchProfilesOwnAccountAndBudget(t *testing.T) {
	dir := t.TempDir()
	body := goodProfileYAML("fake") + "account: own\nbudget:\n  floor: 12\n"

	require.NoError(t, os.WriteFile(filepath.Join(dir, "fake.yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", "/bin/true")), 0o600))
	o := taskOneOffs{mgr: &temp.Manager{LaunchProfiles: func() (*launch.Set, error) { return launch.LoadDir(dir) }}}
	got := o.LaunchProfiles()
	require.Len(t, got, 1)
	assert.Equal(t, "own", got[0].Account, "the selected account")
	assert.InDelta(t, 12.0, got[0].Budget.Floor, 0)
}

// TestACheckoutReachesTheWorkdirOfALaunchAndOfATasksOneOff runs a checkout
// on a node: from a launch, and from a task, whose one-off is made from the
// profile with a git source. The repository can't be reached, so where the
// checkout went shows in what failed.
func TestACheckoutReachesTheWorkdirOfALaunchAndOfATasksOneOff(t *testing.T) {
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		files := strings.Replace(goodProfileYAML("files"), "backend: claude-code\n", "backend: claude-code\naccount: local\n", 1)
		git := strings.Replace(strings.Replace(files, "name: files", "name: rev", 1), "workdir:\n  files:\n    README.md: hello\n", "workdir:\n  git:\n    url: https://127.0.0.1:1/x.git\n    dir: repo\n", 1)
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "files.yaml"), []byte(strings.ReplaceAll(files, "@@SCRIPT@@", script)), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "rev.yaml"), []byte(strings.ReplaceAll(git, "@@SCRIPT@@", script)), 0o600))
		// a git profile with no dir, first by name: it can't check out, so a
		// task's one-off is never made from it
		nodir := strings.Replace(strings.Replace(git, "name: rev", "name: nodir", 1), "    dir: repo\n", "", 1)
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "nodir.yaml"), []byte(strings.ReplaceAll(nodir, "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()

	_, err := n.client.SpawnAs(ctx, local.SpawnRequestJSON{Profile: "rev", Name: "r1", Checkout: "pull/7/head"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "git checkout pull/7/head of https://127.0.0.1:1/x.git", "the launch fetched the checkout")
	_, err = n.client.SpawnAs(ctx, local.SpawnRequestJSON{Profile: "files", Name: "f1", Checkout: "pull/7/head"})
	assert.ErrorContains(t, err, "400")
	assert.ErrorContains(t, err, "no git source")

	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "rev", Title: "Review", Description: "Review it.", Done: "A review is posted.", Tags: []string{"review"},
		Attachments: task.Attachments{Checkout: "pull/7/head"}})
	require.NoError(t, err)
	var got local.TaskJSON
	require.Eventually(t, func() bool {
		got, err = n.client.Task(ctx, created.ID)
		return err == nil && len(got.Log) > 0 && strings.Contains(got.Log[len(got.Log)-1].Text, "could not be started")
	}, 15*time.Second, 50*time.Millisecond)
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "a one-off from profile rev could not be started")
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "git checkout pull/7/head of", "the one-off fetched the task's checkout")
	assert.Equal(t, "pull/7/head", got.Attachments.Checkout)
}

// An agent may launch a child for a task with a grant on temp alone.
// The manager supplies alice as the user's tag after checking the profile.
func TestOneOffInheritsUserWithoutSpawnGrant(t *testing.T) {
	ctx := t.Context()
	no := false
	n := startNodeWith(t, map[string]string{"boss": ""}, func(dir, script string, cfg *testConfig) {
		cfg.Profiles[0].Tags = append(cfg.Profiles[0].Tags, "temp", "fake")
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0700))
		body := strings.Replace(goodProfileYAML("fake"), "backend: claude-code\n", "backend: claude-code\naccount: local\n", 1)
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", script)), 0600))
		cfg.Orchestrator.ProfilesDir = rdir
		// Only the profile has headroom, so boss cannot take its own task.
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	grant := local.GrantJSON{Subject: "agent:boss", Kind: "agent", Tag: "temp"}
	_, err := n.client.AddGrant(ctx, grant)
	require.NoError(t, err)
	// The one-off also carries the tag of its profile's name.
	_, err = n.client.AddGrant(ctx, local.GrantJSON{Subject: "agent:boss", Kind: "agent", Tag: "fake"})
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Second)
	id, err := task.NewID(now)
	require.NoError(t, err)
	st := &task.Store{Root: filepath.Join(n.stateDir, "tasks")}
	require.NoError(t, st.Put(task.FolderOpen, task.Task{ID: id, Profile: "fake", Title: "Build", Description: "Build it.", Done: "Built.", Tags: []string{"temp"}, Owner: "agent:boss", Status: task.Open, Created: now, Updated: now}))
	var questions []local.QuestionJSON
	require.Eventually(t, func() bool {
		questions, err = n.client.Questions(ctx)
		return err == nil && len(questions) > 0
	}, 5*time.Second, 50*time.Millisecond)
	require.Len(t, questions, 1)
	require.Equal(t, "pao.spawn", questions[0].Tool)
	require.NoError(t, n.client.Decide(ctx, questions[0].ID, "allow", ""))
	var got local.TaskJSON
	require.Eventually(t, func() bool {
		got, err = n.client.Task(ctx, id)
		return err == nil && got.Assignee != ""
	}, 10*time.Second, 50*time.Millisecond)
	require.True(t, got.OneOff)
	require.Equal(t, task.Assigned, got.Status)
	require.True(t, tmuxHasSession(t, n, got.Assignee))
	_, err = n.client.RemoveGrant(ctx, grant)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		got, err = n.client.Task(ctx, id)
		return err == nil && got.Status == task.Paused
	}, 5*time.Second, 50*time.Millisecond)
	require.Contains(t, fmt.Sprint(got.Log), `no longer holds tag "temp"`)
}

func TestDispatchOffersTheLaunchProfilesThatLoadWhenAnotherFileIsBroken(t *testing.T) {
	dir := t.TempDir()
	good := "backend: claude-code\n" +
		"startup:\n  command: run\n  ready_pattern: R\n  ready_timeout: 5s\ntranscript:\n  format: claude-code\nworkdir:\n  files:\n    README.md: hi\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ok.yaml"), []byte(good), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "broken.yaml"), []byte("name: broken\nprofile: {}\n"), 0o600))
	o := config.Orchestrator{ProfilesDir: dir}
	one := taskOneOffs{mgr: &temp.Manager{LaunchProfiles: func() (*launch.Set, error) { return compiledBackends().loadLaunchProfiles(o) }}}
	got := one.LaunchProfiles()
	require.Len(t, got, 1, "a task a healthy profile can run is not held back by a broken one")
	assert.Equal(t, "ok", got[0].Name)
}

// TestAOneOffIsStartedNamingTheFileSecretsItsTagsGiveIt pins that a one-off,
// whose run is recorded only after it is up, starts with the path of each
// file-held secret its tags give it, and of no other: a variable cannot be
// added to its process later.
func TestAOneOffIsStartedNamingTheFileSecretsItsTagsGiveIt(t *testing.T) {
	t.Setenv("PAO_TEST_REPORT_SECRET", "sk-TEST-REPORT-0452")
	t.Setenv("PAO_TEST_OTHER_SECRET", "sk-TEST-OTHER-0453")
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		body := strings.Replace(goodProfileYAML("fake"), "backend: claude-code\n", "backend: claude-code\naccount: local\n", 1)
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Orchestrator.Secrets = []config.Secret{
			{Name: "report-api", Env: "PAO_TEST_REPORT_SECRET", Tags: []string{"solo"}},
			{Name: "other-api", Env: "PAO_TEST_OTHER_SECRET", Tags: []string{"elsewhere"}},
		}
		for i := range cfg.Profiles {
			cfg.Profiles[i].Account = "local"
		}
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "fake", Title: "x", Description: "y", Done: "z", Tags: []string{"team", "solo"}, Attachments: task.Attachments{Secret: "report-api"}})
	require.NoError(t, err)
	var got local.TaskJSON
	require.Eventually(t, func() bool {
		got, err = n.client.Task(ctx, created.ID)
		return err == nil && got.Assignee != ""
	}, 15*time.Second, 50*time.Millisecond)
	require.NotEqual(t, "a", got.Assignee, "a carries no solo, so the task runs on a one-off")

	env := paneEnv(t, n, got.Assignee)
	path := filepath.Join(n.stateDir, "run-secrets", got.Assignee, "report-api")
	assert.Contains(t, env, "PAO_SECRET_REPORT_API="+path+"\n", "the one-off's tags give it the secret, so it starts naming its path")
	assert.NotContains(t, env, "PAO_SECRET_OTHER_API", "nor any secret its tags do not give it")
	require.Eventually(t, func() bool { _, err := os.Stat(path); return err == nil }, 10*time.Second, 50*time.Millisecond, "the file arrives once its run is recorded")
}

type stallFake map[string]bool

func (f stallFake) Stalled(agent string) (time.Time, bool) { return time.Time{}, f[agent] }

func TestATaskIsServedStalledOnlyWhileItsAssigneeIsWorkingItAndQuiet(t *testing.T) {
	quiet := stallFake{"bee": true}
	a := taskAPI{live: quiet}
	run := task.Task{Status: task.Running, Assignee: "bee"}
	assert.True(t, a.view(run, task.FolderOpen).Stalled)
	quiet["bee"] = false
	assert.False(t, a.view(run, task.FolderOpen).Stalled, "clears when activity resumes")
	quiet["bee"] = true
	assert.False(t, a.view(task.Task{Status: task.Failed, Assignee: "bee"}, task.FolderArchive).Stalled)
	assert.False(t, taskAPI{}.view(run, task.FolderOpen).Stalled)
}

func TestTaskSessionExitStopsFollowingAndAllowsFreshLaunch(t *testing.T) {
	ctx := t.Context()
	reg := registry.New()
	p := core.Profile{Name: "worker", Startup: core.Startup{Command: "start", ReadyPattern: "ready", ReadyTimeout: time.Second}}
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{}))
	require.NoError(t, reg.SetState(p.Name, core.Running))
	probe := &runtimeProbe{paneTerm: paneTerm{pane: "ready"}}
	stopped := 0
	node := &nodeRuntime{Plane: control.New(probe, control.WithOnStop(func(string) { stopped++ }))}
	router := route.New(reg, node.Plane, node.Plane)
	life := lifecycle{reg: reg, router: router, follow: probe, plane: node}
	checks := 0
	sessions := taskSessions{life: life, release: node.ReleaseIfGone, remnants: map[string]bool{}, exited: func(context.Context, string) bool { checks++; return checks != 2 }}
	// A replacement appeared before the launch lock was taken.
	require.False(t, sessions.gone(ctx, p.Name))
	require.Empty(t, probe.events)
	require.Zero(t, stopped)
	require.True(t, sessions.gone(ctx, p.Name))
	require.Equal(t, 1, stopped)
	require.Equal(t, []string{"detach worker"}, probe.events)
	require.False(t, sessions.unavailable(ctx, p.Name))
	started, err := router.Ensure(ctx, p)
	require.NoError(t, err)
	require.True(t, started)
	require.True(t, probe.live)
	// Loss of the pane alone must leave the rest of the session intact.
	require.True(t, sessions.gone(ctx, p.Name))
	require.True(t, probe.live)
	require.True(t, sessions.unavailable(ctx, p.Name))
	require.Equal(t, 1, stopped)
	probe.live = false
	require.False(t, sessions.unavailable(ctx, p.Name))
	require.Equal(t, 2, stopped)
}

func TestTheOperatorDismissesACanceledTask(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "writer", Title: "x", Description: "y", Done: "z", Tags: []string{"team"}})
	require.NoError(t, err)
	_, err = n.client.DismissTask(ctx, created.ID)
	assert.ErrorContains(t, err, "400")
	assert.ErrorContains(t, err, "does not need attention")
	_, err = n.client.CancelTask(ctx, created.ID, "by mistake")
	require.NoError(t, err)
	got, err := n.client.DismissTask(ctx, created.ID)
	require.NoError(t, err)
	assert.True(t, got.Dismissed)
	assert.Equal(t, task.Canceled, got.Status)
	assert.Equal(t, task.FolderArchive, got.Folder)
	_, err = n.client.DismissTask(ctx, "t-20991231-000000-000000")
	assert.ErrorContains(t, err, "404")
}

func TestCodexSecretOneOffTranscript(t *testing.T) {
	for _, survive := range []bool{false, true} {
		// TempDir includes the subtest name. Keep "=" out of the source path
		// because confinement encodes mounts as from=at.
		t.Run(fmt.Sprintf("survives-%t", survive), func(t *testing.T) {
			confine := confineCodex(t)
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("PATH", home+":"+os.Getenv("PATH"))
			t.Setenv("PAO_TEST_REPORT_SECRET", "sk-TRANSCRIPT-CHECK")
			seedSharedLogin(t, home, "shared-login")
			writeCodexFixture(t, home, rolloutCLI)
			no := false
			n := startNodeWith(t, map[string]string{"a": ""}, func(dir, _ string, cfg *testConfig) {
				rdir := filepath.Join(dir, "profiles")
				require.NoError(t, os.MkdirAll(rdir, 0700))
				body := strings.Replace(codexTemplate, "pattern: ready", "pattern: READY>", 1) + "share_login: true\n"
				require.NoError(t, os.WriteFile(filepath.Join(rdir, "worker.yaml"), []byte(body), 0600))
				cfg.Orchestrator.ProfilesDir = rdir
				cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no, WorkspaceID: chatWorkspace, LoginOwner: "alice"}}
				cfg.Orchestrator.Secrets = []config.Secret{{Name: "report-api", Env: "PAO_TEST_REPORT_SECRET", Tags: []string{"temp"}}}
			}, func(o *Options) { confine(o); o.DispatchEvery = 50 * time.Millisecond })
			ctx := t.Context()
			created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "worker", Title: "x", Description: "y", Done: "z", Tags: []string{"temp"}, Attachments: task.Attachments{Secret: "report-api"}})
			require.NoError(t, err)
			var got local.TaskJSON
			require.Eventually(t, func() bool { got, err = n.client.Task(ctx, created.ID); return err == nil && got.Assignee != "" }, 15*time.Second, 50*time.Millisecond)
			files, err := filepath.Glob(filepath.Join(home, ".pao.codex", "launch-*", "live", "sessions", "rollout-*.jsonl"))
			require.NoError(t, err)
			require.Len(t, files, 1)
			root := got.Transcript
			require.Equal(t, filepath.Join(root, "live", "sessions"), filepath.Dir(files[0]))
			if survive {
				// Force the ownership check to fail. Forget must not bypass it.
				require.NoError(t, os.WriteFile(filepath.Join(root, "owner"), []byte("different owner"), 0600))
			}
			_, err = n.client.CancelTask(ctx, created.ID, "")
			require.NoError(t, err)
			require.Eventually(t, func() bool { got, err = n.client.Task(ctx, created.ID); return err == nil && got.Removed }, 15*time.Second, 50*time.Millisecond)
			if survive {
				require.FileExists(t, files[0])
				for m := n.next(t); !strings.Contains(m.Text, "secret's value may still be in it"); m = n.next(t) {
				}
			} else {
				require.NoDirExists(t, root)
				require.Contains(t, got.Log[len(got.Log)-1].Text, "its transcript was removed")
			}
		})
	}
}

// Exercise the launch and release adapters even on hosts without user namespaces.
func TestForgetChecksTheCodexLaunchHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	p := core.Profile{Name: "worker"}
	chatAgent(t, home, nil, &p)
	o := taskOneOffs{nb: compiledBackends(), mgr: &temp.Manager{Workdirs: &workdir.Provisioner{Root: home}}}
	a := o.nb.Backends[p.Backend]
	start, err := a.Command(p, backend.Launch{Home: home, MCPServer: "pao", MCPURL: "http://127.0.0.1:7433/mcp", Hook: "false", HookTimeout: 10 * time.Second})
	require.NoError(t, err)
	var live string
	for _, entry := range start.Env {
		if v, ok := strings.CutPrefix(entry, "CODEX_HOME="); ok {
			live = v
		}
	}
	require.Equal(t, filepath.Join(p.Transcript.Path, "live"), live)
	// With the native CLI available, have it persist the prompt itself.
	const marker = "synthetic-secret-1053"
	pattern := filepath.Join(live, "sessions", "*", "*", "*", "rollout-*.jsonl")
	if bin := os.Getenv("PAO_TEST_CODEX_BIN"); bin != "" {
		writeNativeRollout(t, bin, home, live, p.Workdir, start.Env, pattern, marker)
	} else {
		file := filepath.Join(live, "sessions", "2026", "01", "01", "rollout-test.jsonl")
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0700))
		require.NoError(t, os.WriteFile(file, []byte(marker), 0600))
	}
	files, err := filepath.Glob(pattern)
	require.NoError(t, err)
	require.Len(t, files, 1)
	file := files[0]
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Contains(t, string(data), marker)
	require.ErrorContains(t, o.Forget(p.Name, p.Transcript.Path), "private profile state still exists")
	require.FileExists(t, file)
	require.NoError(t, a.(backend.ProvisionedLogin).ReleaseProvisioned(p))
	require.NoFileExists(t, file)
	require.NoError(t, o.Forget(p.Name, p.Transcript.Path))
}

// Run offline with the adapter's CODEX_HOME, replacing the interactive
// login and gate settings. Stop as soon as the prompt reaches disk.
func writeNativeRollout(t *testing.T, bin, home, live, workdir string, env []string, pattern, marker string) {
	t.Helper()
	seedSharedLogin(t, home, `{}`)
	require.NoError(t, os.Remove(filepath.Join(live, "config.toml")))
	require.NoError(t, os.Remove(filepath.Join(live, "hooks.json")))
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := osexec.CommandContext(ctx, bin, "exec", "--skip-git-repo-check", "-m", "gpt-5.4",
		"-c", `model_provider="fixture"`, "-c", `model_providers.fixture={name="fixture",base_url="http://127.0.0.1:1",wire_api="responses"}`, marker)
	cmd.Dir = workdir
	cmd.Env = append([]string{"CODEX_API_KEY=fixture", "HOME=" + home, "PATH=" + os.Getenv("PATH")}, env...)

	require.NoError(t, cmd.Start())
	defer func() { cancel(); _ = cmd.Wait() }()
	require.Eventually(t, func() bool {
		files, _ := filepath.Glob(pattern)
		if len(files) != 1 {
			return false
		}
		data, _ := os.ReadFile(files[0])
		return strings.Contains(string(data), marker)
	}, 10*time.Second, 50*time.Millisecond)
}

// A task's one-off is marked as one in the fleet, so dispatch never hands it
// another task, from its registration until after its removal (#1071).
func TestTheFleetMarksATasksOneOff(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "job", Tags: []string{"team"}}, registry.TempInfo{OneOff: true}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "temp", Tags: []string{"team"}}, registry.TempInfo{}))
	oneOff := map[string]bool{}
	for _, c := range (taskFleet{reg: reg}).Candidates() {
		oneOff[c.Name] = c.OneOff
	}
	assert.Equal(t, map[string]bool{"job": true, "temp": false}, oneOff)
}
