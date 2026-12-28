package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"sync/atomic"
	"time"
)

// Auto looks for a newer published release on a schedule and, when there is
// one the operator allows, stages it: downloaded, checksum-verified and its
// configuration check passed, all while the node keeps serving. Then it asks
// the node to stop so its supervisor swaps it in. It runs in the node
// process, outside any agent's confinement; no agent is involved.
type Auto struct {
	// Busy is shared by the scheduled and manual callers. A successful
	// stage reserves the binary until the supervisor takes over.
	Busy *atomic.Bool
	// Requested is the published release explicitly confirmed for one
	// manual attempt, independent of the schedule's pin and skip list.
	Requested string
	// Running is the version of the running build. A build that is not a
	// release (a development build) never updates itself.
	Running string
	// Pin, when set, is the one release the node runs: it moves to the pin
	// when that is newer than Running and never past it. Empty follows the
	// latest release.
	Pin string
	// Every is how often to look.
	Every time.Duration
	// Binary is the absolute path of the running build.
	Binary string
	// StateDir holds the self-update record.
	StateDir string
	// Check vets a staged build before the node stops for it.
	Check Vet
	// Ready is called with a release staged, to stop the node and install
	// it. Auto stops looking after it.
	Ready func(*Staged)
	// Notify tells the operator something they should know.
	Notify func(ctx context.Context, text string)
	// Log is where Auto says what it does; nil is slog's default.
	Log *slog.Logger

	// Seams for tests: the latest release and staging.
	Latest func(ctx context.Context) (string, error)
	Stage  func(ctx context.Context, tag, binary string, check Vet, report Report) (*Staged, error)
}

func (a *Auto) log() *slog.Logger {
	if a.Log != nil {
		return a.Log
	}
	return slog.Default()
}

// Run looks once shortly after start, then every Every, until ctx ends or a
// release is staged.
func (a *Auto) Run(ctx context.Context, first time.Duration) {
	if !releaseTag.MatchString(a.Running) {
		a.log().Info("self-update: off, this build is not a release", "version", a.Running)
		return
	}
	wait := first
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = a.Every
		staged, err := a.Once(ctx)
		if err != nil {
			a.log().Warn("self-update: no update this time", "error", err)
			continue
		}
		if staged != nil {
			a.Ready(staged)
			return
		}
	}
}

// Once looks for a release to move to and stages it. It returns nil, nil
// when the node is where it should be. A release that fails its checksum or
// the configuration check is recorded as failed, the operator told, and not
// tried again, except once when a pin is newly set to it.
func (a *Auto) Once(ctx context.Context) (result *Staged, err error) {
	if a.Busy != nil {
		if !a.Busy.CompareAndSwap(false, true) {
			return nil, errors.New("an update is already in progress")
		}
		defer func() {
			if result == nil {
				a.Busy.Store(false)
			}
		}()
	}
	target := a.Pin
	if target == "" || a.Requested != "" {
		latest := a.Latest
		if latest == nil {
			latest = Latest
		}
		var err error
		if target, err = latest(ctx); err != nil {
			return nil, err
		}
	}
	if a.Requested != "" && a.Requested != target {
		return nil, errors.New("the latest release changed, check for updates again")
	}
	newer, err := Newer(target, a.Running)
	if err != nil {
		return nil, err
	}
	rec, err := ReadRecord(a.StateDir)
	if err != nil {
		return nil, fmt.Errorf("read the self-update record: %w", err)
	}
	// A failure recorded under a pin no longer in effect is forgotten as to
	// its pin, so setting that pin again counts as newly set.
	changed := false
	for t, p := range rec.FailedPins {
		if p != a.Pin {
			delete(rec.FailedPins, t)
			changed = true
		}
	}
	if !newer {
		if a.Pin != "" && a.Pin != a.Running {
			a.log().Info("self-update: pinned below the running build; holding", "pin", a.Pin, "running", a.Running)
		}
		return nil, a.writeIf(changed, rec)
	}
	if a.Requested == "" && slices.Contains(rec.Failed, target) {
		// A pin newly set to a release that failed before is the operator's
		// explicit choice of it: it is tried once more. A pin that was already
		// in effect when it failed is not, across looks and restarts alike.
		if a.Pin == "" || target != a.Pin || rec.FailedPins[target] == a.Pin {
			a.log().Info("self-update: skipping a release that failed before", "release", target)
			return nil, a.writeIf(changed, rec)
		}
		a.log().Info("self-update: trying a pinned release that failed before once more", "release", target)
		rec.Failed = slices.DeleteFunc(rec.Failed, func(t string) bool { return t == target })
	}
	rec.Attempt = &Attempt{Tag: target, Pin: a.Pin}
	if err := WriteRecord(a.StateDir, rec); err != nil {
		return nil, fmt.Errorf("write the self-update record: %w", err)
	}
	stage := a.Stage
	if stage == nil {
		stage = Stage
	}
	// A release staged but never installed (the node stopped for another
	// reason before it could) is this package's own and recognised: drop it
	// so it does not block this one.
	if left, err := StagedAt(a.Binary); err == nil && left != nil {
		if err := left.Discard(); err != nil {
			return nil, fmt.Errorf("drop a release staged before: %w", err)
		}
	}
	a.log().Info("self-update: staging", "from", a.Running, "to", target)
	// The install records its outcome in this build's state directory under
	// this pin, though its supervisor may have started under another.
	staged, err := stage(ctx, target, a.Binary, a.Check, Report{StateDir: a.StateDir, Pin: a.Pin, From: a.Running})
	if err == nil {
		return staged, nil
	}
	// A stop of the node while it stages says nothing about the release: it
	// is tried again after the start.
	if ctx.Err() == nil && (errors.Is(err, ErrChecksum) || errors.Is(err, ErrConfigCheck)) {
		o := Outcome{From: a.Running, To: target, Reason: err.Error()}
		if rerr := RecordOutcome(a.StateDir, o); rerr != nil {
			a.log().Error("self-update: the failure could not be recorded", "error", rerr)
		} else if _, rerr := TakeOutcome(a.StateDir); rerr != nil {
			a.log().Error("self-update: the failure could not be marked reported", "error", rerr)
		}
		if a.Notify != nil {
			a.Notify(ctx, o.Text())
		}
	}
	return nil, err
}

// writeIf writes rec when changed is set.
func (a *Auto) writeIf(changed bool, rec Record) error {
	if !changed {
		return nil
	}
	if err := WriteRecord(a.StateDir, rec); err != nil {
		return fmt.Errorf("write the self-update record: %w", err)
	}
	return nil
}

// ConfigCheck is the Vet that runs a candidate build's own `config check`
// on the node's configuration file, with env, within two minutes.
func ConfigCheck(configPath string, env []string) Vet {
	return func(ctx context.Context, candidate string) error {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, candidate, "config", "check", configPath)
		e := env
		if e == nil {
			e = os.Environ()
		}
		cmd.Env = withoutHandoff(e)
		cmd.Stdin = nil
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w%s", err, said(out))
		}
		return nil
	}
}
