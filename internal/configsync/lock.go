package configsync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"golang.org/x/sys/unix"
)

// lockName is the lock file, in a working tree's git directory, that an
// agent's write and commit, a sync and a rollback each hold while they change
// the working tree, so a `pao config sync` run from the command line never
// runs git on the tree between a write and its commit.
const lockName = "pao-config.lock"

// lockWait bounds how long a lock is waited for when the context sets no
// earlier deadline.
const lockWait = 2 * time.Minute

// lockPoll is how often a held lock is tried again.
const lockPoll = 50 * time.Millisecond

// lockDir takes the lock in the git directory of the working tree at top,
// waiting while another process holds it. The returned function releases it.
func (w Writes) lockDir(ctx context.Context, top string) (func(), error) {
	dir, err := w.run(ctx, top, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	return lockFile(ctx, filepath.Join(dir, lockName))
}

func lockFile(ctx context.Context, path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the configuration folder's lock: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			_ = f.Close()
			return nil, fmt.Errorf("take the configuration folder's lock: %w", err)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, fmt.Errorf("the configuration folder is busy (%s is held): %w", path, ctx.Err())
		case <-time.After(lockPoll):
		}
	}
}

// Lock takes the lock of each git working tree files lie in, in a fixed
// order, so that nothing else pao runs moves or commits in them until the
// returned function is called. A file in no working tree takes none; one
// git cannot read is an error, as for Ready.
func (w Writes) Lock(ctx context.Context, files []string) (func(), error) {
	trees, err := w.trees(ctx, files)
	if err != nil {
		return nil, err
	}
	tops := make([]string, 0, len(trees))
	for _, t := range trees {
		tops = append(tops, t.top)
	}
	sort.Strings(tops)
	var held []func()
	unlock := func() {
		for i := len(held) - 1; i >= 0; i-- {
			held[i]()
		}
	}
	for _, top := range tops {
		u, err := w.lockDir(ctx, top)
		if err != nil {
			unlock()
			return nil, fmt.Errorf("%s: %w", top, err)
		}
		held = append(held, u)
	}
	return unlock, nil
}
