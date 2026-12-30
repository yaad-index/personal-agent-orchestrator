package daemon

import (
	"log/slog"
	"path/filepath"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	"github.com/yaad-index/personal-agent-orchestrator/internal/operational"
)

// noticeLog is the people's operational folders (ADR-0148), with the chat
// level each person set, as the channel layer's comm.NoticeLog.
type noticeLog struct {
	operational.Folders
	ids *identity.Store
}

func (n noticeLog) ChatLevel(person string) core.NoticeLevel { return n.ids.ChatLevel(person) }

// operationalFolders are the people's operational folders under the node's
// state directory, rotated by its logs settings.
func operationalFolders(o config.Orchestrator) operational.Folders {
	return operational.Folders{Root: filepath.Join(o.StateDir, "operational"), MaxSize: o.Logs.MaxSize(), Keep: o.Logs.Kept()}
}

// ensureFolders makes every known person's operational folder, so each has one
// without configuring anything (ADR-0148 point 2). One that cannot be made is
// logged, and made at the person's first notice instead.
func ensureFolders(f operational.Folders, ids *identity.Store) {
	subs, err := ids.Subjects()
	if err != nil {
		slog.Warn("could not list the people to make their operational folders", "error", err)
		return
	}
	for _, s := range subs {
		if err := f.Ensure(s.Name); err != nil {
			slog.Warn("could not make a person's operational folder", "user", s.Name, "error", err)
		}
	}
}
