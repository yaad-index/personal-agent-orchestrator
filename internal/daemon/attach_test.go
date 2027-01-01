package daemon

import (
	"context"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agentops"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

type allowOnly access.Action

func (o allowOnly) Allow(_ access.Subject, a access.Action, _ access.Resource) bool {
	return a == access.Action(o)
}

// TestAnAgentsSessionIsWhereTheNodeRunsIt asks a running node where an agent's
// terminal is, then attaches nothing but checks tmux has that session there.
func TestAnAgentsSessionIsWhereTheNodeRunsIt(t *testing.T) {
	n := startNode(t, map[string]string{"bee": ""})
	ctx := context.Background()

	_, err := n.client.AgentSession(ctx, "bee")
	require.Error(t, err, "not started yet")
	assert.Contains(t, err.Error(), "409")
	assert.Contains(t, err.Error(), "start it first")

	require.NoError(t, n.client.AgentAction(ctx, "bee", "start"))
	s, err := n.client.AgentSession(ctx, "bee")
	require.NoError(t, err)
	assert.Equal(t, n.sock, s.Socket)
	assert.Equal(t, "pao-bee", s.Session)
	assert.NoError(t, exec.Command("tmux", "-L", s.Socket, "has-session", "-t", "="+s.Session).Run(), "the session is there to attach to")

	_, err = n.client.AgentSession(ctx, "moth")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "404")
}

func TestAnAgentsSessionNeedsTheOperatorsLifecycleAccess(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "bee"}, registry.TempInfo{}))
	api := lifecycleAPI{auth: allowOnly(access.Watch), life: lifecycle{reg: reg}, socket: "pao"}
	_, err := api.Session(context.Background(), access.Operator, "bee")
	require.Error(t, err, "watching is not attaching")
	assert.Contains(t, err.Error(), `no agent "bee"`, "told no more than for an agent that is not there")
}

func TestAttachTracksTheAgentWhenFocusMoves(t *testing.T) {
	n := startNode(t, map[string]string{"bee": ""})
	ctx := t.Context()
	require.NoError(t, n.client.AgentAction(ctx, "bee", "start"))
	s, err := n.client.AgentSession(ctx, "bee")
	require.NoError(t, err)
	require.Regexp(t, `^@[0-9]+\.%[0-9]+$`, s.Pane)
	target := "=" + s.Session + ":" + s.Pane
	require.NoError(t, exec.CommandContext(ctx, "tmux", "-L", s.Socket, "split-window", "-t", target, "cat").Run())
	n.restartInPlace(t)
	active, err := n.client.AgentSession(ctx, "bee")
	require.NoError(t, err)
	require.Equal(t, s, active)
	require.NoError(t, exec.CommandContext(ctx, "tmux", "-L", s.Socket, "kill-pane", "-t", target).Run())
	_, err = n.client.AgentSession(ctx, "bee")
	require.ErrorContains(t, err, "409")
}

func TestAgentAccessRequiresOwnershipEvenWithAGrant(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "bee", User: "owner"}, registry.TempInfo{}))
	api := agentops.Service{Reach: reach.Agents{Auth: allowOnly(access.Kill), Lookup: reg.Lookup}, Registry: reg, Temps: &temp.Manager{Registry: reg, Auth: allowOnly(access.Kill)}}
	_, err := api.Kill(t.Context(), reach.Person("other"), "bee", true)
	require.ErrorIs(t, err, apitypes.ErrNotFound)
	// Only the owner reaches the manager, which reserves NoCollect for the operator.
	_, err = api.Kill(t.Context(), reach.Person("owner"), "bee", true)
	require.ErrorIs(t, err, apitypes.ErrForbidden)
	for _, action := range []access.Action{access.Lifecycle, access.Watch} {
		require.Error(t, locateFor(allowOnly(action), access.Person("other"), action, reg, "bee"))
		require.NoError(t, locateFor(allowOnly(action), access.Person("owner"), action, reg, "bee"))
		require.NoError(t, locateFor(allowOnly(action), access.Operator, action, reg, "bee"))
	}
}
