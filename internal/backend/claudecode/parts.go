package claudecode

import (
	"io"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

var (
	_ backend.Transcripter    = Adapter{}
	_ backend.ContextReporter = Adapter{}
	_ backend.Hooker          = Adapter{}
	_ backend.Keeper          = Adapter{}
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
