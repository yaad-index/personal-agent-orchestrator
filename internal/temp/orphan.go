package temp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"slices"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

// ErrSessionLives refuses to reclaim the workdir of a temporary agent whose
// session still runs: its process works in that directory.
var ErrSessionLives = errors.New("a session of that name from before pao's restart still runs")

// reclaim harvests and removes the workdir a temporary agent left behind when a
// restart ended pao's record of it (ADR-0084), so the name can be spawned
// again. It reports whether there was one to reclaim.
//
// It touches nothing that is in use: a directory of an agent the node knows is
// left alone, and one whose session still runs is refused. The harvest is the
// one a kill takes, and the directory is removed only when it is complete, so
// nothing the agent wrote is lost. The caller holds the name's lock.
func (m *Manager) reclaim(ctx context.Context, name string) (bool, error) {
	_, ok, err := m.reclaimHarvest(ctx, name)
	return ok, err
}

// orphaned reports whether name is a temporary agent's workdir a restart left
// behind: it exists, and no agent the node knows has that name.
func (m *Manager) orphaned(name string) (bool, error) {
	if _, err := os.Stat(m.Workdirs.Dir(name)); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	_, _, known := m.Registry.Lookup(name)
	return !known, nil
}

// sessionLives reports whether name has a session on the node's multiplexer.
func (m *Manager) sessionLives(ctx context.Context, name string) (bool, error) {
	if m.Sessions == nil {
		return false, nil
	}
	live, err := m.Sessions(ctx)
	if err != nil {
		return false, fmt.Errorf("list sessions: %w", err)
	}
	return slices.Contains(live, name), nil
}

// reclaimHarvest is reclaim, also returning the harvest it took.
func (m *Manager) reclaimHarvest(ctx context.Context, name string) (harvest.Manifest, bool, error) {
	dir := m.Workdirs.Dir(name)
	if orphan, err := m.orphaned(name); err != nil || !orphan {
		return harvest.Manifest{}, false, err
	}
	if live, err := m.sessionLives(ctx, name); err != nil {
		return harvest.Manifest{}, false, err
	} else if live {
		return harvest.Manifest{}, false, fmt.Errorf("%w in its workdir %s; end it with pao kill %s, which harvests it, then spawn the name again", ErrSessionLives, dir, name)
	}
	// No one asked for this harvest: pao takes it on the operator's behalf,
	// with the recipe and tags the agent's record keeps (ADR-0093). An agent
	// with no record left its tags with the process that spawned it, so its
	// harvest is the operator's alone to read.
	rec, _ := m.Book.get(name)
	manifest, err := m.Harvests.Harvest(ctx, name, rec.Info.Recipe, harvest.Origin{Seed: rec.Info.Seed, Fresh: rec.Info.Fresh}, rec.Profile.Tags, dir, access.Operator)
	if err != nil {
		return harvest.Manifest{}, false, fmt.Errorf("harvest the workdir %s left by a restart (it is kept): %w", dir, err)
	}
	if !manifest.Complete {
		return manifest, false, fmt.Errorf("%w: the workdir %s left by a restart was harvested only in part, as harvest %s, so it is kept; move it away to spawn the name again", workdir.ErrExists, dir, manifest.ID)
	}
	if err := m.Workdirs.Remove(name); err != nil {
		return manifest, false, fmt.Errorf("harvested as %s, but the workdir %s could not be removed: %w", manifest.ID, dir, err)
	}
	m.forget(name)
	slog.Info("a temporary agent's workdir left by a restart was harvested and removed", "agent", name, "harvest", manifest.ID)
	return manifest, true, nil
}

// killOrphan is the operator's kill of a temporary agent a restart left
// behind: pao has no record of it, but its workdir is there, and its session
// may still run. The session, if any, is ended, then the workdir is harvested
// and removed as a kill does (ADR-0084), or, with noCollect, removed with
// nothing kept (ADR-0092). The caller holds the name's lock.
func (m *Manager) killOrphan(ctx context.Context, name string, noCollect bool) (KillResult, error) {
	orphan, err := m.orphaned(name)
	if err != nil {
		return KillResult{}, err
	}
	live, err := m.sessionLives(ctx, name)
	if err != nil {
		return KillResult{}, err
	}
	if !orphan {
		return KillResult{}, ErrNotFound
	}
	if live {
		if err := m.Plane.Kill(ctx, core.Profile{Name: name}); err != nil {
			return KillResult{}, fmt.Errorf("stop %q: %w", name, err)
		}
	}
	if noCollect {
		res := KillResult{NotCollected: true}
		if err := m.Workdirs.Remove(name); err != nil {
			slog.Warn("the workdir of an ended agent could not be removed", "agent", name, "error", err)
			res.WorkdirKept = true
		} else {
			m.forget(name)
		}
		return res, nil
	}
	manifest, done, err := m.reclaimHarvest(ctx, name)
	if err != nil && manifest.ID == "" {
		return KillResult{}, err
	}
	return KillResult{Harvest: manifest, WorkdirKept: !done}, nil
}

