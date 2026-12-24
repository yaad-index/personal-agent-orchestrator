package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mesh/directory"
	pb "github.com/yaad-index/personal-agent-orchestrator/internal/mesh/meshpb"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mesh/transport"
)

// The deadlines of the commands the master sends. A spawn waits for the agent to
// become ready on the other node, so it gets longer than a call that only changes
// state there.
const (
	spawnCallTimeout = 2 * time.Minute
	killCallTimeout  = time.Minute
	readCallTimeout  = 30 * time.Second
)

// watchAdmittedHeader is what a node sends back, as call metadata, once it has
// admitted a watch.
const watchAdmittedHeader = "pao-watch"

// operatorViewer is the viewer the operator's token stands for.
const operatorViewer = "operator"

// meshCommands is the master's side of the command plane: it sends the operator's
// requests to the node that holds the agent or the harvest. The operator's token has
// already authorized each one at the local channel, so the node is told to act
// without deciding it again, and is told who asked for the record.
type meshCommands struct {
	self string
	node *transport.Node
	dir  *directory.Directory
	// holds says whether this node, the master, has an agent of the name.
	holds func(name string) bool
}

func newRequestID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// requireMaster refuses a command from a node that is not the master: the commands
// are the master's alone, and a secondary's dial would be refused by the node.
func (c meshCommands) requireMaster() error {
	if !c.node.Membership().IsMaster() {
		return fmt.Errorf("%w: this node is not the master, so it does not command other nodes", local.ErrForbidden)
	}
	return nil
}

// fromStatus turns what a node answered into the error the local channel maps to a
// status code, keeping the node's own words.
func fromStatus(err error) error {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return err
	}
	var kind error
	switch st.Code() {
	case codes.NotFound:
		kind = local.ErrNotFound
	case codes.InvalidArgument:
		kind = local.ErrBadRequest
	case codes.AlreadyExists:
		kind = local.ErrConflict
	case codes.PermissionDenied:
		kind = local.ErrForbidden
	case codes.FailedPrecondition:
		kind = local.ErrConflict
	case codes.ResourceExhausted:
		kind = local.ErrBusy
	default:
		return errors.New(st.Message())
	}
	return translated{kind, errors.New(st.Message())}
}

// Spawn asks a node for a temporary agent. When the agent was created but is not
// ready, the name comes back with the error, as for a local spawn.
func (c meshCommands) Spawn(ctx context.Context, nodeID, recipe, name, channel string) (string, error) {
	if err := c.requireMaster(); err != nil {
		return "", err
	}
	if name != "" && (c.dir.Has(name) || c.holds(name)) {
		return "", translated{local.ErrConflict, fmt.Errorf("the name %q is already held by an agent in the mesh", name)}
	}
	conn, err := c.node.Dial(nodeID)
	if err != nil {
		return "", translated{local.ErrBadRequest, err}
	}
	id, err := newRequestID()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, spawnCallTimeout)
	defer cancel()
	res, err := pb.NewNodeClient(conn).Spawn(ctx, &pb.SpawnRequest{
		RequestId: id, Recipe: recipe, Name: name, Channel: channel, Requester: "operator",
	})
	if err != nil {
		return "", fromStatus(err)
	}
	if res.GetNotReady() != "" {
		return res.GetName(), translated{local.ErrNotReady, errors.New(res.GetNotReady())}
	}
	return res.GetName(), nil
}

