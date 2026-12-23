package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	backends "github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mesh/directory"
	"github.com/yaad-index/personal-agent-orchestrator/internal/recipe"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

// locators maps a transcript format to where its backend writes the
// transcripts of sessions started in a directory: each backend adapter's own
// (ADR-0011, ADR-0077).
var locators = backends.Table().TranscriptDirs()

// locate is the recipe.Locator for this node.
func locate(format, wd string) (string, bool) {
	f, ok := locators[format]
	if !ok {
		return "", false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	return f(home, wd), true
}

// checkProfile refuses a profile this node has no reader for.
func checkProfile(p core.Profile) error {
	if _, ok := readers[p.Transcript.Format]; !ok {
		return fmt.Errorf("unknown transcript format %q", p.Transcript.Format)
	}
	return nil
}

// tempProfileCheck is how a temporary agent's profile is checked at spawn. It
// comes from a recipe, which may name an account this node does not have or
// ask its backend for what it cannot do; it is refused then as a profile file
// is refused at load.
func tempProfileCheck(live orchestrator) func(core.Profile) error {
	return func(p core.Profile) error {
		o := live()
		if err := checkProfile(p); err != nil {
			return err
		}
		if err := config.CheckBackend(p, o); err != nil {
			return err
		}
		if err := o.CheckSkillsDelivered(p); err != nil {
			return err
		}
		if _, err := o.MemoryFolder(p.Tags); err != nil {
			return err
		}
		return o.CheckAccount(p.Account)
	}
}

// loadRecipes loads the node's recipes, holding each to its backend with the
// node's default tools applied. A recipe that asks its backend for what it
// cannot do is left out of the set as a file that does not parse is, and
// recorded as its failure, so it is shown and nothing spawns from it until it
// is fixed, while every other recipe stays usable.
func loadRecipes(o config.Orchestrator) (*recipe.Set, error) {
	set, err := recipe.LoadDir(o.RecipesDir)
	if err != nil {
		return nil, err
	}
	set.Drop(func(p core.Profile) error {
		if err := config.CheckBackend(p, o); err != nil {
			return err
		}
		if err := o.CheckSkillsDelivered(p); err != nil {
			return err
		}
		// a recipe's own tags give one memory folder at most (ADR-0116
		// point 4)
		if _, err := o.MemoryFolder(p.Tags); err != nil {
			return err
		}
		// a recipe's agents have no user of their own: the node's source
		return o.CheckSkillNames(p, "")
	})
	return set, nil
}

// CheckRecipes checks the node's recipes as config check does: every file
// loads, and each account a recipe names is one the node has. It returns a
// note for each recipe that names no account: an agent may still be spawned
// from it by hand, but no task's one-off starts from it, since an account
// that cannot be read never has budget headroom.
func CheckRecipes(o config.Orchestrator) ([]string, error) {
	set, err := loadRecipes(o)
	if err != nil {
		return nil, err
	}
	if err := set.Err(); err != nil {
		return nil, err
	}
	var notes []string
	for _, n := range set.Names() {
		r, _ := set.Get(n)
		if note := config.ToolsNote(fmt.Sprintf("recipe %q (%s)", n, set.Path(n)), r.Profile, o); note != "" {
			notes = append(notes, note)
		}
		account := r.AccountName()
		if account == "" {
			notes = append(notes, fmt.Sprintf("recipe %q (%s) names no account: no task's one-off will start from it", n, set.Path(n)))
			continue
		}
		if err := o.CheckAccount(account); err != nil {
			return nil, fmt.Errorf("%s: %w", set.Path(n), err)
		}
	}
	return notes, nil
}

// tempAPI is the operator's view of the Manager and the harvest store, in the
// shape the local channel serves. The channel's bearer token identifies the
// operator, so every call is made as the operator.
type tempAPI struct {
	auth  access.Authorizer
	reg   *registry.Registry
	mgr   *temp.Manager
	store *harvest.Store
	// cmds sends the commands to other nodes; nil when this node is not in a mesh.
	cmds *meshCommands
	// dir is the master's directory of the mesh's agents; nil outside a mesh.
	dir *directory.Directory
}

// translated carries a domain error under the status-bearing sentinel the
// channel maps to a code, keeping the domain error's own words.
type translated struct {
	kind error
	err  error
}

func (t translated) Error() string        { return t.err.Error() }
func (t translated) Is(target error) bool { return target == t.kind }
func (t translated) Unwrap() error        { return t.err }

func translate(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, temp.ErrNotFound), errors.Is(err, temp.ErrNoRecipe), errors.Is(err, harvest.ErrNotFound):
		return translated{local.ErrNotFound, err}
	case errors.Is(err, temp.ErrBadRequest), errors.Is(err, workdir.ErrBadSource), errors.Is(err, harvest.ErrBadPath), errors.Is(err, harvest.ErrBadLabel):
		return translated{local.ErrBadRequest, err}
	case errors.Is(err, registry.ErrDuplicate), errors.Is(err, workdir.ErrExists), errors.Is(err, temp.ErrSessionLives), errors.Is(err, harvest.ErrExists):
		return translated{local.ErrConflict, err}
	case errors.Is(err, temp.ErrDenied):
		return translated{local.ErrForbidden, err}
	case errors.Is(err, errViewer), errors.Is(err, errTemporaryAgent):
		return translated{local.ErrConflict, err}
	case errors.Is(err, harvest.ErrTooBig):
		return translated{local.ErrTooBig, err}
	case errors.Is(err, errTooManyWatches):
		return translated{local.ErrBusy, err}
	}
	if _, notReady := control.AsReadinessError(err); notReady {
		return translated{local.ErrNotReady, err}
	}
	return err
}

