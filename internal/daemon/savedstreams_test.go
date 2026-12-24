package daemon

import (
	"context"
	pb "github.com/yaad-index/personal-agent-orchestrator/internal/mesh/meshpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

// restart is a node started again on the rig's state: a new layer state, the same
// state directory.
func (r *streamRig) restart(t *testing.T) *streamControl {
	t.Helper()
	r.layer.Unbind("bee")
	saved, err := loadSavedStreams(filepath.Join(r.dir, "streams.json"))
	require.NoError(t, err)
	sc := &streamControl{layer: r.layer, reg: r.reg, views: newViews(), level: 1, saved: saved, send: r.sc.send}
	sc.restore()
	return sc
}

// A stream binding outlives a restart of the node (ADR-0026 point 8); a pause
// does not.
func TestAStreamBindingIsKeptAcrossARestart(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", "chat", 3, operatorViewer))
	require.NoError(t, r.sc.Pause("bee", operatorViewer))

	sc := r.restart(t)
	ch, ok := r.layer.Bound("bee")
	require.True(t, ok)
	assert.Equal(t, "chat", ch)
	level, viewer := sc.views.info("bee")
	assert.Equal(t, 3, level)
	assert.Equal(t, operatorViewer, viewer)
	assert.False(t, sc.views.hold("bee", core.Message{Text: "x"}), "a pause is not kept")
}

func TestClearingAStreamForgetsItAcrossARestart(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", "chat", 3, operatorViewer))
	require.NoError(t, r.sc.SetStream("bee", "", 0, operatorViewer))
	r.restart(t)
	_, ok := r.layer.Bound("bee")
	assert.False(t, ok)
	assert.Empty(t, r.sc.saved.all())
}

func TestLettingABindingGoForgetsItAcrossARestart(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", "chat", 3, operatorViewer))
	bindings{r.layer, r.sc.views, r.sc.saved}.Unbind("bee")
	r.restart(t)
	_, ok := r.layer.Bound("bee")
	assert.False(t, ok, "a temporary agent's name spawned again does not inherit the binding")
}

func TestARestoreDropsABindingWhoseAgentOrChannelIsGone(t *testing.T) {
	r := newStreamRig(t)
	path := filepath.Join(r.dir, "streams.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"bee":{"channel":"gone"},"ghost":{"channel":"chat"}}`), 0o600))
	r.restart(t)
	_, ok := r.layer.Bound("bee")
	assert.False(t, ok)
	saved, err := loadSavedStreams(path)
	require.NoError(t, err)
	assert.Empty(t, saved.all(), "both are dropped from the file too")
}

// A binding that cannot be kept is not made: what the node does and what it would
// do after a restart do not part.
func TestABindingThatCannotBeKeptIsNotMade(t *testing.T) {
	r := newStreamRig(t)
	r.sc.saved.path = filepath.Join(r.dir, "missing", "streams.json")
	err := r.sc.SetStream("bee", "chat", 3, operatorViewer)
	require.Error(t, err)
	_, ok := r.layer.Bound("bee")
	assert.False(t, ok)
	assert.Empty(t, r.sc.saved.all())
}

func TestABindingToAChannelThatDoesNotExistIsRefusedAndNotKept(t *testing.T) {
	r := newStreamRig(t)
	err := r.sc.SetStream("bee", "nope", 3, operatorViewer)
	require.ErrorIs(t, err, temp.ErrBadRequest)
	assert.Contains(t, err.Error(), `no channel "nope"`)
	assert.Empty(t, r.sc.saved.all())
}

func TestACorruptBindingsFileStopsTheStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "streams.json")
	require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))
	_, err := loadSavedStreams(path)
	assert.Error(t, err)
}

// The chat commands run the operator surface's own operations (ADR-0026 point 2).
func TestChatCommandsRunTheOperatorsOperations(t *testing.T) {
	r := newStreamRig(t)
	c := chatCommands{streams: &streamAPI{streams: r.sc, owners: owners{channels: []config.Channel{{Name: "chat", Owner: "alice"}}, node: "alice"}}}
	alice := command.By{Person: "alice", Operator: true}
	require.NoError(t, c.SetStream(context.Background(), alice, "bee", "chat", 2))
	ch, ok := r.layer.Bound("bee")
	require.True(t, ok)
	assert.Equal(t, "chat", ch)
	_, viewer := r.sc.views.info("bee")
	assert.Equal(t, operatorViewer, viewer, "a chat command acts as the operator's view")

	require.NoError(t, c.View(context.Background(), alice, "bee", "pause"))
	assert.True(t, r.sc.views.hold("bee", core.Message{Text: "x"}))
	require.NoError(t, c.View(context.Background(), alice, "bee", "resume"))

	err := c.SetStream(context.Background(), alice, "ghost", "chat", 2)
	require.Error(t, err)
	assert.Equal(t, `no agent "ghost"`, err.Error(), "the operator surface's own words")
}