// Kill tears down a temporary agent on the node that holds it, found by name,
// harvesting it there first unless noCollect (ADR-0092).
func (c meshCommands) Kill(ctx context.Context, e directory.Entry, noCollect bool) (local.KillJSON, error) {
	if err := c.requireMaster(); err != nil {
		return local.KillJSON{}, err
	}
	if !e.Agent.GetTemporary() {
		return local.KillJSON{}, translated{local.ErrBadRequest, fmt.Errorf("%q is not a temporary agent", e.Agent.GetName())}
	}
	conn, err := c.node.Dial(e.Node)
	if err != nil {
		return local.KillJSON{}, err
	}
	id, err := newRequestID()
	if err != nil {
		return local.KillJSON{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, killCallTimeout)
	defer cancel()
	res, err := pb.NewNodeClient(conn).KillTemp(ctx, &pb.AgentRef{RequestId: id, Agent: e.Agent.GetName(), Requester: "operator", NoCollect: noCollect})
	if err != nil {
		return local.KillJSON{}, fromStatus(err)
	}
	if res.GetNotCollected() {
		return local.KillJSON{WorkdirKept: res.GetWorkdirKept(), NotCollected: true}, nil
	}
	return local.KillJSON{
		Harvest: harvest.Manifest{
			ID: qualify(e.Node, res.GetHarvestId()), Agent: e.Agent.GetName(), Tags: e.Agent.GetTags(),
			Requester: "operator", Complete: res.GetComplete(), Bytes: res.GetBytes(),
		},
		WorkdirKept: res.GetWorkdirKept(),
	}, nil
}

// qualify names a harvest by the node that holds it. A node id has no colon.
func qualify(node, id string) string { return node + ":" + id }

// split reads a harvest id: a node-qualified one names the node it is on, an
// unqualified one is this node's. A prefix that is not a node of the mesh is part
// of a local id.
func (c meshCommands) split(id string) (node, rest string) {
	if n, r, ok := strings.Cut(id, ":"); ok {
		if c.node.Knows(n) {
			return n, r
		}
	}
	return "", id
}

func (c meshCommands) client(nodeID string) (pb.NodeClient, error) {
	if err := c.requireMaster(); err != nil {
		return nil, err
	}
	conn, err := c.node.Dial(nodeID)
	if err != nil {
		return nil, translated{local.ErrBadRequest, err}
	}
	return pb.NewNodeClient(conn), nil
}

func (c meshCommands) Harvests(ctx context.Context, nodeID string) ([]harvest.Manifest, error) {
	cl, err := c.client(nodeID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, readCallTimeout)
	defer cancel()
	res, err := cl.ListHarvests(ctx, &pb.ListHarvestsRequest{})
	if err != nil {
		return nil, fromStatus(err)
	}
	var out []harvest.Manifest
	for _, m := range res.GetHarvests() {
		out = append(out, manifestFrom(nodeID, m))
	}
	return out, nil
}

func (c meshCommands) Harvest(ctx context.Context, nodeID, id string) (harvest.Manifest, error) {
	cl, err := c.client(nodeID)
	if err != nil {
		return harvest.Manifest{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, readCallTimeout)
	defer cancel()
	m, err := cl.GetHarvest(ctx, &pb.HarvestRef{Id: id})
	if err != nil {
		return harvest.Manifest{}, fromStatus(err)
	}
	return manifestFrom(nodeID, m), nil
}

func (c meshCommands) HarvestFile(ctx context.Context, nodeID, id, path string) ([]byte, error) {
	cl, err := c.client(nodeID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, readCallTimeout)
	defer cancel()
	f, err := cl.ReadHarvestFile(ctx, &pb.HarvestFileRef{Id: id, Path: path})
	if err != nil {
		return nil, fromStatus(err)
	}
	return f.GetContent(), nil
}

func (c meshCommands) DeleteHarvest(ctx context.Context, nodeID, id string) error {
	cl, err := c.client(nodeID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, readCallTimeout)
	defer cancel()
	_, err = cl.DeleteHarvest(ctx, &pb.HarvestRef{Id: id})
	return fromStatus(err)
}

func manifestFrom(node string, m *pb.HarvestManifest) harvest.Manifest {
	out := harvest.Manifest{
		ID: qualify(node, m.GetId()), Agent: m.GetAgent(), Tags: m.GetTags(), Requester: m.GetRequester(),
		Complete: m.GetComplete(), Bytes: m.GetBytes(), SkippedTotal: int(m.GetSkippedTotal()),
	}
	if t, err := time.Parse(time.RFC3339, m.GetTime()); err == nil {
		out.Time = t
	}
	for _, f := range m.GetFiles() {
		out.Files = append(out.Files, harvest.File{Path: f.GetPath(), Size: f.GetSize()})
	}
	return out
}

// SetStream tells a node to bind an agent's output to one of its channels. The
// channel is named as the node knows it.
func (c meshCommands) SetStream(ctx context.Context, nodeID, person, agent, channel string, level int) error {
	cl, err := c.client(nodeID)
	if err != nil {
		return err
	}
	id, err := newRequestID()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, readCallTimeout)
	defer cancel()
	_, err = cl.SetStream(ctx, &pb.StreamRequest{RequestId: id, Agent: agent, Channel: channel, Level: int32(level), Viewer: operatorViewer, Person: person})
	return fromStatus(err)
}

var viewActions = map[string]pb.ViewAction{
	"pause": pb.ViewAction_VIEW_ACTION_PAUSE, "resume": pb.ViewAction_VIEW_ACTION_RESUME, "backtrack": pb.ViewAction_VIEW_ACTION_BACKTRACK,
}

// View carries the operator's pause, resume or backtrack to the node that renders
// the agent's output.
func (c meshCommands) View(ctx context.Context, nodeID, agent, action string, level, entries int) error {
	act, ok := viewActions[action]
	if !ok {
		return translated{local.ErrBadRequest, fmt.Errorf("a view action is pause, resume or backtrack, not %q", action)}
	}
	cl, err := c.client(nodeID)
	if err != nil {
		return err
	}
	id, err := newRequestID()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, readCallTimeout)
	defer cancel()
	_, err = cl.View(ctx, &pb.ViewRequest{RequestId: id, Viewer: operatorViewer, Agent: agent, Action: act, Level: int32(level), Entries: int32(entries)})
	return fromStatus(err)
}

