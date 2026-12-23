package codex

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Only retain a digest of validated identifiers. MCP metadata is a
// correlation hint and grants no access to a task.
func turnKey(thread, turn string) string {
	if !threadID.MatchString(thread) || !threadID.MatchString(turn) {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(thread+"\n"+turn)))
}

func (Adapter) ReportTurn(meta map[string]any) string {
	fields, _ := meta["x-codex-turn-metadata"].(map[string]any)
	thread, _ := fields["thread_id"].(string)
	turn, _ := fields["turn_id"].(string)
	return turnKey(thread, turn)
}

func (Adapter) FailedTurn(p core.Profile, e core.Entry) string {
	if e.Sidechain || !e.IsError || e.Kind != core.KindOther || e.Type != "task_complete" || !threadID.MatchString(e.ID) {
		return ""
	}
	file, err := (Reader{}).LocateTranscript(p.Transcript.Path)
	if err != nil {
		return ""
	}
	// LocateTranscript verifies the UUID suffix against the primary
	// rollout header and refuses ambiguous or foreign workspaces.
	name := strings.TrimSuffix(filepath.Base(file), ".jsonl")
	if len(name) < 36 {
		return ""
	}
	return turnKey(name[len(name)-36:], e.ID)
}
