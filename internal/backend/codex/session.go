package codex

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/workfile"
)

// sessionReader follows one persisted SessionStart from a single launch.
// The native home visible in the pane can differ from its host mount.
// Never search by recency or use a hook-supplied absolute path on the host.
type sessionReader struct {
	Reader
	id, cwd, relative string
}

func bindSession(events []byte, nativeHome, workdir string) (sessionReader, error) {
	var r sessionReader
	dec := json.NewDecoder(bytes.NewReader(events))
	for {
		var event struct {
			ID   string `json:"session_id"`
			Path string `json:"transcript_path"`
			Cwd  string
		}
		err := dec.Decode(&event)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return sessionReader{}, errors.New("invalid codex session event")
		}
		if event.Path == "" {
			continue // Background sessions without transcripts.
		}
		if r.id != "" || !threadID.MatchString(event.ID) || !filepath.IsAbs(workdir) || event.Cwd != workdir {
			return sessionReader{}, errors.New("ambiguous or mismatched codex session")
		}
		rel, err := filepath.Rel(nativeHome, event.Path)
		if err != nil || !filepath.IsAbs(nativeHome) || filepath.Clean(event.Path) != event.Path ||
			!filepath.IsLocal(rel) || !strings.HasPrefix(rel, "sessions"+string(filepath.Separator)) ||
			!strings.HasPrefix(filepath.Base(rel), "rollout-") || !strings.HasSuffix(rel, "-"+event.ID+".jsonl") {
			return sessionReader{}, errors.New("invalid codex session path")
		}
		r = sessionReader{id: event.ID, cwd: workdir, relative: rel}
	}
	if r.id == "" {
		return sessionReader{}, os.ErrNotExist
	}
	return r, nil
}

func (r sessionReader) LocateTranscript(home string) (string, error) {
	path := filepath.Join(home, r.relative)
	if real, ok := workfile.Real(path); !ok || real != path || !workfile.Within(home, path, nil) {
		return "", errors.New("unsafe codex session path")
	}
	cwd, err := primaryWorkdir(path)
	if err != nil {
		return "", err
	}
	if cwd == "" || cwd != r.cwd {
		return "", errors.New("codex session workdir mismatch")
	}
	return path, nil
}

// launchReader exists before the first prompt. Only the launch's event
// file is mounted into the pane. Its parent stays in private node state.
// A later event or a replacement file must never redirect a live follower.
type launchReader struct {
	Reader
	events, nativeHome, cwd string
	newLaunch               bool
	mu                      sync.Mutex
	file                    os.FileInfo
	home                    string
	session                 sessionReader
}

func (r *launchReader) LocateTranscript(home string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, err := openSetting(r.events)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || info.Mode().Perm()&0077 != 0 || (r.file != nil && !os.SameFile(r.file, info)) {
		return "", errors.New("invalid codex launch event file")
	}
	r.file = info
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return "", errors.New("cannot read codex launch events within limit")
	}
	session, err := bindSession(data, r.nativeHome, r.cwd)
	if err != nil {
		return "", err
	}
	if r.session.id != "" && (home != r.home || session.relative != r.session.relative) {
		return "", errors.New("codex launch changed session")
	}
	path, err := session.LocateTranscript(home)
	if err != nil {
		return "", err
	}
	if r.session.id == "" {
		if err := session.claim(r.events+".claim", home, r.newLaunch); err != nil {
			return "", err
		}
		r.home, r.session = home, session
	}
	return path, nil
}

// Keep the first verified selection beside the mount source. Reopening
// a launch for replay cannot select a different thread from the same cwd.
// A partial claim after a crash fails closed.
func (r sessionReader) claim(path, home string, create bool) error {
	sum := sha256.Sum256([]byte(home + "\x00" + r.cwd + "\x00" + r.relative))
	if create {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			_, err = f.Write(sum[:])
			return errors.Join(err, f.Sync(), f.Close())
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	prior, err := readSetting(path)
	if err != nil || !bytes.Equal(prior, sum[:]) {
		return errors.New("codex launch no longer matches the recorded session")
	}
	return nil
}
