package temp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

// ErrSessionLives refuses to reclaim the workdir of an agent whose
// session still runs: its process works in that directory.
var ErrSessionLives = errors.New("a session of that name from before pao's restart still runs")

// reclaim harvests and removes the workdir an agent left behind when a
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

// orphaned reports whether name is an agent's workdir a restart left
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
	// with the profile and tags the agent's record keeps (ADR-0093). An agent
	// with no record left its tags with the process that spawned it, so its
	// harvest is the operator's alone to read.
	rec, _ := m.Book.get(name)
	manifest, err := m.Harvests.Harvest(ctx, name, rec.Info.Profile, harvest.Origin{Seed: rec.Info.Seed, Fresh: rec.Info.Fresh, Checkout: rec.Info.Checkout}, rec.Profile.Tags, dir, access.Operator)
	if err != nil {
		m.recordKept(name, ReasonIncomplete)
		return harvest.Manifest{}, false, fmt.Errorf("harvest the workdir %s (it is kept): %w", dir, err)
	}
	// Its session is gone and its workdir harvested: its temp folder, never
	// harvested, is not kept with the workdir (#1153).
	m.removeTemp(name)
	if !manifest.Complete {
		m.recordKept(name, ReasonIncomplete)
		return manifest, false, fmt.Errorf("%w: the workdir %s was harvested only in part, as harvest %s, so it is kept; move it away to spawn the name again", workdir.ErrExists, dir, manifest.ID)
	}
	if err := m.Workdirs.Remove(name); err != nil {
		m.recordKept(name, ReasonRemovalFailed)
		return manifest, false, fmt.Errorf("harvested as %s, but the workdir %s could not be removed: %w", manifest.ID, dir, err)
	}
	m.recordKept(name, "")
	m.forget(name)
	slog.Info("an agent's workdir was harvested and removed", "agent", name, "harvest", manifest.ID)
	return manifest, true, nil
}

// killOrphan is the operator's kill of an agent a restart left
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
	// A session found at start that pao could not take back is its to end,
	// workdir or not (ADR-0051 point 2).
	left := live && m.isUnadopted(name)
	if !orphan && !left {
		return KillResult{}, ErrNotFound
	}
	if live {
		if err := m.Plane.Kill(ctx, core.Profile{Name: name}); err != nil {
			return KillResult{}, fmt.Errorf("stop %q: %w", name, err)
		}
		m.adopted(name)
	}
	if !orphan {
		m.removeTemp(name)
		// Nothing of pao's own to collect: the session worked in no workdir
		// pao made.
		return KillResult{NotCollected: true}, nil
	}
	if noCollect {
		res := KillResult{NotCollected: true}
		m.removeTemp(name)
		if err := m.Workdirs.Remove(name); err != nil {
			slog.Warn("the workdir of an ended agent could not be removed", "agent", name, "error", err)
			res.WorkdirKept = true
		} else {
			m.forget(name)
		}
		m.recordKept(name, res.KeptReason())
		return res, nil
	}
	manifest, done, err := m.reclaimHarvest(ctx, name)
	if err != nil && manifest.ID == "" {
		return KillResult{}, err
	}
	return KillResult{Harvest: manifest, WorkdirKept: !done}, nil
}

// Leave records the sessions found running at start that pao could not take
// back, each with the reason it was not (ReasonNoRecord, ReasonNotVerified).
// Each is listed by Left, to be ended or ended and collected,
// so none stays running with nothing to manage it.
func (m *Manager) Leave(left map[string]string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.unadopted == nil {
		m.unadopted = map[string]string{}
	}
	for n, reason := range left {
		m.unadopted[n] = reason
	}
}

func (m *Manager) isUnadopted(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.unadopted[name]
	return ok
}

func (m *Manager) leftReason(name string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unadopted[name]
}

// adopted forgets a left session once it has been ended.
func (m *Manager) adopted(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.unadopted, name)
}

