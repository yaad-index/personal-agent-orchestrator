package nodeadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

// KindRestart is the kind of a restart an agent asks for: the gate judges it
// as pao.node_admin.restart_node, its own act, apart from every configuration
// write, so an allowed write never also allows a restart (ADR-0137 points 4
// and 8).
const KindRestart = "restart_node"

// maxReason bounds the reason an agent gives for a restart, which the gate
// shows the operator.
const maxReason = 500

// ErrRestartLoop is a restart the loop guard refused: agents asked for too
// many restarts too close together.
var ErrRestartLoop = errors.New("restart refused by the restart-loop guard")

// The loop guard's defaults: at most DefaultRestartMax agent-asked restarts
// within DefaultRestartWindow, and none within DefaultRestartGap of the last.
const (
	DefaultRestartMax    = 3
	DefaultRestartWindow = time.Hour
	DefaultRestartGap    = 5 * time.Minute
)

// RestartGuard keeps agents from restarting the node in a loop. It records
// each restart an agent was let make in a file, since a restart ends the
// process that would remember it in memory, and refuses a restart that comes
// within Gap of the last, or once Max were made within Window. Only agents'
// restarts are counted; the operator restarting the node is not limited.
type RestartGuard struct {
	// Path is the file the restarts are recorded in, in the state directory.
	Path string
	// Max is how many restarts are allowed within Window; zero is
	// DefaultRestartMax.
	Max int
	// Window is how far back restarts are counted; zero is
	// DefaultRestartWindow.
	Window time.Duration
	// Gap is the least time between two restarts; zero is DefaultRestartGap.
	Gap time.Duration
	// Now is the clock; nil is time.Now.
	Now func() time.Time

	mu sync.Mutex
}

type restartRecord struct {
	Restarts []time.Time `json:"restarts"`
}

func (g *RestartGuard) limits() (int, time.Duration, time.Duration) {
	most, window, gap := g.Max, g.Window, g.Gap
	if most <= 0 {
		most = DefaultRestartMax
	}
	if window <= 0 {
		window = DefaultRestartWindow
	}
	if gap <= 0 {
		gap = DefaultRestartGap
	}
	return most, window, gap
}

func (g *RestartGuard) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Check reports whether a restart would be let through now, recording
// nothing.
func (g *RestartGuard) Check() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, err := g.check(g.now())
	return err
}

// Take records a restart at now if the guard lets it through, as one step, so
// two restarts asked together cannot both pass. The record is on disk before
// it returns: a restart it could not record is refused, since the guard would
// not see it after the node came back.
func (g *RestartGuard) Take() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	recent, err := g.check(now)
	if err != nil {
		return err
	}
	return g.write(append(recent, now))
}

// check reads the record and refuses a restart at now that would make a loop.
// It returns the restarts still within the window, oldest first.
func (g *RestartGuard) check(now time.Time) ([]time.Time, error) {
	most, window, gap := g.limits()
	all, err := g.read()
	if err != nil {
		return nil, err
	}
	var recent []time.Time
	for _, t := range all {
		if now.Sub(t) < window {
			recent = append(recent, t)
		}
	}
	if n := len(recent); n > 0 {
		last := recent[n-1]
		if wait := gap - now.Sub(last); wait > 0 {
			return nil, fmt.Errorf("%w: the node was restarted by an agent at %s; the next restart may be asked for after %s", ErrRestartLoop, last.UTC().Format(time.RFC3339), last.Add(gap).UTC().Format(time.RFC3339))
		}
		if n >= most {
			return nil, fmt.Errorf("%w: agents restarted the node %d times within %s; the next restart may be asked for after %s, or the operator restarts it", ErrRestartLoop, n, window, recent[n-most].Add(window).UTC().Format(time.RFC3339))
		}
	}
	return recent, nil
}

