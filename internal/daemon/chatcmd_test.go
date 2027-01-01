package daemon

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agentops"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

type agentList []registry.AgentView

func (l agentList) Agents() []registry.AgentView { return l }

// listOnly lets the operator list the agents named, and nothing else.
type listOnly map[string]bool

func (m listOnly) Allow(s access.Subject, a access.Action, r access.Resource) bool {
	return s == access.Operator && a == access.List && r.Kind == access.ResourceAgent && m[r.Name]
}

// /pao agents lists what the operator may see under the access matrix; an agent
// out of reach is left out, as if it did not exist (ADR-0012 point 4).
func TestChatAgentsListsOnlyWhatTheOperatorMaySee(t *testing.T) {
	c := chatapi.Features{AgentFeature: agentops.Service{
		Listed: agentList{
			{Profile: core.Profile{Name: "bee", Tags: []string{"ops"}}, State: core.Running, Instance: 1},
			{Profile: core.Profile{Name: "hidden", Tags: []string{"secret"}}, State: core.Running, Instance: 2},
			{Profile: core.Profile{Name: "wasp"}, State: core.Stopped, Instance: 3},
		}.Agents,
		Reach: reach.Agents{Auth: listOnly{"bee": true, "wasp": true}},
	}}
	got, err := c.Agents(context.Background(), chatapi.By{Operator: true})
	require.NoError(t, err)
	assert.Equal(t, []chatapi.Agent{
		{Name: "bee", Tags: []string{"ops"}, State: "running"},
		{Name: "wasp", Tags: []string{}, State: "stopped"},
	}, got)

	c.AgentFeature.Reach.Auth = nil
	got, err = c.Agents(context.Background(), chatapi.By{Operator: true})
	require.NoError(t, err)
	assert.Len(t, got, 3, "no authorizer is the operator-only fallback, which lets the operator see all")

	// with modes: a mode other than ask is shown. The mode is read by name,
	// so an agent whose name was registered again since the snapshot (hidden,
	// now instance 9) is left out rather than shown with its successor's mode.
	c.AgentFeature.Reach.Instance = func(n string) (uint64, bool) {
		return map[string]uint64{"bee": 1, "hidden": 9, "wasp": 3}[n], true
	}
	c.AgentFeature.Mode = func(string) core.Mode { return core.ModeAuto }
	got, err = c.Agents(context.Background(), chatapi.By{Operator: true})
	require.NoError(t, err)
	modes := map[string]string{}
	for _, a := range got {
		modes[a.Name] = a.Mode
	}
	assert.Equal(t, map[string]string{"bee": "auto", "wasp": "auto"}, modes)
	c.AgentFeature.Mode = func(string) core.Mode { return core.ModeAsk }
	got, err = c.Agents(context.Background(), chatapi.By{Operator: true})
	require.NoError(t, err)
	assert.Empty(t, got[0].Mode, "ask is not shown")
}

// Whether an agent is listed to a person, and the tags and state it shows,
// come from one snapshot of its registration: if the name is registered again
// for them after the snapshot, the agent of the snapshot is still not theirs
// to see (#1142).
func TestAPersonIsNotListedAnAgentWhoseNameTheyTookAfterTheSnapshot(t *testing.T) {
	c := chatapi.Features{AgentFeature: agentops.Service{
		Listed: agentList{{Profile: core.Profile{Name: "bee", User: "bob", Tags: []string{"bobs"}}, State: core.Running, Instance: 1}}.Agents,
		Reach: reach.Agents{Auth: allowEvery{},
			Lookup: func(n string) (core.Profile, core.State, bool) {
				return core.Profile{Name: n, User: "alice"}, core.Stopped, true
			},
			Instance: func(string) (uint64, bool) { return 2, true }},
	}}
	got, err := c.Agents(context.Background(), alicePerson)
	require.NoError(t, err)
	assert.Empty(t, got, "bob's bee of the snapshot is not listed to alice")
	got, err = c.Agents(context.Background(), chatapi.By{Person: "bob"})
	require.NoError(t, err)
	assert.Equal(t, []chatapi.Agent{{Name: "bee", Tags: []string{"bobs"}, State: "running"}}, got)
}
