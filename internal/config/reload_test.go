package config

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mesh"
)

func TestEverySettingSaysWhetherAReloadTakesIt(t *testing.T) {
	typ := reflect.TypeFor[Orchestrator]()
	fields := map[string]bool{}
	for i := range typ.NumField() {
		f := typ.Field(i)
		fields[f.Name] = true
		if !f.IsExported() {
			from, ok := derived[f.Name]
			assert.True(t, ok, "field %s names no setting it is made from", f.Name)
			_, classed := orchestratorReach[from]
			assert.True(t, classed, "field %s is made from %s, which is no classed setting", f.Name, from)
			continue
		}
		r, ok := orchestratorReach[f.Name]
		assert.True(t, ok, "setting %s (%s) is neither reloadable nor restart-only", f.Name, settingName(f))
		assert.Contains(t, []Reach{Reloadable, RestartOnly}, r, f.Name)
	}
	for name := range orchestratorReach {
		assert.True(t, fields[name], "%s is classed but is no setting", name)
	}
	for name := range derived {
		assert.True(t, fields[name], "%s is said to be derived but is no field", name)
	}
}

func TestADiffSortsWhatChangedByWhenItTakesEffect(t *testing.T) {
	cur := &Config{Orchestrator: Orchestrator{Listen: "127.0.0.1:1", Tags: map[string]Bundle{"a": {}}}, Profiles: []core.Profile{{Name: "x"}}}
	same := &Config{Orchestrator: Orchestrator{Listen: "127.0.0.1:1", Tags: map[string]Bundle{"a": {}}}, Profiles: []core.Profile{{Name: "x"}}}
	assert.True(t, Diff(cur, same).Empty(), "an equal configuration changes nothing")

	next := &Config{
		Orchestrator: Orchestrator{Listen: "127.0.0.1:2", Tags: map[string]Bundle{"a": {}, "b": {}}, Gate: Gate{AutoAllow: []string{"read"}}},
		Profiles:     []core.Profile{{Name: "y"}},
		Mesh:         &mesh.Document{},
	}
	d := Diff(cur, next)
	assert.False(t, d.Empty())
	assert.Equal(t, []string{"gate", "profiles", "tags"}, d.Reloadable, "named as the file names them")
	assert.Equal(t, []string{"listen", "mesh"}, d.RestartOnly)

	managed := &Config{Orchestrator: Orchestrator{Listen: "127.0.0.1:1", Tags: map[string]Bundle{"a": {}}, managedChannels: map[string]bool{"c": true}}, Profiles: []core.Profile{{Name: "x"}}}
	assert.Equal(t, []string{"channels"}, Diff(cur, managed).Reloadable, "a channel moved into the managed file changes the channels")
	managed.Orchestrator.Level = 3
	assert.Equal(t, []string{"channels", "level"}, Diff(cur, managed).Reloadable, "and still does beside another change")
	managed.Orchestrator.Channels = []Channel{{Name: "c"}}
	assert.Equal(t, []string{"channels", "level"}, Diff(cur, managed).Reloadable, "named once when the channels changed too")
	managed.Orchestrator.Listen = "127.0.0.1:9"
	d = Diff(cur, managed)
	assert.Equal(t, []string{"channels", "level"}, d.Reloadable)
	assert.Equal(t, []string{"listen"}, d.RestartOnly, "beside a restart-only change too")
}

func TestLiveReplacesOnlyTheVersionInEffect(t *testing.T) {
	a, b, c := &Config{}, &Config{}, &Config{}
	l := NewLive(a)
	require.Same(t, a, l.Current())
	assert.True(t, l.Replace(a, b))
	assert.Same(t, b, l.Current())
	assert.False(t, l.Replace(a, c), "a reload that read a version no longer in effect")
	assert.Same(t, b, l.Current())
	assert.Equal(t, b.Orchestrator, l.Orchestrator())
}
