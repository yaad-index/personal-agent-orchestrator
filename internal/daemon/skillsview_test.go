package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

func skillsPage(t *testing.T, o config.Orchestrator, ids subjectLister, ps ...core.Profile) (local.SkillsJSON, *skillRefresher, *registry.Registry) {
	t.Helper()
	reg := registry.New()
	for _, p := range ps {
		require.NoError(t, reg.Add(p))
	}
	var said told
	var n noticed
	ref := newSkillRefresher(skillDeliverer{o: fixed(o), ids: ids}, reg, time.Hour, said.tell, n.notice)
	v, err := skillsView(fixed(o), reg, ids, ref)(context.Background())
	require.NoError(t, err)
	return v, ref, reg
}

func TestTheSkillsPageListsEachSourceWithTheTagsCarryingEachSkill(t *testing.T) {
	node := skillDir(t, "shelve", "lights")
	o := config.Orchestrator{Skills: node, Tags: map[string]config.Bundle{
		"books": {Skills: []string{"shelve"}}, "home": {Skills: []string{"lights", "shelve"}},
		"a1": {Skills: []string{"shelve"}}, "c3": {Skills: []string{"shelve"}}, "e5": {Skills: []string{"shelve"}},
	}}
	broken := t.TempDir()
	v, _, _ := skillsPage(t, o, sourced{"alice": skillDir(t, "lights"), "bob": "", "carol": broken})

	assert.Equal(t, local.SkillSourceJSON{Dir: node, Skills: []local.SkillJSON{
		{Name: "lights", File: "lights.md", Description: "about lights", Tags: []string{"home"}},
		{Name: "shelve", File: "shelve.md", Description: "about shelve", Tags: []string{"a1", "books", "c3", "e5", "home"}},
	}}, v.Node, "in order of name, each with the tags carrying it")
	require.Len(t, v.Users, 2, "only people who keep a source")
	assert.Equal(t, "alice", v.Users[0].Owner)
	assert.Equal(t, []local.SkillJSON{{Name: "lights", File: "lights.md", Description: "about lights", Tags: []string{"home"}}}, v.Users[0].Skills)
	assert.Equal(t, "carol", v.Users[1].Owner)
	assert.Contains(t, v.Users[1].Error, broken, "a source that does not read says why")
	assert.Equal(t, []local.SkillJSON{}, v.Users[1].Skills)

	v, _, _ = skillsPage(t, config.Orchestrator{}, nil)
	assert.Equal(t, local.SkillSourceJSON{Skills: []local.SkillJSON{}}, v.Node, "a node with no source")
}

func TestTheSkillsPageShowsWhatEachAgentResolvesToAndFromWhere(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve", "lights"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights", "notes"}}}}
	ids := sourced{"alice": skillDir(t, "lights")}
	remote := skilled("r", "", "books")
	remote.Node = "elsewhere"
	v, _, _ := skillsPage(t, o, ids, skilled("a", "alice", "alice", "books"), skilled("b", "", "books"), skilled("c", "", "plain"), remote)
	require.Len(t, v.Agents, 3, "an agent on another node is not this node's to deliver to")

	a := v.Agents[0]
	assert.Equal(t, "a", a.Agent)
	assert.Equal(t, "alice", a.User)
	assert.Equal(t, "CLAUDE.md", a.Instructions)
	assert.Equal(t, []local.ResolvedSkillJSON{
		{Name: "lights", Description: "about lights", From: "user"},
		{Name: "shelve", Description: "about shelve", From: "node"},
	}, a.Skills, "alice's own over the node's")
	assert.Equal(t, []string{"notes"}, a.Missing)
	assert.Empty(t, a.Error)
	assert.Nil(t, a.Delivered, "nothing delivered since start")
	assert.Equal(t, []string{}, a.Problems)

	assert.Equal(t, "node", v.Agents[1].Skills[0].From, "no user: the node's alone")
	assert.Equal(t, []local.ResolvedSkillJSON{}, v.Agents[2].Skills)
	assert.Equal(t, []string{}, v.Agents[2].Missing)

	ids["alice"] = t.TempDir()
	v, _, _ = skillsPage(t, o, ids, skilled("a", "alice", "alice", "books"))
	assert.Contains(t, v.Agents[0].Error, "does not read", "a source it looks in that does not read")
	assert.Equal(t, []local.ResolvedSkillJSON{}, v.Agents[0].Skills)
	assert.Equal(t, []string{}, v.Agents[0].Missing)
}

