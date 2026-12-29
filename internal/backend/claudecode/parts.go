package claudecode

import (
	"io"
	"path/filepath"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

var (
	_ backend.Transcripter    = Adapter{}
	_ backend.ContextReporter = Adapter{}
	_ backend.Hooker          = Adapter{}
	_ backend.Keeper          = Adapter{}
	_ backend.Hider           = Adapter{}

	_ backend.SharedTranscripter = Adapter{}
	_ backend.InputGlypher       = Adapter{}
)

// TranscriptFormat implements backend.Transcripter.
func (Adapter) TranscriptFormat() string { return Format }

// TranscriptReader implements backend.Transcripter.
func (Adapter) TranscriptReader() core.TranscriptReader { return Reader{} }

// TranscriptDir implements backend.Transcripter.
func (Adapter) TranscriptDir(home string, p core.Profile) string { return TranscriptDir(home, p) }

// SharedTranscript implements backend.SharedTranscripter: Claude Code once
// wrote every agent's transcripts under the node user's own ~/.claude/projects,
// and now writes an agent's in its own ConfigDir.
func (Adapter) SharedTranscript(home, path string) bool {
	rel, err := filepath.Rel(filepath.Join(home, ".claude", "projects"), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// InputGlyphs implements backend.InputGlypher: Claude Code starts its idle
// input line at ❯.
func (Adapter) InputGlyphs() []string { return []string{"❯"} }

// ContextReader implements backend.ContextReporter.
func (Adapter) ContextReader() core.ContextReader { return ContextReader{} }

// ParseHook implements backend.Hooker. Claude Code's tool names and argument
// fields already match the gate's persisted vocabulary, including Bash,
// file paths, web tools and MCP calls. Preserve the input for stored rules.
func (Adapter) ParseHook(r io.Reader) (backend.HookCall, error) {
	in, err := ParseHookInput(r)
	return backend.HookCall{Tool: in.Tool, Input: in.Input}, err
}

// HookReply implements backend.Hooker.
func (Adapter) HookReply(allow bool, reason string) []byte { return HookOutput(allow, reason) }

// KeptDirs implements backend.Keeper: Claude Code keeps a working directory's
// own settings, commands and skills in .claude.
func (Adapter) KeptDirs() []string { return []string{".claude"} }

// HomeHides implements backend.Hider. Claude Code loads the user's own skills
// and commands from skills and commands in ~/.claude; a confined agent whose
// profile does not inherit skills finds both empty, whatever its setting
// sources (ADR-0117 point 2). A profile whose inherit list does not read is
// given them too: hidden is the side to err on.
func (Adapter) HomeHides(p core.Profile, home string) []string {
	if in, err := backend.Inherits(p); err == nil && in[backend.Skills] {
		return nil
	}
	dir := filepath.Join(home, ".claude")
	return []string{filepath.Join(dir, "skills"), filepath.Join(dir, "commands")}
}

// NeedsConfinement implements backend.Hider. Claude Code reads the user's own
// skills through the user setting source, which Command leaves out unless the
// profile inherits settings; then only the hidden folders keep them out
// (ADR-0117 point 3).
func (Adapter) NeedsConfinement(p core.Profile) ([]backend.Category, string) {
	in, err := backend.Inherits(p)
	if err != nil || in[backend.Skills] || !in[backend.Settings] {
		return nil, ""
	}
	return []backend.Category{backend.Skills}, "stop inheriting settings"
}
