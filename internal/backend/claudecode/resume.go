package claudecode

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
)

var sessionUUID = regexp.MustCompile("^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$")

// ResumeSession verifies the live file against a conversation record. Metadata
// preceding the first message need not carry a session ID.
func (Adapter) ResumeSession(p core.Profile, l backend.Launch) (string, error) {
	path, err := mirror.Locate(p.Transcript.Path)
	if err != nil {
		return "", err
	}
	id := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	if !sessionUUID.MatchString(id) || path != filepath.Join(TranscriptDir(l.Home, p), id+".jsonl") {
		return "", errors.New("invalid session transcript path")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("missing regular transcript")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, 4<<20)
	for scan.Scan() {
		var record struct {
			SessionID string
			Cwd       string
			Type      string
		}
		if json.Unmarshal(scan.Bytes(), &record) != nil || record.Type != "user" && record.Type != "assistant" {
			continue
		}
		if record.SessionID != id || record.Cwd != "" && record.Cwd != p.Workdir {
			return "", errors.New("session transcript mismatch")
		}
		return id, nil
	}
	if err := scan.Err(); err != nil {
		return "", err
	}
	return "", errors.New("no recorded conversation")
}