// A stream is a binding (ADR-0128 point 3): only the channel's owner makes it,
// and only of their own user's agent; the view controls are the operator's on
// every channel, and an owner's on theirs (point 2).
func TestAStreamIsMadeOnlyByTheChannelsOwnerOfTheirOwnAgent(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.reg.Add(core.Profile{Name: "wasp", User: "bob", Transcript: core.Transcript{Format: "claude-code", Path: r.transcript}}))
	auth := access.Matrix{Grants: grantsOf{
		"operator":   {{Subject: access.Operator, Kind: access.ResourceAgent, Name: "bee"}, {Subject: access.Operator, Kind: access.ResourceAgent, Name: "wasp"}},
		"person:bob": {{Subject: access.Person("bob"), Kind: access.ResourceAgent, Name: "wasp"}},
	}}
	c := chatCommands{streams: &streamAPI{auth: auth, streams: r.sc, owners: owners{channels: []config.Channel{{Name: "chat", Owner: "bob"}}, node: "alice"}}}
	ctx := context.Background()
	alice := command.By{Person: "alice", Operator: true}
	bob := command.By{Person: "bob"}

	err := c.SetStream(ctx, alice, "wasp", "chat", 2)
	assert.Equal(t, `no channel "chat"`, err.Error(), "the operator binding bob's agent to bob's channel: refused as unknown")
	err = c.SetStream(ctx, bob, "bee", "chat", 2)
	assert.Equal(t, `no agent "bee"`, err.Error(), "an agent out of bob's reach is unknown to him")
	err = c.SetStream(ctx, alice, "wasp", "local", 2)
	assert.ErrorContains(t, err, `channel local is alice's and agent "wasp" is bob's`, "and another user's agent, on the operator's own channel")
	assert.ErrorIs(t, c.SetStream(ctx, command.By{Operator: true}, "bee", "local", 2), errNoPerson, "a caller with no identity")
	_, bound := r.layer.Bound("wasp")
	assert.False(t, bound, "nothing is bound")

	require.NoError(t, c.SetStream(ctx, bob, "wasp", "chat", 2), "bob binds his own agent to his own channel")
	ch, _ := r.layer.Bound("wasp")
	assert.Equal(t, "chat", ch)
	require.NoError(t, c.View(ctx, bob, "wasp", "pause"), "the owner's view controls on his channel")
	require.NoError(t, c.View(ctx, alice, "wasp", "resume"), "and the operator's, on every channel")
	assert.Error(t, c.View(ctx, command.By{Person: "carol"}, "wasp", "pause"), "anyone else's are refused")
	assert.Equal(t, `no channel "chat"`, c.SetStream(ctx, alice, "wasp", "", 0).Error(), "the operator lets nothing go from bob's channel")
	require.NoError(t, c.SetStream(ctx, bob, "wasp", "", 0))
}

// A master's stream of an agent on this node is made for the person the master
// names, its own owner, judged on this node's channels (ADR-0128 point 3): never
// as this node's owner, and nothing with no person.
func TestAStreamFromTheMasterIsJudgedAsThePersonItNames(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.reg.Add(core.Profile{Name: "wasp", User: "bob", Transcript: core.Transcript{Format: "claude-code", Path: r.transcript}}))
	s := meshNodeServer{streams: r.sc, owners: owners{channels: []config.Channel{{Name: "chat", Owner: "bob"}}, node: "bob"}}
	ctx := context.Background()
	_, err := s.SetStream(ctx, &pb.StreamRequest{RequestId: "s1", Agent: "wasp", Channel: "chat", Level: 2, Viewer: operatorViewer, Person: "alice"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err), "alice binding bob's agent to bob's channel, though bob owns this node")
	_, err = s.SetStream(ctx, &pb.StreamRequest{RequestId: "s2", Agent: "wasp", Channel: "local", Level: 2, Viewer: operatorViewer, Person: "alice"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err), "and to this node's own channel")
	_, err = s.SetStream(ctx, &pb.StreamRequest{RequestId: "s3", Agent: "wasp", Channel: "chat", Level: 2, Viewer: operatorViewer})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "a master that names no one binds nothing")
	_, err = s.SetStream(ctx, &pb.StreamRequest{RequestId: "s4", Agent: "bee", Channel: "chat", Level: 2, Viewer: operatorViewer, Person: "bob"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err), "bob's channel, of alice's agent")
	_, bound := r.layer.Bound("wasp")
	assert.False(t, bound)
	_, bound = r.layer.Bound("bee")
	assert.False(t, bound)

	_, err = s.SetStream(ctx, &pb.StreamRequest{RequestId: "s5", Agent: "wasp", Channel: "chat", Level: 2, Viewer: operatorViewer, Person: "bob"})
	require.NoError(t, err, "bob's own channel, of his own agent")
	ch, _ := r.layer.Bound("wasp")
	assert.Equal(t, "chat", ch)
	_, err = s.SetStream(ctx, &pb.StreamRequest{RequestId: "s6", Agent: "wasp", Viewer: operatorViewer, Person: "alice"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err), "alice lets nothing go from bob's channel")
	ch, _ = r.layer.Bound("wasp")
	assert.Equal(t, "chat", ch)
}

// An owner's view controls on their channel need only their own reach of the
// agent, not the operator's too (ADR-0128 point 2).
func TestAnOwnersViewNeedsOnlyTheirOwnGrant(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.reg.Add(core.Profile{Name: "wasp", User: "bob", Transcript: core.Transcript{Format: "claude-code", Path: r.transcript}}))
	auth := access.Matrix{Grants: grantsOf{
		"person:bob": {{Subject: access.Person("bob"), Kind: access.ResourceAgent, Name: "wasp"}},
	}}
	c := chatCommands{streams: &streamAPI{auth: auth, streams: r.sc, owners: owners{channels: []config.Channel{{Name: "chat", Owner: "bob"}}, node: "alice"}}}
	ctx := context.Background()
	bob := command.By{Person: "bob"}

	require.NoError(t, c.SetStream(ctx, bob, "wasp", "chat", 2))
	require.NoError(t, c.View(ctx, bob, "wasp", "pause"))
	assert.True(t, r.sc.views.hold("wasp", core.Message{Text: "x"}), "paused")
	require.NoError(t, c.View(ctx, bob, "wasp", "resume"))
	assert.False(t, r.sc.views.hold("wasp", core.Message{Text: "y"}), "resumed")
	assert.Equal(t, `no agent "wasp"`, c.View(ctx, command.By{Person: "alice", Operator: true}, "wasp", "pause").Error(), "the operator, who does not reach it")
}
