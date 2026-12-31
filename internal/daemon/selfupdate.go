package daemon

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

// selfUpdateFirstLook is how long after the node serves it first looks for a
// newer release, so a node that has just started is not stopped again at once.
const selfUpdateFirstLook = 10 * time.Minute

// reportSelfUpdate tells the log and the operator how the last self-update
// went, once. It runs after the node has said it serves (servingThenReport),
// so a supervisor that started this build has recorded the outcome by then.
func reportSelfUpdate(ctx context.Context, stateDir string, notify func(context.Context, *core.Notice, string)) {
	o, err := update.TakeOutcome(stateDir)
	if err != nil {
		slog.Warn("self-update: the record could not be read", "error", err)
		return
	}
	if o == nil {
		return
	}
	if o.Updated {
		slog.Info("self-update: updated", "from", o.From, "to", o.To)
	} else {
		slog.Error("self-update: not updated", "from", o.From, "to", o.To, "reason", o.Reason)
	}
	n := core.NewNotice(core.NoticeUpdate)
	if !o.Updated {
		n = core.NewNotice(core.NoticeUpdateFailed)
	}
	notify(ctx, n, o.Text())
}

// legacySupervisorText is what the operator is told when the node would
// update itself but serves under a supervisor that cannot install the
// release it stages.
const legacySupervisorText = "pao will not update itself yet: it runs under a supervisor from an earlier release, which cannot install a release the node stages. Restart the pao service to let it update itself."

// Both entry points use the same release source, staging reservation and
// shutdown callback. The schedule starts only after reporting the last boot.
type nodeUpdates struct {
	status  apitypes.UpdateStatus
	auto    update.Auto
	started chan struct{}
}

func newNodeUpdates(cfg config.SelfUpdate, stateDir string, opts Options, notify func(context.Context, string), ready func(*update.Staged)) *nodeUpdates {
	status := apitypes.UpdateStatus{Version: opts.Version, Auto: cfg.Auto, Pin: cfg.Pin}
	if !update.ValidTag(opts.Version) {
		status.Version = "Development build"
		status.Unavailable = "Only a release build can install updates."
	}
	if opts.Self == "" || opts.ConfigPath == "" {
		status.Unavailable = "The binary and configuration paths are required to install updates."
	}
	if opts.LegacySupervisor {
		status.Unavailable = legacySupervisorText
	}
	return &nodeUpdates{status: status, started: make(chan struct{}), auto: update.Auto{
		Busy: new(atomic.Bool), Latest: update.Latest,
		Running: opts.Version, Pin: cfg.Pin, Every: cfg.Every, Binary: opts.Self, StateDir: stateDir,
		Check: update.ConfigCheck(opts.ConfigPath, opts.StartEnviron), Ready: ready, Notify: notify,
	}}
}

func (u *nodeUpdates) scheduled(ctx context.Context) *update.Auto {
	if !u.status.Auto {
		return nil
	}
	if reason := u.status.Unavailable; reason != "" {
		slog.Warn("self-update disabled", "reason", reason)
		if reason == legacySupervisorText {
			u.auto.Notify(ctx, reason)
		}
		return nil
	}
	return &u.auto
}

func (u *nodeUpdates) Status() apitypes.UpdateStatus { return u.status }

func (u *nodeUpdates) Check(ctx context.Context) (apitypes.UpdateStatus, error) {
	status := u.Status()
	tag, err := u.auto.Latest(ctx)
	if err != nil {
		return status, err
	}
	status.Latest = tag
	if update.ValidTag(u.auto.Running) {
		status.Newer, err = update.Newer(tag, u.auto.Running)
	}
	return status, err
}

func (u *nodeUpdates) Install(ctx context.Context, tag string) error {
	if reason := u.status.Unavailable; reason != "" {
		return errors.New(reason)
	}
	if err := update.Check(tag); err != nil {
		return err
	}
	select {
	case <-u.started:
	default:
		return errors.New("the node is still starting")
	}
	// A request owns its selection. Never change the live scheduler's pin.
	attempt := u.auto
	attempt.Requested = tag
	staged, err := attempt.Once(ctx)
	if err != nil {
		return err
	}
	if staged == nil {
		return errors.New("the selected release is not newer than the running build")
	}
	attempt.Ready(staged)
	return nil
}
