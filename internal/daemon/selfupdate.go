package daemon

import (
	"context"
	"log/slog"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

// selfUpdateFirstLook is how long after the node serves it first looks for a
// newer release, so a node that has just started is not stopped again at once.
const selfUpdateFirstLook = 10 * time.Minute

// reportSelfUpdate tells the log and the operator how the last self-update
// went, once. It runs after the node has said it serves (servingThenReport),
// so a supervisor that started this build has recorded the outcome by then.
func reportSelfUpdate(ctx context.Context, stateDir string, notify func(context.Context, string)) {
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
	notify(ctx, o.Text())
}

// selfUpdater is the automatic self-update the configuration asks for, nil
// when it is off or the node cannot update itself (no binary or configuration
// path to check it with).
func selfUpdater(cfg config.SelfUpdate, stateDir string, opts Options, notify func(context.Context, string), ready func(*update.Staged)) *update.Auto {
	if !cfg.Auto {
		return nil
	}
	if opts.Self == "" || opts.ConfigPath == "" {
		slog.Warn("self-update: on in the configuration, but this node has no binary or configuration path to update with")
		return nil
	}
	return &update.Auto{
		Running:  opts.Version,
		Pin:      cfg.Pin,
		Every:    cfg.Every,
		Binary:   opts.Self,
		StateDir: stateDir,
		Check:    update.ConfigCheck(opts.ConfigPath, opts.StartEnviron),
		Ready:    ready,
		Notify:   notify,
	}
}