// ReclaimOrphans reclaims, at start, every temporary agent's workdir that no
// agent of the node holds and no session runs in (ADR-0084). It walks the
// workdirs themselves, so none is missed for want of a record. What cannot be
// reclaimed is logged and left; it is tried again when its name is spawned.
func (m *Manager) ReclaimOrphans(ctx context.Context) {
	entries, err := os.ReadDir(m.Workdirs.Root)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("could not list the temporary agents' workdirs", "error", err)
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !namePattern.MatchString(e.Name()) {
			continue
		}
		lock := m.lockFor(e.Name())
		lock.Lock()
		_, err := m.reclaim(ctx, e.Name())
		lock.Unlock()
		switch {
		case errors.Is(err, ErrSessionLives):
			// left as ADR-0084 point 1 leaves it, while its session runs
		case err != nil:
			slog.Warn("a temporary agent's workdir left by a restart was kept", "agent", e.Name(), "error", err)
		}
	}
	// A record whose agent has nothing left, no workdir and no session, is
	// dropped: there is nothing to take back or harvest.
	for _, name := range m.Book.names() {
		lock := m.lockFor(name)
		lock.Lock()
		if m.spent(ctx, name) {
			m.forget(name)
		}
		lock.Unlock()
	}
}

// spent reports whether name's record names nothing left: no agent of the
// node, no workdir and no session.
func (m *Manager) spent(ctx context.Context, name string) bool {
	if _, _, known := m.Registry.Lookup(name); known {
		return false
	}
	if _, err := os.Stat(m.Workdirs.Dir(name)); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	live, err := m.sessionLives(ctx, name)
	return err == nil && !live
}

// Restore takes back the temporary agent recorded under name, whose session
// outlived the last run of pao (ADR-0093): it is registered as it was, with
// its profile, tags, user, launcher and the channel it answers on, in the
// Stopped state, for the caller to follow and mark running as it does a
// configured agent it takes back. ok is false for a name with no record.
//
// Its channel is bound by Rebind, once the node's channels are wired.
func (m *Manager) Restore(name string) (p core.Profile, ok bool, err error) {
	rec, ok := m.Book.get(name)
	if !ok {
		return core.Profile{}, false, nil
	}
	lock := m.lockFor(name)
	lock.Lock()
	defer lock.Unlock()
	if rec.Cleanup {
		return core.Profile{}, false, errors.New("recipe cleanup pending")
	}
	if err := m.restoreLogin(&rec); err != nil {
		return core.Profile{}, false, err
	}
	if err := m.Registry.AddTemp(rec.Profile, rec.Info); err != nil {
		return core.Profile{}, false, fmt.Errorf("take back temporary agent %q: %w", name, err)
	}
	return rec.Profile, true, nil
}

// RestoreStopped takes back, as stopped, each agent the operator launched
// whose record pao keeps but whose session did not outlive the last run of
// pao (ADR-0121 point 7): it is registered as it was, in the Stopped state,
// with its workdir kept, so it starts again with a message or a start, and a
// restart never collects or removes it. A task's one-off is left to
// ReclaimOrphans, as ADR-0084 has it. It runs after the live sessions are
// taken back and before ReclaimOrphans, and returns the names it took back.
func (m *Manager) RestoreStopped(ctx context.Context) []string {
	var out []string
	for _, name := range m.Book.names() {
		rec, ok := m.Book.get(name)
		if !ok || rec.Cleanup || rec.Info.OneOff {
			continue
		}
		if _, _, known := m.Registry.Lookup(name); known {
			continue
		}
		if _, err := os.Stat(m.Workdirs.Dir(name)); err != nil {
			continue
		}
		if live, err := m.sessionLives(ctx, name); err != nil || live {
			continue
		}
		lock := m.lockFor(name)
		lock.Lock()
		err := m.restoreLogin(&rec)
		if err == nil {
			err = m.Registry.AddTemp(rec.Profile, rec.Info)
		}
		lock.Unlock()
		if err != nil {
			slog.Warn("a stopped agent the operator launched could not be taken back, so its workdir is reclaimed", "agent", name, "error", err)
			continue
		}
		out = append(out, name)
	}
	return out
}

// Rebind binds the output of every temporary agent taken back to the channel
// it was launched onto, as its spawn did. One whose channel the node no longer
// has is left unbound, and said so in the log.
func (m *Manager) Rebind() {
	for _, v := range m.Registry.Temps() {
		if err := m.Channels.Bind(v.Profile.Name, v.Info.Channel); err != nil {
			slog.Warn("a temporary agent taken back could not be bound to its channel", "agent", v.Profile.Name, "channel", v.Info.Channel, "error", err)
		}
	}
}

// Left is a temporary agent a restart left behind: its workdir, and whether its
// session still runs.
type Left struct {
	Name    string
	Running bool
}

// Left lists the temporary agents a restart left behind, by name, for the
// operator to end (ADR-0084).
func (m *Manager) Left(ctx context.Context) ([]Left, error) {
	entries, err := os.ReadDir(m.Workdirs.Root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var live []string
	if m.Sessions != nil {
		if live, err = m.Sessions(ctx); err != nil {
			return nil, fmt.Errorf("list sessions: %w", err)
		}
	}
	var out []Left
	for _, e := range entries {
		if !e.IsDir() || !namePattern.MatchString(e.Name()) {
			continue
		}
		if _, _, known := m.Registry.Lookup(e.Name()); known {
			continue
		}
		out = append(out, Left{Name: e.Name(), Running: slices.Contains(live, e.Name())})
	}
	return out, nil
}

func (m *Manager) restoreLogin(rec *Record) error {
	p := &rec.Profile
	if !p.RecipeLogin {
		return nil
	}
	if !p.Provisioned || m.ResolveLogin == nil || m.ReleaseLogin == nil || p.Workdir != m.Workdirs.Dir(p.Name) {
		return errors.New("shared recipe login unavailable")
	}
	if err := m.ResolveLogin(p); err != nil {
		return err
	}
	if p.LoginOwner != rec.LoginOwner || p.WorkspaceID != rec.WorkspaceID {
		return errors.New("recipe login changed since launch")
	}
	if m.Check != nil {
		return m.Check(*p)
	}
	return nil
}
