package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// reloadTo puts o in effect in place of what live holds.
func reloadTo(t *testing.T, live *config.Live, o config.Orchestrator) {
	t.Helper()
	require.True(t, live.Replace(live.Current(), &config.Config{Orchestrator: o}))
}

func TestEachReaderOfTheTagsSeesAReload(t *testing.T) {
	live := config.NewLive(&config.Config{Orchestrator: config.Orchestrator{
		SSH:  &config.SSHKeys{Keys: map[string]config.SSHKey{"k": {Secret: "k"}}},
		Tags: map[string]config.Bundle{"fast": {}, "lab": {}},
	}})
	orch := orchestrator(live.Orchestrator)
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "a", Tags: []string{"fast", "lab"}}, registry.TempInfo{}))
	mode, view, loose := modeOf(reg, orch), modeView(reg, orch, func(string) bool { return true }), loosens(orch)
	reach, hosts := egress.SSHFor(orch, "/bin/pao"), sshHostsIn(orch, func(string) []string { return []string{"lab"} })
	mounts, memory, admin := egress.NewTagMounts(orch), memoryIn(orch), taskAdminIn(orch)

	assert.Equal(t, core.ModeAsk, mode("a"))
	_, loosened := loose([]string{"fast"})
	assert.False(t, loosened)
	assert.Empty(t, reach(core.Profile{Tags: []string{"lab"}}).Hosts)
	assert.Empty(t, hosts("a"))
	assert.Empty(t, mounts.Of([]string{"lab"}))
	assert.Empty(t, mounts.Folders())
	m, err := memory([]string{"lab"})
	require.NoError(t, err)
	assert.Empty(t, m)
	assert.False(t, admin("lab"))

	reloadTo(t, live, config.Orchestrator{
		SSH: &config.SSHKeys{Keys: map[string]config.SSHKey{"k": {Secret: "k"}}},
		Tags: map[string]config.Bundle{
			"fast": {Mode: core.ModeAuto},
			"lab": {SSH: []config.SSHHost{{Host: "web1.lan:22", Key: "k"}}, TaskAdmin: true,
				Mounts: []config.TagMount{{Folder: "/srv/lab", Mode: config.MountReadWrite, Memory: "notes"}}},
		},
	})
	assert.Equal(t, core.ModeAuto, mode("a"), "a tag's mode a reload set")
	v, ok := view("a")
	require.True(t, ok)
	assert.Equal(t, []string{"fast"}, v.From)
	_, loosened = loose([]string{"fast"})
	assert.True(t, loosened)
	assert.Equal(t, map[string]string{"web1.lan:22": "k"}, reach(core.Profile{Tags: []string{"lab"}}).Hosts)
	assert.Equal(t, map[string]string{"web1.lan:22": "k"}, hosts("a"))
	assert.Len(t, mounts.Of([]string{"lab"}), 1)
	assert.Equal(t, []string{"/srv/lab"}, mounts.Folders())
	m, err = memory([]string{"lab"})
	require.NoError(t, err)
	assert.NotEmpty(t, m)
	assert.True(t, admin("lab"))
}

