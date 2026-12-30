// Package rotatelog appends complete records across process handoffs.
package rotatelog

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

type Policy struct {
	MaxBytes int `yaml:"max_bytes,omitempty"`
	Backups  int `yaml:"backups,omitempty"`
}

func (p Policy) Validate() error {
	if p.MaxBytes < 0 || p.Backups < 0 {
		return errors.New("log_rotation max_bytes and backups must be nonnegative")
	}
	return nil
}

func (p Policy) Size() int {
	if p.MaxBytes <= 0 {
		return 1 << 20
	}
	return p.MaxBytes
}

// Lock the same inode while the active file and its backups change names.
func locked(path string, fn func() error) error {
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return fn()
}

func backups(path string) ([]int, error) {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	var nums []int
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), filepath.Base(path)+".")
		if !ok || entry.IsDir() {
			continue
		}
		if n, e := strconv.Atoi(suffix); e == nil && n > 0 && strconv.Itoa(n) == suffix {
			nums = append(nums, n)
		}
	}
	slices.Sort(nums)
	slices.Reverse(nums)
	return nums, nil
}

// Append rotates before a record would overflow. An oversized record gets
// a file to itself so a JSON line is never split or truncated.
func (p Policy) Append(path string, line []byte) error {
	if err := p.Validate(); err != nil {
		return err
	}
	return locked(path, func() error {
		info, err := os.Stat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && info.Size() > 0 && info.Size() > int64(p.Size()-len(line)) {
			keep := p.Backups
			if keep == 0 {
				keep = 5
			}
			nums, err := backups(path)
			if err != nil {
				return err
			}
			for _, n := range nums {
				src := path + "." + strconv.Itoa(n)
				if n >= keep {
					err = os.Remove(src)
				} else {
					err = os.Rename(src, path+"."+strconv.Itoa(n+1))
				}
				if err != nil {
					return err
				}
			}
			if err = os.Rename(path, path+".1"); err != nil {
				return err
			}
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = f.Write(line)
		return errors.Join(err, f.Close())
	})
}

// Visit walks the retained files oldest first under the writer lock.
func Visit(path string, fn func(string) error) error {
	return locked(path, func() error {
		nums, err := backups(path)
		if err != nil {
			return err
		}
		for _, n := range nums {
			if err = fn(path + "." + strconv.Itoa(n)); err != nil {
				return err
			}
		}
		return fn(path)
	})
}
