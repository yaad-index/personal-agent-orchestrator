package update

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Lifecycle runs in a supervisor that survives a failed start. Migrate must
// either leave configuration unchanged or return an undo function, including
// on partial failure. Restart must wait for readiness and stop a failed build
// before returning an error. It is called again after restoring the old build.
type Lifecycle interface {
	Migrate(ctx context.Context, binary string) (undo func() error, err error)
	Restart(ctx context.Context, binary string) error
}

// Install replaces a regular executable at an absolute path after approval.
// The release tag must be the one approved. A failed recovery leaves the
// staging directory in place for inspection and blocks subsequent installs.
func Install(ctx context.Context, tag, binary string, node Lifecycle) error {
	return install(ctx, releaseClient(), tag, binary, node)
}

func install(ctx context.Context, client *http.Client, tag, binary string, node Lifecycle) (err error) {
	if !filepath.IsAbs(binary) || node == nil {
		return errors.New("update requires an absolute path and a supervisor")
	}
	info, err := os.Lstat(binary)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return errors.New("expected a regular executable")
	}
	// One transaction per binary. Stage on the same filesystem for atomic rename.
	dir := binary + ".update"
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			err = errors.Join(err, os.RemoveAll(dir))
		}
	}()
	candidate, backup := filepath.Join(dir, "new"), filepath.Join(dir, "previous")
	if err = download(ctx, client, tag, candidate, info.Mode().Perm()); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.Link(binary, backup); err != nil {
		return fmt.Errorf("back up binary: %w", err)
	}
	if err = os.Rename(candidate, binary); err != nil {
		return fmt.Errorf("install binary: %w", err)
	}
	undo, err := node.Migrate(ctx, binary)
	if err != nil {
		err = fmt.Errorf("migrate configuration: %w", err)
	} else if err = ctx.Err(); err == nil {
		if err = node.Restart(ctx, binary); err == nil {
			return nil
		}
		err = fmt.Errorf("start updated build: %w", err)
	}
	// Cancellation of the attempted update must not cancel recovery.
	restore := os.Rename(backup, binary)
	if undo != nil {
		restore = errors.Join(restore, undo())
	}
	if restore == nil {
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		restore = node.Restart(recovery, binary)
	}
	if restore != nil {
		keep = true
		return errors.Join(err, fmt.Errorf("rollback failed (inspect %s): %w", dir, restore))
	}
	return fmt.Errorf("rolled back update: %w", err)
}
