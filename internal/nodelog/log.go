// Package nodelog keeps the node's operational events across process handoffs.
package nodelog

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const segment = 1 << 20

type Filter struct {
	Last  int    `json:"last,omitempty"`
	Since string `json:"since,omitempty"`
	Until string `json:"until,omitempty"`
	Level string `json:"level,omitempty"`
	Text  string `json:"text,omitempty"`
}
type Result struct {
	Lines []string `json:"lines"`
}

type mirror struct {
	dir    string
	stderr io.Writer
}

func New(dir string, stderr io.Writer) *slog.Logger {
	if dir != "" {
		stderr = mirror{dir, stderr}
	}
	return slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		// Preserve precision for inclusive time filters on closely spaced records.
		if len(groups) == 0 && a.Key == slog.TimeKey && a.Value.Kind() == slog.KindTime {
			return slog.String(a.Key, a.Value.Time().UTC().Format(time.RFC3339Nano))
		}
		return a
	}}))
}

// TextHandler serializes writes and escapes embedded newlines. Bound each
// complete record once so both destinations see exactly the same bytes.
func (h mirror) Write(p []byte) (int, error) {
	line := string(p)
	if len(line) > segment {
		end := segment - 1
		for end > 0 && !utf8.RuneStart(line[end]) {
			end--
		}
		line = line[:end] + "\n"
	}
	_, consoleErr := io.WriteString(h.stderr, line)
	if e := locked(h.dir, func(path string) error {
		info, e := os.Stat(path)
		if e == nil && info.Size()+int64(len(line)) > segment {
			if e = os.Rename(path, path+".1"); e != nil {
				return e
			}
		}
		f, e := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, e = f.WriteString(line)
		return errors.Join(e, f.Close())
	}); e != nil {
		_, _ = io.WriteString(h.stderr, "node log write failed\n")
		return len(p), errors.Join(consoleErr, e)
	}
	return len(p), consoleErr
}

// Supervisor and child overlap. Lock a stable inode across rotation.
func locked(dir string, fn func(string) error) error {
	f, err := os.OpenFile(filepath.Join(dir, "node.log.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return fn(filepath.Join(dir, "node.log"))
}

func Read(dir string, q Filter) (Result, error) {
	out := Result{Lines: []string{}}
	if q.Last == 0 {
		q.Last = 100
	}
	if q.Last < 1 || q.Last > 1000 {
		return out, errors.New("last must be 1 to 1000")
	}
	var since, until time.Time
	var min slog.Level
	if q.Level != "" && min.UnmarshalText([]byte(q.Level)) != nil {
		return out, errors.New("invalid minimum level")
	}
	for dst, s := range map[*time.Time]string{&since: q.Since, &until: q.Until} {
		if s != "" && dst.UnmarshalText([]byte(s)) != nil {
			return out, errors.New("use RFC3339 timestamps")
		}
	}
	if !until.IsZero() && since.After(until) {
		return out, errors.New("since exceeds until")
	}
	var data []byte
	err := locked(dir, func(path string) error {
		for _, p := range []string{path + ".1", path} {
			b, e := os.ReadFile(p)
			if e != nil && !errors.Is(e, os.ErrNotExist) {
				return e
			}
			data = append(data, b...)
		}
		return nil
	})
	if err != nil {
		return out, errors.New("cannot read node log")
	}
	for _, line := range strings.Split(string(data), "\n") {
		stamp, rest, _ := strings.Cut(line, " ")
		name, message, _ := strings.Cut(rest, " ")
		at, e := time.Parse(time.RFC3339Nano, strings.TrimPrefix(stamp, "time="))
		var level slog.Level
		if e == nil && !at.Before(since) && (until.IsZero() || !at.After(until)) && level.UnmarshalText([]byte(strings.TrimPrefix(name, "level="))) == nil && level >= min && strings.Contains(strings.TrimPrefix(message, "msg="), q.Text) {
			out.Lines = append(out.Lines, line)
		}
	}
	out.Lines = out.Lines[max(0, len(out.Lines)-q.Last):]
	return out, nil
}

// Install routes standard library logging through the same handler.
func Install(dir string) {
	slog.SetDefault(New(dir, os.Stderr))
}