func TestTheSkillsPageShowsWhatWasLastDeliveredAndToldWhileAnAgentRuns(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}}}
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	_, ref, reg := skillsPage(t, o, sourced{}, p)
	require.NoError(t, reg.SetState("a", core.Running))
	ref.refresh(context.Background(), "a")

	v, err := skillsView(fixed(o), reg, sourced{}, ref)(context.Background())
	require.NoError(t, err)
	a := v.Agents[0]
	assert.True(t, a.Running)
	assert.Equal(t, []string{"shelve"}, a.Delivered)
	assert.False(t, a.Pending, "a name in no source is not pending: delivering again would not change it")
	require.Len(t, a.Problems, 1)
	assert.Contains(t, a.Problems[0], "lights", "the missing skill, as the operator was told")

	require.NoError(t, os.WriteFile(filepath.Join(o.Skills, "lights.md"), []byte("# lights\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(o.Skills, "index.yaml"), []byte("skills:\n  - {name: shelve, file: shelve.md, description: about shelve}\n  - {name: lights, file: lights.md, description: about lights}\n"), 0o600))
	ref.refresh(context.Background(), "a")
	v, err = skillsView(fixed(o), reg, sourced{}, ref)(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"lights", "shelve"}, v.Agents[0].Delivered)
	assert.Equal(t, []string{}, v.Agents[0].Problems, "a problem gone is no longer shown")
	assert.False(t, v.Agents[0].Pending)

	// the most usual edit: a skill's text changes and its name stays
	require.NoError(t, os.WriteFile(filepath.Join(o.Skills, "shelve.md"), []byte("# shelve, rewritten\n"), 0o600))
	v, err = skillsView(fixed(o), reg, sourced{}, ref)(context.Background())
	require.NoError(t, err)
	assert.True(t, v.Agents[0].Pending, "a skill's file changed since it was delivered")
	ref.refresh(context.Background(), "a")
	v, err = skillsView(fixed(o), reg, sourced{}, ref)(context.Background())
	require.NoError(t, err)
	assert.False(t, v.Agents[0].Pending, "delivered again")

	require.NoError(t, os.WriteFile(filepath.Join(o.Skills, "index.yaml"), []byte("skills:\n  - {name: shelve, file: shelve.md, description: about shelving}\n  - {name: lights, file: lights.md, description: about lights}\n"), 0o600))
	v, err = skillsView(fixed(o), reg, sourced{}, ref)(context.Background())
	require.NoError(t, err)
	assert.True(t, v.Agents[0].Pending, "a skill's description changed")

	require.NoError(t, os.WriteFile(filepath.Join(o.Skills, "index.yaml"), []byte("skills:\n  - {name: shelve, file: shelve.md, description: about shelving}\n"), 0o600))
	v, err = skillsView(fixed(o), reg, sourced{}, ref)(context.Background())
	require.NoError(t, err)
	assert.True(t, v.Agents[0].Pending, "a skill gone from the source")
	ref.refresh(context.Background(), "a")

	require.NoError(t, os.WriteFile(filepath.Join(o.Skills, "index.yaml"), []byte("skills: [{name: Bad}]\n"), 0o600))
	v, err = skillsView(fixed(o), reg, sourced{}, ref)(context.Background())
	require.NoError(t, err)
	assert.NotEmpty(t, v.Agents[0].Error)
	assert.False(t, v.Agents[0].Pending, "a source that does not read leaves what was delivered as it is: nothing is pending")
	require.NoError(t, os.WriteFile(filepath.Join(o.Skills, "index.yaml"), []byte("skills:\n  - {name: shelve, file: shelve.md, description: about shelving}\n"), 0o600))

	require.NoError(t, reg.SetState("a", core.Stopped))
	require.NoError(t, os.WriteFile(filepath.Join(o.Skills, "shelve.md"), []byte("# shelve, again\n"), 0o600))
	v, err = skillsView(fixed(o), reg, sourced{}, ref)(context.Background())
	require.NoError(t, err)
	assert.False(t, v.Agents[0].Pending, "a stopped agent has nothing pending: its next start delivers afresh")
	ref.forget("a")
	v, err = skillsView(fixed(o), reg, sourced{}, ref)(context.Background())
	require.NoError(t, err)
	assert.False(t, v.Agents[0].Running)
	assert.Nil(t, v.Agents[0].Delivered, "forgotten when it stops")
	assert.False(t, v.Agents[0].Pending)
}
