// Package nodelog keeps the node's operational events across process handoffs.
package nodelog

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yaad-index/personal-agent-orchestrator/internal/rotate"
)

const maxRecord = 1 << 20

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
	file   rotate.File
	stderr io.Writer
}

func New(dir string, stderr io.Writer) *slog.Logger {
	return newLogger(dir, stderr, rotate.File{})
}
func newLogger(dir string, stderr io.Writer, policy rotate.File) *slog.Logger {
	if dir != "" {
		policy.Path = filepath.Join(dir, "node.log")
		stderr = mirror{policy, stderr}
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
	if len(line) > maxRecord {
		end := maxRecord - 1
		for end > 0 && !utf8.RuneStart(line[end]) {
			end--
		}
		line = line[:end] + "\n"
	}
	_, consoleErr := io.WriteString(h.stderr, line)
	if e := h.file.Append([]byte(line)); e != nil {
		_, _ = io.WriteString(h.stderr, "node log write failed\n")
		return len(p), errors.Join(consoleErr, e)
	}
	return len(p), consoleErr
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
	scan := func(path string) error {
		f, e := os.Open(path)
		if errors.Is(e, os.ErrNotExist) {
			return nil
		}
		if e != nil {
			return e
		}
		defer func() { _ = f.Close() }()
		scanner := bufio.NewScanner(f)
		scanner.Buffer(nil, maxRecord+1)
		for scanner.Scan() {
			line := scanner.Text()
			stamp, rest, _ := strings.Cut(line, " ")
			name, message, _ := strings.Cut(rest, " ")
			at, e := time.Parse(time.RFC3339Nano, strings.TrimPrefix(stamp, "time="))
			var level slog.Level
			if e == nil && !at.Before(since) && (until.IsZero() || !at.After(until)) && level.UnmarshalText([]byte(strings.TrimPrefix(name, "level="))) == nil && level >= min && strings.Contains(strings.TrimPrefix(message, "msg="), q.Text) {
				out.Lines = append(out.Lines, line)
			}
			if len(out.Lines) > q.Last {
				out.Lines = out.Lines[1:]
			}
		}
		return scanner.Err()
	}
	// Include all retained generations even if the configured count changed.
	file := rotate.File{Path: filepath.Join(dir, "node.log"), Keep: rotate.MaxKeep}
	err := file.Locked(func() error {
		paths, err := file.Files()
		if err != nil {
			return err
		}
		for _, path := range paths {
			if err := scan(path); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Result{}, errors.New("cannot read node log")
	}
	return out, nil
}

// Install routes standard library logging through the same handler.
func Install(dir string, maxSize int64, keep int) {
	slog.SetDefault(newLogger(dir, os.Stderr, rotate.File{MaxSize: maxSize, Keep: keep}))
}
