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
	// with the profile and tags the agent's record keeps (ADR-0093). An agent
	// with no record left its tags with the process that spawned it, so its
	// harvest is the operator's alone to read.
	rec, _ := m.Book.get(name)
	manifest, err := m.Harvests.Harvest(ctx, name, rec.Info.Profile, harvest.Origin{Seed: rec.Info.Seed, Fresh: rec.Info.Fresh, Checkout: rec.Info.Checkout}, rec.Profile.Tags, dir, access.Operator)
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
		// Nothing of pao's own to collect: the session worked in no workdir
		// pao made.
		return KillResult{NotCollected: true}, nil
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

// leftSession reports whether name is a configured agent whose old session is
// still left by a restart, checked when it is acted on. A leftover is dropped
// once the agent runs again, as the session then is a new one, not the one left.
func (m *Manager) leftSession(name string) (core.Profile, bool) {
	if !m.isUnadopted(name) {
		return core.Profile{}, false
	}
	p, state, known := m.Registry.Lookup(name)
	if !known {
		return core.Profile{}, false
	}
	if state == core.Running {
		m.adopted(name)
		return core.Profile{}, false
	}
	return p, true
}

// adopted forgets a left session once it has been ended.
func (m *Manager) adopted(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.unadopted, name)
}

// killLeftSession ends the session of a configured agent a restart could not
// take back, as its profile changed since it began. The agent stays registered
// and stopped, so the current profile starts afresh, and its workdir, the
// agent's own, is always kept. The directory the old session worked in cannot
// be established (the current profile may name another), so it is not
// collected: asking for a harvest is refused before the session is touched.
// Whoever may kill the agent may end it.
func (m *Manager) killLeftSession(ctx context.Context, req KillRequest, p core.Profile) (KillResult, error) {
	if err := m.authorize(ctx, req.Requester, access.Kill, access.AgentResource(p.Name, p.Tags),
		map[string]string{"agent": p.Name}); err != nil {
		return KillResult{}, err
	}
	if !req.NoCollect && !req.EndOnly {
		return KillResult{}, ErrCollectUnavailable
	}
	live, err := m.sessionLives(ctx, p.Name)
	if err != nil {
		return KillResult{}, err
	}
	if !live {
		m.adopted(p.Name)
		return KillResult{}, ErrNotFound
	}
	if err := m.Plane.Kill(ctx, p); err != nil {
		return KillResult{}, fmt.Errorf("stop %q: %w", p.Name, err)
	}
	m.adopted(p.Name)
	if m.Follow != nil {
		m.Follow.Stop(p.Name)
	}
	res := KillResult{NotCollected: true, WorkdirRetained: true}
	if m.Surface != nil && !req.NoReport {
		m.Surface(ctx, req.Requester, m.report(p.Name, res))
	}
	return res, nil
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
		return core.Profile{}, false, errors.New("profile cleanup pending")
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
			slog.Warn("a temporary agent taken back could not be bound to its channel", "agent", v.Profile.Name, "channel", channel, "error", err)
		}
	}
}

// Left is a temporary agent a restart left behind: its workdir, and whether its
// session still runs.
type Left struct {
	Name    string
	Running bool
	// Reason says why the session was not taken back: ReasonNoRecord, or
	// ReasonNotVerified. Empty for a workdir whose session is gone.
	Reason string
	// Collectable says whether ending it can first harvest its work: only a
	// workdir pao made for it can be, as the directory a configured agent's
	// session began in is not known once its profile has changed.
	Collectable bool
}

// ErrCollectUnavailable refuses to end, with a harvest, the session of a
// configured agent a restart left: the directory it works in cannot be
// established, and the current profile's may be another one. End it without
// collecting instead.
var ErrCollectUnavailable = errors.New("collecting is unavailable for a session left by a restart whose working directory cannot be established; end it without collecting")

// Why a session was left, as the operator reads it.
const (
	// ReasonNoRecord is a session of an agent pao has no record of.
	ReasonNoRecord = "no-record"
	// ReasonNotVerified is a session of a configured agent that could not be
	// confirmed as the agent's current one (its profile may have changed, or its
	// transcript or readiness could not be checked), so it was not taken back.
	ReasonNotVerified = "not-verified"
)

// Left lists the temporary agents a restart left behind, by name, for the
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
		l := Left{Name: e.Name(), Running: running, Collectable: true}
		if running {
			l.Reason = ReasonNoRecord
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

func (m *Manager) restoreLogin(rec *Record) error {
	p := &rec.Profile
	if !p.ProvisionedLogin {
		return nil
	}
	if !p.Provisioned || m.ResolveLogin == nil || m.ReleaseLogin == nil || p.Workdir != m.Workdirs.Dir(p.Name) {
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
