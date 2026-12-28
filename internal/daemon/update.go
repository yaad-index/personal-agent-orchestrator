package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
)

// nodeUpdateFile keeps, in the state directory, an update an agent was let
// make, across the restart that installs it (ADR-0137 point 4).
const nodeUpdateFile = "node-update.json"

// UpdatePath is where the update an agent was let make is kept in stateDir:
// written before the node stops, the outcome of installing it added by pao
// run, and reported and removed by the node that comes back.
func UpdatePath(stateDir string) string { return filepath.Join(stateDir, nodeUpdateFile) }

// ErrUpdate is what Run returns when it stopped to update the node's build at
// an agent's asking: the caller installs the release kept at UpdatePath,
// records how that went there, and starts the node again.
var ErrUpdate = errors.New("pao was asked to update its build")

// servingThenReport says the node serves, waiting until it may report, and
// then reports any update it was installed by.
func servingThenReport(ctx context.Context, serving func(context.Context), path string, admin *nodeadmin.Service, tell func(ctx context.Context, agent, text string)) {
	if serving != nil {
		serving(ctx)
	}
	reportUpdate(ctx, path, admin, tell)
}

// reportUpdate reports, once the node is back, what came of an update an agent
// asked for: to the log and the operator as any act's outcome is, and to the
// agent that asked, which kept running across it. The record is removed once
// reported, so it is reported once.
func reportUpdate(ctx context.Context, path string, admin *nodeadmin.Service, tell func(ctx context.Context, agent, text string)) {
	p, ok, err := nodeadmin.ReadUpdate(path)
	if err != nil {
		slog.Error("node update: the outcome of an update could not be read; the record is left for the operator", "path", path, "error", err)
		return
	}
	if !ok {
		return
	}
	defer func() {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Error("node update: the record of a reported update could not be removed", "path", path, "error", err)
		}
	}()
	if admin == nil {
		slog.Warn("node update: an update was kept but this node takes no node administration; it is not reported", "agent", p.Agent, "version", p.Tag)
		return
	}
	text := fmt.Sprintf("The node update to %s you asked for was done: the node now runs it.", p.Tag)
	if failure := admin.ReportUpdate(ctx, p); failure != nil {
		text = fmt.Sprintf("The node update to %s you asked for failed: %v", p.Tag, failure)
	}
	if tell != nil {
		tell(ctx, p.Agent, text)
	}
}

// keepUpdate is the node's UpdateNode: it keeps u where pao run reads it, then
// asks the node to stop a moment later, so the agent hears it was allowed
// before pao's tools stop.
func keepUpdate(path string, ask func()) func(nodeadmin.PendingUpdate) error {
	return func(u nodeadmin.PendingUpdate) error {
		if err := nodeadmin.WriteUpdate(path, u); err != nil {
			return err
		}
		ask()
		return nil
	}
}
