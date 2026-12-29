package codex

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// LocateTranscript follows only the launch selected by prepare. Native
// subagents can write their own rollouts alongside the interactive thread.
func (Reader) LocateTranscript(dir string) (string, error) {
	path, err := scanRollout(dir)
	if err == nil && path == "" {
		return "", os.ErrNotExist
	}
	return path, err
}

var errAmbiguousRollout = errors.New("ambiguous codex session transcript")

// A fresh CLI can accept the first message before creating a rollout.
// Once any candidate exists, readiness requires a complete primary header.
// The follower can keep waiting on os.ErrNotExist in either case.
func scanRollout(dir string) (string, error) {
	if err := privateDirs(dir); err != nil {
		return "", err
	}
	index, err := readMemoryIndex(dir)
	if err != nil {
		return "", err
	}
	base := filepath.Join(dir, "live", "sessions")
	var found string
	var candidate bool
	err = filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
		if path == base && d == nil && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if path == base && !d.IsDir() {
			return errors.New("invalid codex sessions directory")
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("unexpected link in codex session")
		}
		match, _ := filepath.Match("rollout-*.jsonl", d.Name())
		if !match || index.Prior[path] {
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("unexpected codex transcript file type")
		}
		candidate = true
		primary, err := primaryRollout(dir, path)
		if err != nil || !primary {
			return err
		}
		if found != "" {
			return errAmbiguousRollout
		}
		found = path
		return nil
	})
	if err != nil {
		return "", err
	}
	if candidate && found == "" {
		return "", os.ErrNotExist
	}
	return found, nil
}

var threadID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func primaryRollout(dir, path string) (bool, error) {
	cwd, err := primaryWorkdir(path)
	if err != nil || cwd == "" {
		return false, err
	}
	home := filepath.Dir(filepath.Dir(dir))
	if transcriptDir(home, cwd) != filepath.Clean(dir) && (Adapter{}).TranscriptDir(home, core.Profile{Workdir: cwd, Provisioned: true}) != filepath.Clean(dir) {
		return false, errors.New("codex session workdir mismatch")
	}
	return true, nil
}

// Inspect only a complete first record. A rollout can appear before its
// metadata is flushed. Never forward a candidate on a partial header.
func primaryWorkdir(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	const limit = 4 << 20
	line, err := bufio.NewReader(io.LimitReader(f, limit)).ReadBytes('\n')
	if errors.Is(err, io.EOF) {
		if len(line) == limit {
			return "", errors.New("codex session metadata too large")
		}
		return "", os.ErrNotExist
	}
	if err != nil {
		return "", err
	}
	var meta struct {
		Type    string
		Payload struct {
			ID, Cwd string
			Source  json.RawMessage
		}
	}
	if json.Unmarshal(line, &meta) != nil || meta.Type != "session_meta" ||
		!threadID.MatchString(meta.Payload.ID) || !strings.HasSuffix(filepath.Base(path), "-"+meta.Payload.ID+".jsonl") {
		return "", errors.New("invalid codex session metadata")
	}
	var origin struct{ Subagent json.RawMessage }
	if json.Unmarshal(meta.Payload.Source, &origin) == nil && len(origin.Subagent) > 0 && string(origin.Subagent) != "null" {
		return "", nil
	}
	if !filepath.IsAbs(meta.Payload.Cwd) {
		return "", errors.New("codex session workdir mismatch")
	}
	return meta.Payload.Cwd, nil
}

// ResumeSession uses the same primary rollout and memory scope as the live reader.
func (Adapter) ResumeSession(p core.Profile, l backend.Launch) (string, error) {
	if !memoryMatches(p, l) {
		return "", errors.New("session memory scope changed")
	}
	path, err := (Reader{}).LocateTranscript(p.Transcript.Path)
	if err != nil {
		return "", err
	}
	cwd, err := primaryWorkdir(path)
	if err != nil || cwd != p.Workdir {
		return "", errors.New("session workdir changed")
	}
	name := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	return name[len(name)-36:], nil
}
