package main

import (
	"context"
	"log/slog"

	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

// installer installs release tag over the binary at path, under node.
type installer func(ctx context.Context, tag, binary string, node update.Lifecycle) error

// supervisor is the Lifecycle an update installs under, which lets the build
// it started report once the outcome is recorded.
type supervisor interface {
	update.Lifecycle
	Release()
}

// installUpdate installs the update an agent was let make, kept at record,
// over the binary at self, under node, which keeps the previous build until
// the new one serves (ADR-0137 point 4). How it went is added to the record
// before the build that serves is released to report it.
func installUpdate(ctx context.Context, install installer, record, self string, node supervisor) {
	defer node.Release()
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
	err = install(ctx, p.Tag, self, node)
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
