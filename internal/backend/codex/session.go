package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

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
