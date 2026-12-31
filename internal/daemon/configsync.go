package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/configsync"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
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
func (c configSyncer) State(ctx context.Context) apitypes.ConfigSyncStateJSON {
	st, err := c.folder.State(ctx)
	if err != nil {
		return apitypes.ConfigSyncStateJSON{}
	}
	return apitypes.ConfigSyncStateJSON{Git: true, Commit: st.Commit, Branch: st.Branch}
}

// Sync follows the branch checked out on its remote, as `pao config sync` does
// with neither --remote nor --branch, and keeps each of its refusals. When the
// folder moved the node reloads; a reload a restart-only setting refuses names
// the settings, and the node keeps its last configuration until it restarts.
func (c configSyncer) Sync(ctx context.Context) (apitypes.ConfigSyncJSON, error) {
	// A page closed mid-sync does not stop git between its steps.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), configSyncTimeout)
	defer cancel()
	res, err := c.folder.Sync(ctx, "", "")
	if err != nil {
		return apitypes.ConfigSyncJSON{}, err
	}
	out := apitypes.ConfigSyncJSON{Previous: res.Previous, Current: res.Current, Changed: res.Changed, Branch: res.Branch, Pushed: res.Pushed}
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

// ownWriteTimeout bounds the commit and push of one of pao's own writes.
const ownWriteTimeout = 2 * time.Minute

// ownWrites commits and pushes each write pao makes on its own to a file of a
// git-sourced configuration folder, such as a route change in the managed
// file, as an agent's write is (ADR-0140 point 8). warn, once set, tells the
// operator of a commit that failed: the write stays, and the next sync commits
// it while the file holds what pao wrote, provided the write was recorded,
// the file held no uncommitted change made by hand, the folder is on a branch
// and no version pao did not write is staged;
// otherwise the operator is told how to recover by hand.
func ownWrites(warn *atomic.Pointer[func(kind, text string)]) func(file string, content []byte, message string, write func() error) error {
	return func(file string, content []byte, message string, write func() error) error {
		ctx, cancel := context.WithTimeout(context.Background(), ownWriteTimeout)
		defer cancel()
		done, commitErr, err := configsync.Writes{}.Own(ctx, file, content, message, write)
		if err != nil {
			return err
		}
		subject, _, _ := strings.Cut(message, "\n")
		for _, c := range done {
			if c.PushErr != nil {
				slog.Warn("pao's own configuration change not pushed; the next 'pao config sync' pushes it", "file", file, "commit", c.Commit, "change", subject, "err", c.PushErr)
			}
		}
		if commitErr != nil {
			slog.Warn("pao's own configuration change not committed", "file", file, "change", subject, "err", commitErr)
			if f := warn.Load(); f != nil {
				next := "The next 'pao config sync' commits it while the file holds what pao wrote."
				switch {
				case errors.Is(commitErr, configsync.ErrUnrecorded):
					// No record, so a sync refuses the file as a change pao
					// did not make rather than committing it.
					next = "No sync will commit it: until it is committed or reverted by hand in the folder, 'pao config sync' refuses the folder for an uncommitted change."
				case errors.Is(commitErr, configsync.ErrChangedByHand):
					// Not recorded: pao's write keeps the hand change, which
					// is the operator's to commit or drop.
					next = "No sync will commit it, as it keeps that change: until the file is committed by hand (with the change made by hand, if it is meant to stay) or reverted, 'pao config sync' refuses the folder for an uncommitted change."
				case errors.Is(commitErr, configsync.ErrStagedByHand):
					// Recorded, but sync never stages over a version staged
					// by hand.
					next = "No sync will commit it while that version stays staged: until it is unstaged ('git restore --staged' on the file, after which the next sync commits pao's write; a new file not yet in the repository is then untracked and stays yours) or the folder's changes are committed by hand, 'pao config sync' refuses the folder for an uncommitted change."
				case errors.Is(commitErr, configsync.ErrPinned):
					// Recorded, but sync commits nothing on a pinned folder.
					next = "No sync will commit it while the folder is pinned: until it is committed or reverted by hand in the folder, 'pao config sync --branch' refuses the folder for an uncommitted change."
				}
				(*f)(core.NoticeNodeChangeFailed, fmt.Sprintf("pao wrote %s (%s) in the git-sourced configuration folder but could not commit it: %v. %s", file, subject, commitErr, next))
			}
		}
		return nil
	}
}
