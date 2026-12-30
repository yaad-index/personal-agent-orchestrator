// Package nodelog keeps the node's operational events across process handoffs.
package nodelog

import (
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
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

type handler struct {
	dir    string
	stderr io.Writer
	fields string
}

func New(dir string, stderr io.Writer) *slog.Logger {
	console := slog.NewTextHandler(stderr, nil)
	if dir == "" {
		return slog.New(console)
	}
	return slog.New(slog.NewMultiHandler(console, handler{dir: dir, stderr: stderr}))
}

// Only operational identifiers and numeric codes belong in the agent-readable
// history. Never stringify arbitrary values such as errors or request bodies.
func field(a slog.Attr) string {
	switch a.Key {
	case "agent", "tier", "action", "provider":
		if a.Value.Kind() == slog.KindString {
			return " " + a.Key + "=" + strconv.Quote(a.Value.String())
		}
	case "code":
		if a.Value.Kind() == slog.KindInt64 || a.Value.Kind() == slog.KindUint64 {
			return " code=" + a.Value.String()
		}
	}
	return ""
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	for _, a := range attrs {
		h.fields += field(a)
	}
	return h
}
func (h handler) WithGroup(string) slog.Handler                { return h }
func (h handler) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelInfo }
func (h handler) Handle(_ context.Context, r slog.Record) error {
	r.Attrs(func(a slog.Attr) bool { h.fields += field(a); return true })
	line := r.Time.UTC().Format(time.RFC3339Nano) + " " + r.Level.String() + " " + strings.ReplaceAll(r.Message, "\n", " ") + h.fields + "\n"
	if len(line) > segment {
		end := segment - 1
		for end > 0 && !utf8.RuneStart(line[end]) {
			end--
		}
		line = line[:end] + "\n"
	}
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
		return e
	}
	return nil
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
		at, e := time.Parse(time.RFC3339Nano, stamp)
		var level slog.Level
		if e == nil && !at.Before(since) && (until.IsZero() || !at.After(until)) && level.UnmarshalText([]byte(name)) == nil && level >= min && strings.Contains(message, q.Text) {
			out.Lines = append(out.Lines, line)
		}
	}
	out.Lines = out.Lines[max(0, len(out.Lines)-q.Last):]
	return out, nil
}

// Install also prevents unstructured library logs from being forwarded as
// event names by the standard library's log-to-slog bridge.
func Install(dir string) {
	slog.SetDefault(New(dir, os.Stderr))
	log.SetOutput(os.Stderr)
}
