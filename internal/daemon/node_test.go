package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

func TestAWaitingQuestionIsListedUntilTheOperatorAnswersIt(t *testing.T) {
	var owner string
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *testConfig) { owner = cfg.Orchestrator.Owner })
	ctx := context.Background()
	// Older owner records may lack the operator flag.
	require.NoError(t, n.client.SetOperator(ctx, owner, false))
	qs, err := n.client.Questions(ctx)
	require.NoError(t, err)
	assert.Empty(t, qs)

	res := askGate(t, n, "Bash", `{"command":"make"}`)
	id := nextQuestion(t, n)
	qs, err = n.client.Questions(ctx)
	require.NoError(t, err)
	require.Len(t, qs, 1)
	assert.Equal(t, id, qs[0].ID)
	assert.Equal(t, "a", qs[0].Agent)
	assert.Equal(t, "Bash", qs[0].Tool)
	assert.Contains(t, qs[0].Text, `"command":"make"`)
	assert.Equal(t, []string{"make"}, qs[0].Binaries, "the program an always may remember more widely")

	require.NoError(t, n.client.Decide(ctx, id, "allow", ""))
	assert.True(t, decisionWithin(t, res).Allow)
	qs, err = n.client.Questions(ctx)
	require.NoError(t, err)
	assert.Empty(t, qs, "answered, it leaves the list")
}

func TestTheLaunchProfilesAreListedForTheOperator(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(tempProfileYAML(script, "fake", "READY>", "claude-code")), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
	})
	rs, err := n.client.LaunchProfiles(context.Background())
	require.NoError(t, err)
	require.Len(t, rs, 1)
	assert.Equal(t, "fake", rs[0].Name)
	assert.Equal(t, "a fake agent", rs[0].Description)
	assert.Equal(t, "claude-code", rs[0].Backend)
}

func TestTheChannelsListedForTheUIHoldNothingButNames(t *testing.T) {
	provs := []config.Provider{{Name: "p", Kind: "telegram", CredentialEnv: "TG_SECRET_VAR", Options: map[string]any{"api": "https://adapter-option.example"}}}
	chans := []config.Channel{{
		ID: 1, Name: "tg", Provider: "p",
		Groups: []config.Group{{ID: "-100777/1", Name: "family", Members: config.MembersOperators,
			Topics: []config.Topic{{ID: "42", Name: "family-news"}}}},
	}}
	got := channelsOf(provs, chans)
	assert.Equal(t, []apitypes.ChannelJSON{
		{Name: "local", Kind: "local", Groups: []string{}},
		{Name: "tg", Kind: "telegram", Groups: []string{"family", "family-news"}},
	}, got)
	b, err := json.Marshal(got)
	require.NoError(t, err)
	for _, never := range []string{"TG_SECRET_VAR", "adapter-option", "-100777", `"42"`} {
		assert.NotContains(t, string(b), never)
	}
}

func TestTheTagsOfferedAreThoseKnownHereWithWhatRunsThem(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": "", "b": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(tempProfileYAML(script, "fake", "READY>", "claude-code")), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		for i := range cfg.Profiles {
			if cfg.Profiles[i].Name == "a" {
				cfg.Profiles[i].Tags = []string{"team", "solo", "alice"}
			} else {
				cfg.Profiles[i].Tags = []string{"team", "steer", "alice"}
			}
		}
		require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.StateDir, grantsFile), []byte(
			`{"version":1,"grants":[{"subject":"operator","kind":"agent","tag":"team"},{"subject":"operator","kind":"agent","tag":"temp"},{"subject":"agent:a","kind":"agent","tag":"orphan"}]}`), 0o600))
	})
	ctx := context.Background()
	got, err := n.client.Tags(ctx)
	require.NoError(t, err)
	byName := map[string]apitypes.TagJSON{}
	for _, tag := range got {
		byName[tag.Name] = tag
	}
	assert.Equal(t, apitypes.TagJSON{Name: "team", Held: true, Registered: true, Carried: true}, byName["team"])
	assert.Equal(t, apitypes.TagJSON{Name: "reports", Held: true, Registered: true}, byName["reports"])
	assert.Equal(t, apitypes.TagJSON{Name: "orphan", Held: true}, byName["orphan"])
	assert.Equal(t, apitypes.TagJSON{Name: "steer", Held: true, Carried: true}, byName["steer"])
}

