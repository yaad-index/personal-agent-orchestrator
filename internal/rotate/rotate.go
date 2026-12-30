// Package rotate keeps an append-only log file from growing without bound, the
// way logrotate would: when a write would take the file past its size limit,
// the file becomes <name>.1, the older ones shift up by one, and the oldest
// beyond the kept count is deleted. It is the one rotation pao uses, for the
// node log and for each person's notices alike.
//
// Every write and every rotation happens under an exclusive lock on a
// <name>.lock file beside the log, whose inode never moves, so two processes
// writing the same log, such as the supervisor and the daemon across a
// handoff, never rotate it twice or write into a file being renamed. All the
// state is on disk, so a restart carries on where the last process stopped.
package rotate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// The defaults a node uses when its configuration sets no limit.
const (
	// DefaultMaxSize is the size, in bytes, past which a log rotates.
	DefaultMaxSize = 10 << 20
	// DefaultKeep is how many rotated files are kept beside the live one.
	DefaultKeep = 5
	// MaxKeep bounds the number of configured backups.
	MaxKeep = 100
)

// File is one rotated log. Its zero limits are the defaults.
type File struct {
	// Path is the live log; the rotated ones are Path.1 (the newest) up to
	// Path.<Keep> (the oldest).
	Path string
	// MaxSize is the size in bytes a write may not take the live log past;
	// a write that would is made to a fresh file after a rotation. A single
	// write larger than MaxSize still goes whole into a fresh file.
	MaxSize int64
	// Keep is how many rotated files are kept.
	Keep int
	// Mode is the permission a new file is made with; zero is 0600.
	Mode os.FileMode
}

func (f File) maxSize() int64 {
	if f.MaxSize > 0 {
		return f.MaxSize
	}
	return DefaultMaxSize
}

func (f File) keep() int {
	if f.Keep > 0 {
		return f.Keep
	}
	return DefaultKeep
}

func (f File) mode() os.FileMode {
	if f.Mode != 0 {
		return f.Mode
	}
	return 0o600
}

// Append writes p at the end of the live log, rotating first when p would take
// it past MaxSize. p is written in one call, so a reader never sees half of it.
func (f File) Append(p []byte) error {
	return f.Locked(func() error {
		info, err := os.Stat(f.Path)
		switch {
		case err == nil && info.Size() > 0 && info.Size()+int64(len(p)) > f.maxSize():
			if err := f.rotate(); err != nil {
				return err
			}
		case err != nil && !errors.Is(err, os.ErrNotExist):
			return err
		}
		w, err := os.OpenFile(f.Path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, f.mode())
		if err != nil {
			return err
		}
		_, err = w.Write(p)
		return errors.Join(err, w.Close())
	})
}

// rotate shifts the files up by one, the oldest beyond Keep deleted, and moves
// the live log to Path.1. The caller holds the lock.
func (f File) rotate() error {
	keep := f.keep()
	if err := f.prune(keep); err != nil {
		return err
	}
	for i := keep - 1; i >= 1; i-- {
		if err := os.Rename(f.name(i), f.name(i+1)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.Rename(f.Path, f.name(1))
}

// prune deletes every rotated file numbered from keep up, so that after the
// shift none is left beyond Keep: those a process with a larger Keep left, as
// well as the oldest one. The caller holds the lock.
func (f File) prune(keep int) error {
	entries, err := os.ReadDir(filepath.Dir(f.Path))
	if err != nil {
		return err
	}
	prefix := filepath.Base(f.Path) + "."
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), prefix)
		if !ok {
			continue
		}
		if n, err := strconv.Atoi(rest); err != nil || n < keep || strconv.Itoa(n) != rest {
			continue
		}
		if err := os.Remove(filepath.Join(filepath.Dir(f.Path), e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// name is the rotated file n, or the live log for 0.
func (f File) name(n int) string {
	if n == 0 {
		return f.Path
	}
	return f.Path + "." + strconv.Itoa(n)
}

// Files is the log's files that exist, oldest first, the live log last. Call
// it inside Locked to read them while no write or rotation moves them.
func (f File) Files() ([]string, error) {
	var out []string
	for i := f.keep(); i >= 0; i-- {
		switch _, err := os.Stat(f.name(i)); {
		case err == nil:
			out = append(out, f.name(i))
		case !errors.Is(err, os.ErrNotExist):
			return nil, err
		}
	}
	return out, nil
}

// Locked runs fn while it holds the log's lock, which every write and rotation
// takes. A reader that must see the files as one consistent set calls Files
// inside it.
func (f File) Locked(fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return err
	}
	l, err := os.OpenFile(f.Path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = l.Close() }()
	if err := syscall.Flock(int(l.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("lock %s: %w", l.Name(), err)
	}
	return fn()
}