// ReclaimOrphans reclaims, at start, every agent's workdir that no
// agent of the node holds and no session runs in (ADR-0084). It walks the
// workdirs themselves, so none is missed for want of a record. What cannot be
// reclaimed is logged and left; it is tried again when its name is spawned.
func (m *Manager) ReclaimOrphans(ctx context.Context) {
	entries, err := os.ReadDir(m.Workdirs.Root)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("could not list the agents' workdirs", "error", err)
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
			slog.Warn("an agent's workdir was kept", "agent", e.Name(), "error", err)
		}
	}
	m.sweepTemps(ctx)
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

// Restore takes back the agent recorded under name, whose session
// outlived the last run of pao (ADR-0093): it is registered as it was, with
// its profile, tags, user, launcher and the channel it answers on, in the
// Stopped state, for the caller to follow and mark running. ok is false for a name with no record.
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
		return core.Profile{}, false, errors.New("profile cleanup pending")
	}
	if err := m.restoreProfile(&rec); err != nil {
		return core.Profile{}, false, err
	}
	if err := m.Registry.AddTemp(rec.Profile, rec.Info); err != nil {
		return core.Profile{}, false, fmt.Errorf("take back agent %q: %w", name, err)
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
		err := m.restoreProfile(&rec)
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

// Rebind binds the output of every agent taken back to the channel
// it was launched onto. Keep a one-off on local output if its channel is
// no longer available to it. Saved live streams are restored afterwards.
func (m *Manager) Rebind() {
	for _, v := range m.Registry.Temps() {
		channel := v.Info.Channel
		if v.Info.OneOff && channel != "local" && m.CheckOutput != nil {
			if err := m.CheckOutput(v.Profile.User, channel); err != nil {
				slog.Warn("task output returned to local", "agent", v.Profile.Name, "error", err)
				channel = "local"
			}
		}
		if err := m.Channels.Bind(v.Profile.Name, channel); err != nil {
			slog.Warn("an agent taken back could not be bound to its channel", "agent", v.Profile.Name, "channel", channel, "error", err)
		}
	}
}

// Keep the marker beside the workdir, outside the agent's files and harvest.
func (m *Manager) keptPath(name string) string {
	return filepath.Join(m.Workdirs.Root, ".kept-"+name)
}

// Reasons for a kept workdir in the operator listing.
const (
	ReasonIncomplete    = "kept-harvest-incomplete"
	ReasonRemovalFailed = "kept-removal-failed"
)

// KeptReason reports why the agent's workdir remains, if it does.
func (r KillResult) KeptReason() string {
	if !r.WorkdirKept {
		return ""
	}
	if !r.NotCollected && !r.Harvest.Complete {
		return ReasonIncomplete
	}
	return ReasonRemovalFailed
}

func (m *Manager) recordKept(name, reason string) {
	if !namePattern.MatchString(name) {
		return
	}
	path := m.keptPath(name)
	var err error
	if reason == "" {
		err = os.Remove(path)
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	} else {
		err = statefile.Write(path, reason)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err == nil {
		delete(m.unsavedKept, name)
	} else {
		if m.unsavedKept == nil {
			m.unsavedKept = make(map[string]string)
		}
		m.unsavedKept[name] = reason
		slog.Warn("could not update workdir status", "agent", name, "error", err)
	}
}

func (m *Manager) keptReason(name string) string {
	m.mu.Lock()
	reason, ok := m.unsavedKept[name]
	m.mu.Unlock()
	if ok {
		return reason
	}
	data, err := os.ReadFile(m.keptPath(name))
	if err == nil && json.Unmarshal(data, &reason) == nil && (reason == ReasonIncomplete || reason == ReasonRemovalFailed) {
		return reason
	}
	return ""
}

// Left describes a kept workdir or an agent left by a restart.
type Left struct {
	Name    string
	Running bool
	// Reason is ReasonNoRecord, ReasonNotVerified, ReasonIncomplete or
	// ReasonRemovalFailed, or empty for an unmarked directory.
	Reason string
}

// Why a session was left, as the operator reads it.
const (
	// ReasonNoRecord is a session of an agent pao has no record of.
	ReasonNoRecord = "no-record"
	// ReasonNotVerified is a session of a recorded agent that could not be
	// confirmed as the agent's own (its transcript or readiness could not be
	// checked), so it was not taken back.
	ReasonNotVerified = "not-verified"
)

// Left lists kept workdirs and agents a restart left behind, by name, for the
// operator to end (ADR-0084).
func (m *Manager) Left(ctx context.Context) ([]Left, error) {
	entries, err := os.ReadDir(m.Workdirs.Root)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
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
		running := slices.Contains(live, e.Name())
		l := Left{Name: e.Name(), Running: running}
		if running {
			l.Reason = ReasonNoRecord
		} else {
			l.Reason = m.keptReason(e.Name())
		}
		out = append(out, l)
	}
	// Sessions found at start that were not taken back, with no workdir of
	// pao's to list them by.
	m.mu.Lock()
	var left []string
	for n := range m.unadopted {
		left = append(left, n)
	}
	m.mu.Unlock()
	slices.Sort(left)
	for _, n := range left {
		if !slices.Contains(live, n) {
			m.adopted(n)
			continue
		}
		reason := m.leftReason(n)
		if _, state, known := m.Registry.Lookup(n); known && state == core.Running {
			// started again since: it is taken, not left
			m.adopted(n)
			continue
		}
		if reason == "" {
			reason = ReasonNoRecord
		}
		if i := slices.IndexFunc(out, func(l Left) bool { return l.Name == n }); i >= 0 {
			out[i].Reason = reason
			continue
		}
		out = append(out, Left{Name: n, Running: true, Reason: reason})
	}
	return out, nil
}

func (m *Manager) restoreProfile(rec *Record) error {
	p := &rec.Profile
	// Resolve a missing owner once so later node owner changes cannot
	// transfer an existing agent.
	if p.User == "" && m.NodeOwner != nil {
		if owner := m.NodeOwner(); owner != "" {
			p.User = owner
			if err := m.Book.put(*rec); err != nil {
				slog.Warn("could not save restored agent owner", "agent", p.Name, "error", err)
			}
		}
	}
	if !p.ProvisionedLogin {
		return nil
	}
	if m.ResolveLogin == nil || m.ReleaseLogin == nil || p.Workdir != m.Workdirs.Dir(p.Name) {
		return errors.New("shared profile login unavailable")
	}
	if err := m.ResolveLogin(p); err != nil {
		return err
	}
	if p.LoginOwner != rec.LoginOwner || p.WorkspaceID != rec.WorkspaceID {
		return errors.New("profile login changed since launch")
	}
	if m.Check != nil {
		return m.Check(*p)
	}
	return nil
}

// removeTemp removes name's temp folder, logging a removal that fails: the
// restart pass tries it again (#1153).
func (m *Manager) removeTemp(name string) {
	if err := m.Workdirs.RemoveTemp(name); err != nil {
		slog.Warn("the temp folder of an ended agent could not be removed", "agent", name, "error", err)
	}
}

// sweepTemps removes, at start, every agent's temp folder whose agent the
// node no longer holds and whose session no longer runs (#1153): nothing in a
// temp folder is harvested, so nothing is lost. A folder a session from
// before the restart still uses is left, as its workdir is (ADR-0084).
func (m *Manager) sweepTemps(ctx context.Context) {
	names, err := m.Workdirs.Temps()
	if err != nil {
		slog.Warn("could not list the agents' temp folders", "error", err)
		return
	}
	for _, name := range names {
		lock := m.lockFor(name)
		lock.Lock()
		if _, _, known := m.Registry.Lookup(name); !known {
			if live, err := m.sessionLives(ctx, name); err == nil && !live {
				if err := m.Workdirs.RemoveTemp(name); err != nil {
					slog.Warn("an agent's temp folder left by a restart could not be removed", "agent", name, "error", err)
				} else {
					slog.Info("an agent's temp folder left by a restart was removed", "agent", name)
				}
			}
		}
		lock.Unlock()
	}
}