func (a tempAPI) Spawn(ctx context.Context, sr local.SpawnRequestJSON) (string, error) {
	recipe, name, channel, node, tags := sr.Recipe, sr.Name, sr.Channel, sr.Node, sr.Tags
	if node != "" {
		if a.cmds == nil {
			return "", translated{local.ErrBadRequest, errors.New("this node is not in a mesh, so it has no other node to start an agent on")}
		}
		switch {
		case a.cmds.node.Knows(node):
			if len(tags) > 0 || sr.User != "" || sr.TakeOver || sr.Seed != "" || sr.Mode != "" || sr.Checkout != "" {
				// Grants, tags, channel defaults, harvests and a mode are this
				// node's own (single machine): another node would not carry
				// them, so they are refused, not dropped. An agent spawned
				// there is output only.
				return "", translated{local.ErrBadRequest, errors.New("extra tags, a user, take over, a seed, a mode and a checkout are not carried to another node; spawn without them, or on this node")}
			}
			return a.cmds.Spawn(ctx, node, recipe, name, channel)
		case node != a.cmds.self:
			return "", translated{local.ErrBadRequest, fmt.Errorf("no node %q in the mesh", node)}
		}
	}
	p, err := a.mgr.Spawn(ctx, temp.SpawnRequest{Recipe: recipe, Name: name, Channel: channel, Tags: tags, User: sr.User, TakeOver: sr.TakeOver, Seed: sr.Seed, Mode: core.Mode(sr.Mode), Checkout: sr.Checkout, Requester: access.Operator})
	return p.Name, translate(err)
}

func (a tempAPI) Kill(ctx context.Context, name string, noCollect bool) (local.KillJSON, error) {
	if a.dir != nil {
		// A name this node holds is its own; one held elsewhere is killed there.
		if !a.holds(name) {
			if e, ok := a.dir.Lookup(name); ok {
				return a.cmds.Kill(ctx, e, noCollect)
			}
		}
	}
	res, err := a.mgr.Kill(ctx, temp.KillRequest{Name: name, Requester: access.Operator, NoCollect: noCollect})
	if err != nil {
		return local.KillJSON{}, translate(err)
	}
	return local.KillJSON{Harvest: res.Harvest, WorkdirKept: res.WorkdirKept, NotCollected: res.NotCollected}, nil
}

// Collect harvests a stopped agent the operator launched on this node,
// leaving it as it is (ADR-0121 point 3). An agent of another node is
// collected on that node.
func (a tempAPI) Collect(ctx context.Context, name string) (harvest.Manifest, error) {
	m, err := a.mgr.Collect(ctx, name, access.Operator)
	if err != nil {
		return harvest.Manifest{}, translate(err)
	}
	return m, nil
}

func (a tempAPI) holds(name string) bool {
	for _, s := range a.mgr.List() {
		if s.Name == name {
			return true
		}
	}
	return false
}

func (a tempAPI) Left(ctx context.Context) ([]local.LeftJSON, error) {
	left, err := a.mgr.Left(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]local.LeftJSON, 0, len(left))
	for _, l := range left {
		out = append(out, local.LeftJSON{Name: l.Name, Running: l.Running})
	}
	return out, nil
}

