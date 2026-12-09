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
	// No one asked for this harvest: pao takes it on the operator's behalf. The
	// agent's tags went with the process that spawned it, so the harvest is
	// the operator's alone to read.
	manifest, err := m.Harvests.Harvest(ctx, name, "", nil, dir, access.Operator)
	if err != nil {
		return harvest.Manifest{}, false, fmt.Errorf("harvest the workdir %s left by a restart (it is kept): %w", dir, err)
	}
	if !manifest.Complete {
		return manifest, false, fmt.Errorf("%w: the workdir %s left by a restart was harvested only in part, as harvest %s, so it is kept; move it away to spawn the name again", workdir.ErrExists, dir, manifest.ID)
	}
	if err := m.Workdirs.Remove(name); err != nil {
		return manifest, false, fmt.Errorf("harvested as %s, but the workdir %s could not be removed: %w", manifest.ID, dir, err)
	}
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
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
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
			// left as ADR-0051 point 2 leaves it, while its session runs
		case err != nil:
			slog.Warn("a temporary agent's workdir left by a restart was kept", "agent", e.Name(), "error", err)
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
