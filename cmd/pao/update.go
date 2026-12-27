package main

import (
	"context"
	"log/slog"

	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

// installer installs release tag over the binary at path, checked by node.
type installer func(ctx context.Context, tag, binary string, node update.Lifecycle) error

// installUpdate installs the update an agent was let make, kept at record,
// over the binary at self, checking the new build against the configuration
// at conf before keeping it (ADR-0137 point 4). How it went is added to the
// record for the node that starts next to report. A failed install leaves the
// previous build at self; either way the caller starts self again.
func installUpdate(ctx context.Context, install installer, record, self, conf string, env []string) {
	p, ok, err := nodeadmin.ReadUpdate(record)
	if err != nil {
		slog.Error("node update: the update to install could not be read; starting again without it", "error", err)
		return
	}
	if !ok {
		slog.Error("node update: asked to update, but no update is kept; starting again without one", "path", record)
		return
	}
	slog.Info("node update: installing", "version", p.Tag, "binary", self)
	err = install(ctx, p.Tag, self, update.StartCheck{Config: conf, Env: env})
	p.Ran = true
	if err != nil {
		p.Failed = err.Error()
		slog.Error("node update: the update was not installed", "version", p.Tag, "error", err)
	} else {
		slog.Info("node update: installed", "version", p.Tag)
	}
	if err := nodeadmin.WriteUpdate(record, p); err != nil {
		slog.Error("node update: how the update went could not be recorded", "version", p.Tag, "error", err)
	}
}
