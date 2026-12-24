package egress

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// MemoryLoss restarts the session of an agent that lost the tag giving it its
// memory folder (ADR-0116 point 5): the folder is no longer mounted into it
// (ADR-0112 point 6), so memory the running session goes on writing would be
// lost; its next session's memory follows the tags it carries now.
type MemoryLoss struct {
	Registry *registry.Registry
	// Pause pauses the run a one-off is working, for why, reporting whether
	// there was one.
	Pause func(ctx context.Context, agent, why string) bool
	// Restart starts a running agent's session again.
	Restart func(ctx context.Context, agent string) error
	// Tell tells the operators.
	Tell func(text string)
}

func (m MemoryLoss) Lost(ctx context.Context, agent string) {
	why := fmt.Sprintf("its agent %s no longer carries the tag that gave it its memory folder", agent)
	if v, temp := m.Registry.TempOf(agent); temp && v.Info.OneOff {
		// A one-off's session is its task's run, and a new one would not hold
		// its brief: the run is paused, as a lost task tag pauses one, and the
		// one-off removed.
		m.Pause(ctx, agent, why)
		return
	}
	if err := m.Restart(ctx, agent); err != nil {
		slog.Error("memory folder: an agent that lost its memory folder could not be restarted", "agent", agent, "error", err)
		m.Tell(fmt.Sprintf("Agent %q lost the tag that gave it its memory folder, and its session could not be restarted (%v): what it remembers now is not kept.", agent, err))
		return
	}
	slog.Info("memory folder: an agent that lost its memory folder was restarted", "agent", agent)
}

// MemoryLaunch pairs the in-session path with the folder that supplies it.
// A different volume can occupy the same mount point on the next launch.
func MemoryLaunch(l *backend.Launch, p core.Profile, ms []config.Mount, memory string) error {
	if memory == "" {
		return nil
	}
	for _, m := range ms {
		rel, err := filepath.Rel(m.At, memory)
		if err == nil && m.Write && filepath.IsLocal(rel) {
			l.Memory = filepath.Join(p.Workdir, memory)
			l.MemorySource = filepath.Join(m.Folder, rel)
			return nil
		}
	}
	return fmt.Errorf("memory folder %q has no writable mount", memory)
}
