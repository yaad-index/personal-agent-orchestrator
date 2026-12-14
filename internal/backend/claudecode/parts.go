package claudecode

import (
	"io"
	"path/filepath"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

var (
	_ backend.Transcripter    = Adapter{}
	_ backend.ContextReporter = Adapter{}
	_ backend.Hooker          = Adapter{}
	_ backend.Keeper          = Adapter{}
	_ backend.Homer           = Adapter{}
)

// TranscriptFormat implements backend.Transcripter.
func (Adapter) TranscriptFormat() string { return Format }

// TranscriptReader implements backend.Transcripter.
func (Adapter) TranscriptReader() core.TranscriptReader { return Reader{} }

// TranscriptDir implements backend.Transcripter.
func (Adapter) TranscriptDir(home, workdir string) string { return TranscriptDir(home, workdir) }

// ContextReader implements backend.ContextReporter.
func (Adapter) ContextReader() core.ContextReader { return ContextReader{} }

// ParseHook implements backend.Hooker.
func (Adapter) ParseHook(r io.Reader) (backend.HookCall, error) {
	in, err := ParseHookInput(r)
	return backend.HookCall{Tool: in.Tool, Input: in.Input}, err
}

// HookReply implements backend.Hooker.
func (Adapter) HookReply(allow bool, reason string) []byte { return HookOutput(allow, reason) }

// KeptDirs implements backend.Keeper: Claude Code keeps a working directory's
// own settings, commands and skills in .claude.
func (Adapter) KeptDirs() []string { return []string{".claude"} }

// HomeBinds implements backend.Homer. Claude Code writes its login, its
// transcripts and its state in ~/.claude and ~/.claude.json; the user's own
// settings, which can turn every hook off, are only read.
func (Adapter) HomeBinds(home string) (rw, ro []string) {
	return []string{filepath.Join(home, ".claude"), filepath.Join(home, ".claude.json")},
		[]string{filepath.Join(home, ".claude", "settings.json")}
}