func (a tempAPI) Agents() []local.AgentJSON {
	var out []local.AgentJSON
	for _, s := range a.mgr.List() {
		p, _, _ := a.reg.Lookup(s.Name)
		if !access.Allowed(a.auth, access.Operator, access.List, access.AgentResource(s.Name, p.Tags)) {
			continue
		}
		out = append(out, local.AgentJSON{
			Name: s.Name, Recipe: s.Recipe, Channel: s.Channel, State: s.State.String(),
			Flag: string(s.Flag), Created: s.Created, LastActivity: s.LastActivity, Stale: a.reg.Stale(s.Name),
		})
	}
	if a.dir != nil {
		for _, e := range a.dir.All() {
			if !e.Agent.GetTemporary() || !access.Allowed(a.auth, access.Operator, access.List, access.AgentResource(e.Agent.GetName(), e.Agent.GetTags())) {
				continue
			}
			out = append(out, local.AgentJSON{
				Name: e.Agent.GetName(), Recipe: e.Agent.GetRecipe(), Channel: e.Agent.GetChannel(),
				State: strings.ToLower(strings.TrimPrefix(e.Agent.GetState().String(), "AGENT_STATE_")), Flag: e.Agent.GetFlag(), Node: e.Node,
			})
		}
	}
	return out
}

// remote says whether a harvest id names one on another node.
func (a tempAPI) remote(id string) (node, rest string, ok bool) {
	if a.cmds == nil {
		return "", id, false
	}
	node, rest = a.cmds.split(id)
	return node, rest, node != ""
}

func (a tempAPI) Harvests(ctx context.Context, node string) ([]harvest.Manifest, error) {
	if node != "" {
		switch {
		case a.cmds == nil:
			return nil, translated{local.ErrBadRequest, errors.New("this node is not in a mesh, so it has no other node to list the harvests of")}
		case a.cmds.node.Knows(node):
			return a.cmds.Harvests(ctx, node)
		case node != a.cmds.self:
			return nil, translated{local.ErrBadRequest, fmt.Errorf("no node %q in the mesh", node)}
		}
	}
	ms, err := a.store.List(access.Operator)
	return ms, translate(err)
}

func (a tempAPI) Lineage(_ context.Context, recipe string) ([]harvest.Manifest, error) {
	ms, err := a.store.Lineage(access.Operator, recipe)
	return ms, translate(err)
}

func (a tempAPI) Harvest(ctx context.Context, id string) (harvest.Manifest, error) {
	if node, rest, ok := a.remote(id); ok {
		return a.cmds.Harvest(ctx, node, rest)
	}
	m, err := a.store.Get(access.Operator, id)
	return m, translate(err)
}

func (a tempAPI) HarvestFile(ctx context.Context, id, path string) ([]byte, error) {
	if node, rest, ok := a.remote(id); ok {
		return a.cmds.HarvestFile(ctx, node, rest, path)
	}
	b, err := a.store.Read(access.Operator, id, path)
	return b, translate(err)
}

func (a tempAPI) DeleteHarvest(ctx context.Context, id string) error {
	if node, rest, ok := a.remote(id); ok {
		return a.cmds.DeleteHarvest(ctx, node, rest)
	}
	return translate(a.store.Delete(access.Operator, id))
}

// errRemoteHarvest is a change to a harvest held on another node: a harvest
// is changed only on its own node.
var errRemoteHarvest = errors.New("a harvest on another node is changed on that node")

func (a tempAPI) AddHarvestFile(_ context.Context, id, path string, r io.Reader) (harvest.Manifest, error) {
	if _, _, ok := a.remote(id); ok {
		return harvest.Manifest{}, translated{local.ErrBadRequest, errRemoteHarvest}
	}
	m, err := a.store.AddFile(access.Operator, id, path, r)
	return m, translate(err)
}

func (a tempAPI) DeleteHarvestFile(_ context.Context, id, path string) (harvest.Manifest, error) {
	if _, _, ok := a.remote(id); ok {
		return harvest.Manifest{}, translated{local.ErrBadRequest, errRemoteHarvest}
	}
	m, err := a.store.DeleteFile(access.Operator, id, path)
	return m, translate(err)
}

func (a tempAPI) LabelHarvest(_ context.Context, id, label string) (harvest.Manifest, error) {
	if _, _, ok := a.remote(id); ok {
		return harvest.Manifest{}, translated{local.ErrBadRequest, errRemoteHarvest}
	}
	m, err := a.store.SetLabel(access.Operator, id, label)
	return m, translate(err)
}

// launchedBy reports whether s launched the temporary agent of that name, which
// it reaches while the agent is registered (ADR-0078).
func launchedBy(reg *registry.Registry) func(s access.Subject, agent string) bool {
	return func(s access.Subject, agent string) bool {
		v, ok := reg.TempOf(agent)
		return ok && v.Info.Launcher != "" && v.Info.Launcher == s.String()
	}
}

// isPerson reports, read afresh, whether name is one of the node's human
// subjects: one an agent may belong to (ADR-0078).
func isPerson(ids subjectLister) func(name string) bool {
	return func(name string) bool {
		subs, err := ids.Subjects()
		if err != nil {
			slog.Warn("could not list the subjects to tell whom a spawned agent belongs to", "error", err)
			return false
		}
		for _, s := range subs {
			if s.Name == name {
				return true
			}
		}
		return false
	}
}
