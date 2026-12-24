package claudecode

import (
	"path/filepath"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// TranscriptDir is the directory Claude Code writes the transcripts of agent
// p's sessions, started in its workdir: projects/<the workdir with every
// character that is not a letter or digit replaced by '-'> in the agent's own
// home, ConfigDir. A profile may give this directory as its
// transcript path; the live transcript is the newest .jsonl file in it. The
// contract test pins this layout.
func TranscriptDir(home string, p core.Profile) string {
	enc := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		}
		return '-'
	}, p.Workdir)
	return filepath.Join(ConfigDir(home, p), "projects", enc)
}
