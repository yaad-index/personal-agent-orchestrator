package daemon

import (
	"context"
	"errors"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/configsync"
)

// configSyncTimeout bounds a sync asked from the management UI, as the
// command bounds its own.
const configSyncTimeout = 5 * time.Minute

// ConfigFolder is the configuration folder whose pao.yaml is at path, as `pao
// config sync` and the management UI's sync move it (ADR-0135): a candidate
// commit is checked as `pao config check` checks it.
func ConfigFolder(path string) configsync.Folder { return compiledBackends().configFolder(path) }

func (nb nodeBackends) configFolder(path string) configsync.Folder {
	return configsync.Folder{Config: path, Check: func(p string) error {
		_, _, err := nb.CheckConfig(p)
		return err
	}}
}

// configSyncer is the management UI's sync of a git-sourced configuration
// folder: the command's sync, then the node's own reload, as the command asks
// of it.
type configSyncer struct {
	folder configsync.Folder
	reload func() (Reloaded, error)
}

var _ local.ConfigSyncAPI = configSyncer{}

// State says whether the folder is a git working tree, and where it stands.
func (c configSyncer) State(ctx context.Context) local.ConfigSyncStateJSON {
	st, err := c.folder.State(ctx)
	if err != nil {
		return local.ConfigSyncStateJSON{}
	}
	return local.ConfigSyncStateJSON{Git: true, Commit: st.Commit, Branch: st.Branch}
}

// Sync follows the branch checked out on its remote, as `pao config sync` does
// with neither --remote nor --branch, and keeps each of its refusals. When the
// folder moved the node reloads; a reload a restart-only setting refuses names
// the settings, and the node keeps its last configuration until it restarts.
func (c configSyncer) Sync(ctx context.Context) (local.ConfigSyncJSON, error) {
	// A page closed mid-sync does not stop git between its steps.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), configSyncTimeout)
	defer cancel()
	res, err := c.folder.Sync(ctx, "", "")
	if err != nil {
		return local.ConfigSyncJSON{}, err
	}
	out := local.ConfigSyncJSON{Previous: res.Previous, Current: res.Current, Changed: res.Changed, Branch: res.Branch, Pushed: res.Pushed}
	if !res.Changed {
		return out, nil
	}
	got, err := c.reload()
	var restart *RestartOnlyError
	switch {
	case errors.As(err, &restart):
		out.RestartOnly = restart.Settings
	case err != nil:
		out.ReloadError = "the folder moved but the node did not reload (it keeps its last good configuration): " + err.Error()
	default:
		out.Applied, out.Notes = got.Applied, got.Notes
	}
	return out, nil
}