func TestALaunchProfileThatCannotBeReadDoesNotHideTheOtherTags(t *testing.T) {
	var rdir string
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, _ string, cfg *testConfig) {
		rdir = filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "broken.yaml"), []byte("name: broken\nprofile: {}\n"), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
	})
	failed, err := n.client.LaunchProfileFailures(context.Background())
	require.NoError(t, err)
	require.Len(t, failed, 1, "the profiles page shows the fault")
	assert.Equal(t, "broken.yaml", failed[0].File, "named under the profiles directory")
	assert.NotContains(t, failed[0].Error, rdir, "the file is its own column")
	got, err := n.client.Tags(context.Background())
	require.NoError(t, err)
	assert.Contains(t, got, apitypes.TagJSON{Name: "team", Held: true, Registered: true, Carried: true})
	assert.Contains(t, got, apitypes.TagJSON{Name: "temp", Held: true, Registered: true})
}

func TestTheTagsPageListsEachBundleWithWhatCarriesIt(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(tempProfileYAML(script, "fake", "READY>", "claude-code")), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.MCPUpstreams = []config.MCPUpstream{{Name: "ha", URL: "https://ha.example/mcp", Tools: map[string]config.UpstreamTool{"TurnOff": {Tags: []string{"ha"}}}}}
		cfg.Orchestrator.Tags = map[string]config.Bundle{"ha": {Tools: []string{"ha__TurnOff"}, Groups: map[string]config.DangerGroup{
			"fridge": {Level: "red", Description: "Turns the fridge off.", Matches: []config.ToolMatch{{Tool: "ha__TurnOff", Match: "fridge"}}}}}}
		cfg.Profiles[0].Tags = append(cfg.Profiles[0].Tags, "ha")
	})
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, apitypes.NewTaskJSON{Profile: "fake", Title: "Switch off", Description: "d", Done: "d", Tags: []string{"temp"}})
	require.NoError(t, err)

	got, err := n.client.Bundles(ctx)
	require.NoError(t, err)
	by := map[string]apitypes.BundleJSON{}
	for _, b := range got {
		by[b.Name] = b
	}
	assert.Equal(t, apitypes.BundleJSON{Name: "ha", Declared: true, Tools: []string{"ha__TurnOff"},
		Groups: []apitypes.TagGroupJSON{{Name: "fridge", Level: "red", Description: "Turns the fridge off.", Tools: []string{},
			Matches: []apitypes.ToolMatchJSON{{Tool: "ha__TurnOff", Match: "fridge"}}, Commands: []string{}}},
		Agents: []string{"a"}, Tasks: []apitypes.TaskRefJSON{},
		ToolInfo: []apitypes.ToolInfoJSON{{Name: "ha__TurnOff", Server: "ha"}}, Skills: []apitypes.SkillRefJSON{},
		Granted: []apitypes.TagGrantJSON{}, Users: []string{}, Mounts: []apitypes.MountJSON{},
		Secrets: []apitypes.SecretGrantJSON{}, SSH: []apitypes.SSHHostJSON{}, LaunchTools: []string{}, Requires: []string{}, RequiredBy: []string{}}, by["ha"])
	assert.False(t, by["alice"].Declared, "an owner tag defined nowhere is listed, empty")
	assert.Equal(t, []string{"a"}, by["alice"].Agents)
	assert.Equal(t, []apitypes.TaskRefJSON{{ID: created.ID, Title: "Switch off"}}, by["temp"].Tasks, "an open task needing it")
}

func TestAgentOverviewCurrentTask(t *testing.T) {
	store := &task.Store{Root: t.TempDir()}
	job := task.Task{ID: "t-20300101-000000-000001", Title: "Check inventory", Description: "Count items", Done: "Count recorded", Tags: []string{"team"}, Owner: "operator", Assignee: "worker"}
	overview := func(state string) *apitypes.AgentTaskJSON {
		require.NoError(t, store.Put(task.FolderOpen, job))
		agents := []apitypes.NodeAgentJSON{{Name: "idle", State: "running"}, {Name: "worker", State: state}}
		attachCurrentTasks(agents, store)
		assert.Nil(t, agents[0].CurrentTask)
		return agents[1].CurrentTask
	}
	for _, status := range []task.Status{task.Assigned, task.Running, task.Blocked} {
		job.Status = status
		assert.Equal(t, &apitypes.AgentTaskJSON{ID: job.ID, Title: job.Title, Status: string(status)}, overview("running"))
		assert.Nil(t, overview("stopped"))
	}
	for _, status := range []task.Status{task.Paused, task.Done, task.Canceled, task.Failed} {
		job.Status = status
		assert.Nil(t, overview("running"))
	}
	job.Status, job.OneOff, job.Released = task.Running, true, true
	assert.Nil(t, overview("running"))
}

func TestNodeBuildShowsReleaseTagOrDevelopmentRevision(t *testing.T) {
	assert.Equal(t, "pao-v0.40.0", nodeBuild("pao-v0.40.0"))
	assert.Equal(t, buildRevision(), nodeBuild("pao-v0.40.0-2-gabcdef0"))
	assert.Equal(t, buildRevision(), nodeBuild(""))
}