// read loads the record. A missing file is no restarts; one that does not
// read refuses, so a damaged record never lets a loop through.
func (g *RestartGuard) read() ([]time.Time, error) {
	if g.Path == "" {
		return nil, fmt.Errorf("%w: no record of earlier restarts is kept", ErrRestartLoop)
	}
	b, err := os.ReadFile(g.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: the record of earlier restarts could not be read: %v", ErrRestartLoop, err)
	}
	var r restartRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%w: the record of earlier restarts in %s is damaged (%v); the operator may remove it", ErrRestartLoop, g.Path, err)
	}
	return r.Restarts, nil
}

// write replaces the record durably: written to a temporary file, synced, and
// renamed over the old one.
func (g *RestartGuard) write(restarts []time.Time) error {
	b, err := json.Marshal(restartRecord{Restarts: restarts})
	if err != nil {
		return err
	}
	dir := filepath.Dir(g.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("%w: the restart could not be recorded: %v", ErrRestartLoop, err)
	}
	f, err := os.CreateTemp(dir, filepath.Base(g.Path)+".*")
	if err != nil {
		return fmt.Errorf("%w: the restart could not be recorded: %v", ErrRestartLoop, err)
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if _, err := f.Write(b); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, g.Path)
	}
	if err != nil {
		return fmt.Errorf("%w: the restart could not be recorded: %v", ErrRestartLoop, err)
	}
	return nil
}

// Restart asks the gate to restart the node at the asking of who, for reason,
// and restarts it once allowed (ADR-0137 point 4). Agents keep running across
// the restart (ADR-0051), so the one asking is still there after it.
//
// It is its own act at the gate, pao.node_admin.restart_node, never part of a
// configuration write. Before the gate it is refused when the loop guard would
// refuse it, or when the configuration on disk would not start the node;
// both are checked again once allowed, and the restart is recorded before the
// node is asked to stop, so a node that comes back sees it.
func (s *Service) Restart(ctx context.Context, who access.Subject, reason string) (Outcome, error) {
	if err := s.mayAsk(who, KindRestart); err != nil {
		return Outcome{}, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Outcome{}, fmt.Errorf("%w: say why the node is to restart", ErrInvalid)
	}
	if len(reason) > maxReason {
		return Outcome{}, fmt.Errorf("%w: the reason is longer than %d bytes", ErrInvalid, maxReason)
	}
	if s.RestartNode == nil {
		return Outcome{}, fmt.Errorf("%w: this node cannot be restarted from inside", ErrForbidden)
	}
	if s.Restarts == nil {
		return Outcome{}, fmt.Errorf("%w: this node keeps no restart-loop guard, so an agent cannot restart it", ErrForbidden)
	}
	if err := s.Restarts.Check(); err != nil {
		return Outcome{}, err
	}
	if err := s.startable(); err != nil {
		return Outcome{}, err
	}
	out, err := s.Act(ctx, who, KindRestart, map[string]any{"reason": reason})
	if err != nil {
		return Outcome{}, err
	}
	// What was checked before the gate may have changed while the operator
	// was asked: another restart, or an edit to the configuration on disk.
	if err := s.startable(); err != nil {
		s.Finish(ctx, who, out, err)
		return Outcome{}, err
	}
	if err := s.Restarts.Take(); err != nil {
		s.Finish(ctx, who, out, err)
		return Outcome{}, err
	}
	s.RestartNode()
	// Asking is all that can be done from here: the node stops once this
	// returns and starts again; whether it came back is its own log.
	out.Detail["outcome"] = "the node was asked to stop and start again"
	s.Finish(ctx, who, out, nil)
	return out, nil
}

// startable refuses a restart the node would not come back from.
func (s *Service) startable() error {
	if s.RestartCheck == nil {
		return nil
	}
	if err := s.RestartCheck(); err != nil {
		return fmt.Errorf("%w: the node would not come back from a restart: %v", ErrInvalid, err)
	}
	return nil
}