func TestTheExecScopesHostsKeysAndToolSeeAReload(t *testing.T) {
	file := filepath.Join(t.TempDir(), "key")
	require.NoError(t, os.WriteFile(file, []byte("PRIVATE KEY\n"), 0o600))
	secrets := []config.Secret{{Name: "web1-key", File: file}}
	o := web1Conf()
	o.Secrets = secrets
	live := config.NewLive(&config.Config{Orchestrator: o})
	auth := carrying(map[string][]string{"bee": {"web1", "web2"}})
	versions := perConfig(live, versionParts{reg: registry.New(), auth: auth, standing: &standingLink{}}.of)
	r := &fakeRunner{}
	e := &execer{version: func() execVersion { return versions().exec }, runner: r, node: func() config.Node { return config.Node{} }}
	web2 := action.Target{User: "ops", Host: "web2"}
	bee := access.Agent("bee")
	old := versions()
	assert.False(t, old.gate.Grants.Reaches(bee, web2))
	assert.Equal(t, []string{"web1"}, e.Tools()[0].Tags)

	next := web1Conf()
	next.Secrets = secrets
	next.Hosts["ops@10.0.0.9"] = action.Conn{Key: "web1-key", KnownHosts: "10.0.0.9 k k"}
	next.Tags["web2"] = config.Bundle{Exec: &action.Scope{Hosts: []string{"ops@10.0.0.9"}, Allow: []action.Allow{{Binary: "uptime"}}}}
	reloadTo(t, live, next)
	web2 = action.Target{User: "ops", Host: "10.0.0.9"}
	assert.True(t, versions().gate.Grants.Reaches(bee, web2), "a host a reload gave a tag")
	assert.False(t, old.gate.Grants.Reaches(bee, web2), "a decision that took the old version keeps it")
	assert.Equal(t, []string{"web1", "web2"}, e.Tools()[0].Tags)

	res, err := e.Run(context.Background(), bee, "exec", mcpsrv.Prepared{Args: json.RawMessage(`{"command":"uptime","host":"ops@10.0.0.9"}`)})
	require.NoError(t, err)
	require.Len(t, r.runs, 1, resultText(t, res))
	run := r.runs[0]
	assert.Equal(t, "web1-key", run.Key, "the run connects by the hosts in effect")
	require.NotNil(t, run.Resolve, "the run's key is resolved by the version its host came from")
	key, err := run.Resolve(run.Key)
	require.NoError(t, err)
	assert.Equal(t, "PRIVATE KEY\n", string(key))
	_, err = old.exec.keys("task")
	assert.ErrorContains(t, err, "no host key", "the keys resolved are the hosts' alone")
}

func TestStandingAuthorizationSeesAReload(t *testing.T) {
	run := haRun()
	live := config.NewLive(&config.Config{Orchestrator: config.Orchestrator{UnattendedTags: []string{"ha"}, Tags: map[string]config.Bundle{"ha": {}}}})
	var p pauses
	link := &standingLink{}
	versions := perConfig(live, versionParts{reg: registry.New(), standing: link}.of)
	got, _ := versions().gate.Standing.Covers(context.Background(), "writer-a", "Write")
	assert.Equal(t, gate.NotCovered, got, "before the task service is linked, no run is found")
	link.runs, link.pause = &fakeRuns{run: run, has: true}, p.pause
	got, _ = versions().gate.Standing.Covers(context.Background(), "writer-a", "Write")
	assert.Equal(t, gate.Covered, got, "the tag cleared for it")

	reloadTo(t, live, config.Orchestrator{Tags: map[string]config.Bundle{"ha": {}}})
	got, _ = versions().gate.Standing.Covers(context.Background(), "writer-a", "Write")
	assert.Equal(t, gate.NotCovered, got, "the tag a reload no longer clears")
}

// One decision takes its settings, mode, grants and standing authorization
// from one configuration: a reload after it read them changes none of them.
func TestADecisionsVersionIsOneConfiguration(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "a", Tags: []string{"ops"}}, registry.TempInfo{}))
	ask := config.Orchestrator{Tags: map[string]config.Bundle{"ops": {Mode: core.ModeAsk,
		Groups: map[string]config.DangerGroup{"restart": {Level: "red", Commands: []string{"systemctl"}}}}}}
	live := config.NewLive(&config.Config{Orchestrator: ask})
	versions := perConfig(live, versionParts{reg: reg, auth: carrying(nil), standing: &standingLink{}}.of)
	took := versions().gate

	reloadTo(t, live, config.Orchestrator{UnattendedTags: []string{"ops"}, Tags: map[string]config.Bundle{"ops": {Mode: core.ModeSkip}}})
	now := versions().gate
	assert.Equal(t, core.ModeSkip, now.Mode("a"))
	assert.Equal(t, core.ModeAsk, took.Mode("a"), "the mode of the version the decision took")
	assert.Contains(t, groupNames(took.Groups), "ops/restart", "beside that version's groups")
	assert.NotContains(t, groupNames(now.Groups), "ops/restart")
	assert.NotSame(t, took.Standing, now.Standing)
	assert.NotSame(t, took.Grants, now.Grants)
}
