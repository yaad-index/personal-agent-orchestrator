package daemon

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// reloadTo puts o in effect in place of what live holds.
func reloadTo(t *testing.T, live *config.Live, o config.Orchestrator) {
	t.Helper()
	require.True(t, live.Replace(live.Current(), &config.Config{Orchestrator: o}))
}

func TestEachReaderOfTheTagsSeesAReload(t *testing.T) {
	live := config.NewLive(&config.Config{Orchestrator: config.Orchestrator{
		SSH:  &config.SSHKey{Key: "k"},
		Tags: map[string]config.Bundle{"fast": {}, "lab": {}},
	}})
	orch := orchestrator(live.Orchestrator)
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "a", Tags: []string{"fast", "lab"}}))
	mode, view, loose := modeOf(reg, orch), modeView(reg, orch, func(string) bool { return true }), loosens(orch)
	reach, hosts := sshOf(orch, "/bin/pao"), sshHostsIn(orch, func(string) []string { return []string{"lab"} })
	mounts, memory, admin := newTagMounts(orch), memoryIn(orch), taskAdminIn(orch)

	assert.Equal(t, core.ModeAsk, mode("a"))
	_, loosened := loose([]string{"fast"})
	assert.False(t, loosened)
	assert.Empty(t, reach(core.Profile{Tags: []string{"lab"}}).Hosts)
	assert.Empty(t, hosts("a"))
	assert.Empty(t, mounts.of([]string{"lab"}))
	assert.Empty(t, mounts.folders())
	m, err := memory([]string{"lab"})
	require.NoError(t, err)
	assert.Empty(t, m)
	assert.False(t, admin("lab"))

	reloadTo(t, live, config.Orchestrator{
		SSH: &config.SSHKey{Key: "k"},
		Tags: map[string]config.Bundle{
			"fast": {Mode: core.ModeAuto},
			"lab": {SSH: []string{"web1.lan:22"}, TaskAdmin: true,
				Mounts: []config.TagMount{{Folder: "/srv/lab", Mode: config.MountReadWrite, Memory: "notes"}}},
		},
	})
	assert.Equal(t, core.ModeAuto, mode("a"), "a tag's mode a reload set")
	v, ok := view("a")
	require.True(t, ok)
	assert.Equal(t, []string{"fast"}, v.From)
	_, loosened = loose([]string{"fast"})
	assert.True(t, loosened)
	assert.Equal(t, []string{"web1.lan:22"}, reach(core.Profile{Tags: []string{"lab"}}).Hosts)
	assert.Equal(t, []string{"web1.lan:22"}, hosts("a"))
	assert.Len(t, mounts.of([]string{"lab"}), 1)
	assert.Equal(t, []string{"/srv/lab"}, mounts.folders())
	m, err = memory([]string{"lab"})
	require.NoError(t, err)
	assert.NotEmpty(t, m)
	assert.True(t, admin("lab"))
}

func TestTheExecScopesAndToolSeeAReload(t *testing.T) {
	o := web1Conf()
	live := config.NewLive(&config.Config{Orchestrator: o})
	orch := orchestrator(live.Orchestrator)
	auth := carrying(map[string][]string{"bee": {"web1", "web2"}})
	scopes := liveScopes(perConfig(live, func(o config.Orchestrator) *scopes { return newScopes(o, auth, nil) }))
	e := &execer{o: orch, scopes: scopes}
	web2 := action.Target{User: "ops", Host: "web2"}
	bee := access.Agent("bee")
	assert.False(t, scopes.Reaches(bee, web2))
	assert.Equal(t, []string{"web1"}, e.Tools()[0].Tags)
	_, known := e.o().Hosts[web2.String()]
	assert.False(t, known)

	next := web1Conf()
	next.Hosts["ops@web2"] = action.Conn{Key: "k", KnownHosts: "web2 k k"}
	next.Tags["web2"] = config.Bundle{Exec: &action.Scope{Hosts: []string{"ops@web2"}, Allow: []action.Allow{{Binary: "uptime"}}}}
	reloadTo(t, live, next)
	assert.True(t, scopes.Reaches(bee, web2), "a host a reload gave a tag")
	assert.Equal(t, action.Admitted, scopes.Scope(bee, on(t, "uptime", web2), false).Effect)
	assert.Equal(t, []string{"web1", "web2"}, e.Tools()[0].Tags)
	_, known = e.o().Hosts[web2.String()]
	assert.True(t, known, "the run connects by the hosts in effect")
}

func TestStandingAuthorizationSeesAReload(t *testing.T) {
	run := haRun()
	live := config.NewLive(&config.Config{Orchestrator: config.Orchestrator{Tags: map[string]config.Bundle{"ha": {}}}})
	var p pauses
	s := standingIn(live, &fakeRuns{run: run, has: true}, p.pause)
	got, _ := s.Covers(context.Background(), "writer-a", "Write")
	assert.Equal(t, gate.NotCovered, got, "no tag cleared for it")

	reloadTo(t, live, config.Orchestrator{UnattendedTags: []string{"ha"}, Tags: map[string]config.Bundle{"ha": {}}})
	got, _ = s.Covers(context.Background(), "writer-a", "Write")
	assert.Equal(t, gate.Covered, got, "the tag a reload cleared")
}
