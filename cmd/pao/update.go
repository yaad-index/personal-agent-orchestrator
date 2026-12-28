package main

import (
	"context"
	"errors"
	"log/slog"
	"os"

	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

// installer installs release tag over the binary at path, under node.
type installer func(ctx context.Context, tag, binary string, node update.Lifecycle) error

// supervisor is the Lifecycle an update installs under, which lets the build
// it started report once the outcome is recorded, and names where that build
// reads it.
type supervisor interface {
	update.Lifecycle
	Release()
	// Running says a build it started serves under it.
	Running() bool
	// UpdateRecord is where the build that serves reads an update's outcome:
	// the record it named when it said it serves, which can be in another
	// state directory than the one the update was kept in.
	UpdateRecord() string
}

// installUpdate installs the update an agent was let make, kept at record,
// over the binary at self, under node, which keeps the previous build until
// the new one serves (ADR-0137 point 4). When the install fails before any
// build starts (a download or checksum error, say), the build in place is
// started under node first, so a build serves and names its record before the
// outcome is written. How it went is recorded where the build that serves
// reads it, before that build is released to report it; when that is another
// record than the one the update was kept at, the kept one is removed, so it
// is neither reported twice nor left behind. Two paths that reach the same
// record (a state directory reached through a symbolic link, say) are one
// record, which is kept.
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
	if !node.Running() && ctx.Err() == nil {
		// No build serves yet: start the one in place, so its own record is
		// the one the outcome goes to.
		if err := node.Restart(ctx, self); err != nil {
			slog.Error("node update: the build in place did not start", "binary", self, "error", err)
		}
	}
	to := node.UpdateRecord()
	if to == "" {
		to = record
	}
	if err := nodeadmin.WriteUpdate(to, p); err != nil {
		slog.Error("node update: how the update went could not be recorded", "version", p.Tag, "path", to, "error", err)
		return
	}
	if !sameRecord(to, record) {
		if err := os.Remove(record); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Error("node update: the update was recorded where the build that serves reads it, but the record it was kept at could not be removed", "path", record, "error", err)
		}
	}
}

// sameRecord says a and b name the same record: the same path, or two that
// reach the same file, as through a symbolic link to a state directory. When
// that cannot be told it says they are, so the record just written at a is
// never removed through b (and a b that is gone needs no removing).
func sameRecord(a, b string) bool {
	if a == b {
		return true
	}
	ai, err := os.Stat(a)
	if err != nil {
		return true
	}
	bi, err := os.Stat(b)
	if err != nil {
		return true
	}
	return os.SameFile(ai, bi)
}
