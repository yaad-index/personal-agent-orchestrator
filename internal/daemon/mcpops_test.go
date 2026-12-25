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
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/recipe"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

type stubPlane struct{ killed []string }

func (p *stubPlane) Kill(_ context.Context, pr core.Profile) error {
	p.killed = append(p.killed, pr.Name)
	return nil
}

type stubChannels struct{}

func (stubChannels) HasChannel(string) bool    { return true }
func (stubChannels) Channels() []string        { return []string{"local"} }
func (stubChannels) Bind(string, string) error { return nil }
func (stubChannels) Unbind(string)             {}

// opsOverAManager builds the MCP operations over a real registry, workdir
// provisioner and harvest store, with the default (operator-only) seam.
func opsOverAManager(t *testing.T) (mcpOps, *stubPlane, *harvest.Store, string) {
	t.Helper()
	root := t.TempDir()
	reg := registry.New()
	wd := &workdir.Provisioner{Root: filepath.Join(root, "temp")}
	dir, err := wd.Provision(context.Background(), "tmp-a", workdir.Source{Files: map[string][]byte{"out.txt": []byte("x")}})
	require.NoError(t, err)
	require.NoError(t, reg.AddTemp(core.Profile{Name: "tmp-a", Workdir: dir}, registry.TempInfo{}))
	store := harvest.New(filepath.Join(root, "harvest"), nil)
	plane := &stubPlane{}
	mgr := &temp.Manager{
		Registry: reg, Plane: plane, Channels: stubChannels{}, Workdirs: wd, Harvests: store,
		Recipes: func() (*recipe.Set, error) { return recipe.LoadDir(filepath.Join(root, "recipes")) },
	}
	return mcpOps{reg: reg, mgr: mgr, store: store, recipes: mgr.Recipes}, plane, store, dir
}

func TestMCPOperationsAreMadeAsTheCallerNotAsTheOperator(t *testing.T) {
	ops, plane, store, dir := opsOverAManager(t)
	ctx := context.Background()
	agent := access.Agent("boss")

	_, err := ops.Kill(ctx, agent, "tmp-a", false)
	require.ErrorIs(t, err, temp.ErrNotFound, "an agent's kill is refused by the seam, and looks like no such agent")
	assert.Empty(t, plane.killed)
	assert.DirExists(t, dir)

	_, err = ops.Spawn(ctx, agent, "anything", "x", "", nil, "")
	require.ErrorIs(t, err, temp.ErrNotFound)

	// The operator's kill makes a harvest; the agent cannot see or read it.
	res, err := ops.Kill(ctx, access.Operator, "tmp-a", false)
	require.NoError(t, err)
	assert.True(t, res.Complete)
	list, err := ops.Harvests(agent)
	require.NoError(t, err)
	assert.Empty(t, list)
	_, err = ops.Harvest(agent, res.HarvestID)
	require.ErrorIs(t, err, harvest.ErrNotFound)
	_, err = ops.HarvestFile(agent, res.HarvestID, "out.txt")
	require.ErrorIs(t, err, harvest.ErrNotFound)

	list, err = ops.Harvests(access.Operator)
	require.NoError(t, err)
	require.Len(t, list, 1)
	b, err := ops.HarvestFile(access.Operator, res.HarvestID, "out.txt")
	require.NoError(t, err)
	assert.Equal(t, "x", string(b))
	h, err := ops.Harvest(access.Operator, res.HarvestID)
	require.NoError(t, err)
	assert.Equal(t, "out.txt", h.Files[0].Path)
	_, err = store.Get(access.Operator, res.HarvestID)
	require.NoError(t, err)
	assert.Equal(t, "operator", h.Requester)
	require.NoError(t, os.RemoveAll(dir))
}

// The MCP surface's spawn carries the seed to the manager, which refuses it
// for a recipe whose agents could not be told what they continue.
func TestAnMCPSpawnCarriesItsSeed(t *testing.T) {
	ops, _, _, dir := opsOverAManager(t)
	rdir := filepath.Join(filepath.Dir(filepath.Dir(dir)), "recipes")
	require.NoError(t, os.MkdirAll(rdir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(rdir, "w.yaml"), []byte(`name: w
profile:
  backend: claude-code
  startup:
    command: "run"
    ready_pattern: "READY>"
    ready_timeout: 1s
  transcript:
    format: claude-code
workdir:
  files:
    README.md: hello
`), 0o600))
	_, err := ops.Spawn(context.Background(), access.Operator, "w", "", "", nil, "latest")
	require.ErrorIs(t, err, temp.ErrBadRequest)
	assert.ErrorContains(t, err, "no instructions file")
}

type allowAllAgents struct{}

func (allowAllAgents) Allow(s access.Subject, _ access.Action, _ access.Resource) bool {
	return s.Kind != 0
}

type approveAll struct{}

func (approveAll) Denied(string, json.RawMessage) (string, bool) { return "", false }

func (approveAll) Decide(context.Context, gate.Request) gate.Decision {
	return gate.Decision{Allow: true, Via: "operator", Reason: "ok"}
}

// An agent's owner ends a configured agent's left session through the agent
// tool's request shape: the end-only option stops the session and keeps the
// directory, and without it the end is refused. A temporary agent's end
// without a harvest stays the operator's.
func TestAnMCPKillCanEndALeftConfiguredSessionWithoutAHarvest(t *testing.T) {
	ops, plane, _, dir := opsOverAManager(t)
	ctx := context.Background()
	work := t.TempDir()
	require.NoError(t, ops.reg.Add(core.Profile{Name: "cfg", Workdir: work}))
	require.NoError(t, ops.reg.SetState("cfg", core.Stopped))
	ops.mgr.Auth = allowAllAgents{}
	ops.mgr.Gate = approveAll{}
	ops.mgr.Sessions = func(context.Context) ([]string, error) { return []string{"cfg"}, nil }
	ops.mgr.Leave(map[string]string{"cfg": temp.ReasonNotVerified})
	agent := access.Agent("cfg")

	_, err := ops.Kill(ctx, agent, "cfg", false)
	require.ErrorIs(t, err, temp.ErrCollectUnavailable)
	assert.Empty(t, plane.killed)

	res, err := ops.Kill(ctx, agent, "cfg", true)
	require.NoError(t, err)
	assert.True(t, res.WorkdirRetained)
	assert.Empty(t, res.HarvestID)
	assert.Equal(t, []string{"cfg"}, plane.killed)
	assert.DirExists(t, work)

	_, err = ops.Kill(ctx, agent, "tmp-a", true)
	require.Error(t, err, "ending a temporary agent without a harvest stays the operator's")
	assert.DirExists(t, dir)

	// The operator is held to the same: end-only never reaches a temporary
	// agent, whose session and workdir stay intact.
	plane.killed = nil
	_, err = ops.Kill(ctx, access.Operator, "tmp-a", true)
	require.ErrorIs(t, err, temp.ErrBadRequest)
	assert.Empty(t, plane.killed)
	assert.DirExists(t, dir)
	_, ok := ops.reg.TempOf("tmp-a")
	assert.True(t, ok)
}