// Decide carries the operator's answer to a gate question to the node that asked it.
// The question is named as the operator saw it, with the node's id. A question the
// node no longer has, because it was answered or its time ran out, is the same
// not-found a node outside a mesh gives.
func (c meshCommands) Decide(ctx context.Context, nodeID, question string, ans gate.Answer) error {
	cl, err := c.client(nodeID)
	if err != nil {
		return err
	}
	id, err := newRequestID()
	if err != nil {
		return err
	}
	d := pb.Decision_DECISION_DENY
	switch {
	case ans.Allow && ans.Remember:
		d = pb.Decision_DECISION_ALWAYS
	case ans.Allow:
		d = pb.Decision_DECISION_ALLOW
	}
	ctx, cancel := context.WithTimeout(ctx, readCallTimeout)
	defer cancel()
	_, err = cl.Decide(ctx, &pb.DecideRequest{RequestId: id, QuestionId: question, Decision: d, Reason: ans.Reason, Scope: string(ans.Scope)})
	return fromStatus(err)
}

// Lifecycle starts, stops or restarts a configured agent on the node that holds it.
// A start or restart that left the agent not ready is the not-ready error, as for a
// spawn.
func (c meshCommands) Lifecycle(ctx context.Context, nodeID, agent, action string) error {
	cl, err := c.client(nodeID)
	if err != nil {
		return err
	}
	id, err := newRequestID()
	if err != nil {
		return err
	}
	timeout := killCallTimeout
	call := cl.Kill
	switch action {
	case "start":
		timeout, call = spawnCallTimeout, cl.Launch
	case "restart":
		timeout, call = spawnCallTimeout, cl.Restart
	case "stop":
	default:
		return translated{local.ErrBadRequest, fmt.Errorf("an agent action is start, stop or restart, not %q", action)}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := call(ctx, &pb.AgentRef{RequestId: id, Agent: agent, Requester: operatorViewer})
	if err != nil {
		return fromStatus(err)
	}
	if res.GetNotReady() != "" {
		return translated{local.ErrNotReady, errors.New(res.GetNotReady())}
	}
	return nil
}

// Watch streams an agent's rendered output from the node that holds it (ADR-0018)
// to emit, after calling opened once the node has admitted the watch. It runs until
// ctx is done, which is the operator stopping it and returns nil, or the node ends
// it: the connection dropped, or the node's epoch moved. A watch has no deadline of
// its own; the connection's keepalive finds a node that has hung.
func (c meshCommands) Watch(ctx context.Context, nodeID, agent string, level, entries int, opened func(), emit func(local.WatchLineJSON) error) error {
	if err := c.requireMaster(); err != nil {
		return err
	}
	conn, err := c.node.Dial(nodeID)
	if err != nil {
		return translated{local.ErrBadRequest, err}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st, err := pb.NewNodeClient(conn).Watch(ctx, &pb.WatchRequest{Agent: agent, Level: int32(level), Entries: int32(entries)})
	if err != nil {
		return fromStatus(err)
	}
	// The node sends a header once it has admitted the watch. A refusal (an agent it
	// does not hold, a bad level, its bound) is a status with no header, and is read
	// from the stream, so it is known before anything is shown.
	md, err := st.Header()
	if err != nil {
		return fromStatus(err)
	}
	if len(md.Get(watchAdmittedHeader)) == 0 {
		if _, err := st.Recv(); err != nil {
			return fromStatus(err)
		}
		return errors.New("the node sent output without admitting the watch")
	}
	opened()
	for {
		e, err := st.Recv()
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, io.EOF):
			return errors.New("the node ended the watch")
		case err != nil:
			return fromStatus(err)
		}
		if err := emit(local.WatchLineJSON{Time: e.GetTime(), Text: e.GetText(), History: e.GetHistory()}); err != nil {
			return err
		}
	}
}
