package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/yaad-index/personal-agent-orchestrator/internal/configsync"
	"github.com/yaad-index/personal-agent-orchestrator/internal/daemon"
)

// ConfigSyncCmd brings a git-sourced configuration folder up to its remote
// (ADR-0135).
type ConfigSyncCmd struct {
	NodeFlags
	Path     string `arg:"" type:"existingfile" help:"Path to the orchestrator config file, in a git working tree."`
	Remote   string `help:"The remote to fetch. Default: the branch's configured remote, else origin."`
	Branch   string `help:"The branch to follow. Default: the branch checked out; needed to leave a rollback's pin."`
	NoReload bool   `name:"no-reload" help:"Move the folder but do not ask the running node to reload."`
}

// Run implements config sync.
func (c ConfigSyncCmd) Run() error {
	ctx, cancel := opCtx()
	defer cancel()
	return c.run(ctx, os.Stdout)
}

func (c ConfigSyncCmd) run(ctx context.Context, w io.Writer) error {
	res, err := syncFolder(c.Path).Sync(ctx, c.Remote, c.Branch)
	if err != nil {
		return err
	}
	return finishMove(w, "synced", res, c.NodeFlags, c.NoReload)
}

// ConfigRollbackCmd puts a git-sourced configuration folder back at an older
// commit.
type ConfigRollbackCmd struct {
	NodeFlags
	Ref      string `arg:"" help:"The commit, tag or branch to roll back to."`
	Path     string `arg:"" type:"existingfile" help:"Path to the orchestrator config file, in a git working tree."`
	NoReload bool   `name:"no-reload" help:"Move the folder but do not ask the running node to reload."`
}

// Run implements config rollback.
func (c ConfigRollbackCmd) Run() error {
	ctx, cancel := opCtx()
	defer cancel()
	return c.run(ctx, os.Stdout)
}

func (c ConfigRollbackCmd) run(ctx context.Context, w io.Writer) error {
	res, err := syncFolder(c.Path).Rollback(ctx, c.Ref)
	if err != nil {
		return err
	}
	if err := finishMove(w, "rolled back", res, c.NodeFlags, c.NoReload); err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "pinned to %s; 'pao config sync --branch <name>' returns to a branch, and 'pao config rollback %s' undoes this\n", res.Current[:12], res.Previous[:12])
	return err
}

func syncFolder(path string) configsync.Folder { return daemon.ConfigFolder(path) }

// finishMove reports a move and, unless told not to, has the running node
// reload. A refused reload leaves the folder moved and says so: the node keeps
// its last good configuration (ADR-0120).
func finishMove(w io.Writer, verb string, res configsync.Result, nf NodeFlags, noReload bool) error {
	if res.Owned != "" {
		if _, err := fmt.Fprintf(w, "committed changes pao made on its own as %s\n", res.Owned[:12]); err != nil {
			return err
		}
	}
	if res.Rebased {
		if _, err := fmt.Fprintf(w, "replayed the folder's own commits on the remote's new ones\n"); err != nil {
			return err
		}
	}
	if res.Pushed {
		if _, err := fmt.Fprintf(w, "pushed the folder's own commits to the remote, up to %s\n", res.Current[:12]); err != nil {
			return err
		}
	}
	if !res.Changed {
		_, err := fmt.Fprintf(w, "%s: already at %s\n", verb, res.Current[:12])
		return err
	}
	if _, err := fmt.Fprintf(w, "%s: %s -> %s\n", verb, res.Previous[:12], res.Current[:12]); err != nil {
		return err
	}
	if noReload {
		return nil
	}
	if err := (ReloadCmd{NodeFlags: nf}).run(w); err != nil {
		return fmt.Errorf("the folder moved but the node did not reload (it keeps its last good configuration): %w", err)
	}
	return nil
}
