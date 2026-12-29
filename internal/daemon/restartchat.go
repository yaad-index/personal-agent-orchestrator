package daemon

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

type restartChat struct {
	held func(string) ([]config.Mount, string, bool)
	send func(context.Context, string, string) error
}

// A nil snapshot means the old session's mounts were unknown.
func (c restartChat) snapshot(name string) map[string]bool {
	if c.held == nil {
		return nil
	}
	ms, _, ok := c.held(name)
	if !ok {
		return nil
	}
	modes := make(map[string]bool, len(ms))
	for _, m := range ms {
		modes[m.At] = m.Write
	}
	return modes
}

func (c restartChat) post(ctx context.Context, name string, resumed bool, before map[string]bool) {
	if c.send == nil {
		return
	}
	line := "Agent restarted with a fresh session. Earlier conversation is not carried over."
	if resumed {
		line = "Agent restarted. The conversation continues."
	}
	if after := c.snapshot(name); before != nil && after != nil {
		var added, removed, changed []string
		for at, write := range after {
			if old, ok := before[at]; !ok {
				added = append(added, "added "+at)
			} else if old != write {
				changed = append(changed, "changed mode of "+at)
			}
		}
		for at := range before {
			if _, ok := after[at]; !ok {
				removed = append(removed, "removed "+at)
			}
		}
		slices.Sort(added)
		slices.Sort(removed)
		slices.Sort(changed)
		if changes := slices.Concat(added, removed, changed); len(changes) > 0 {
			line += " Mounts updated: " + strings.NewReplacer("\n", `\n`, "\r", `\r`).Replace(strings.Join(changes, ", ")) + "."
		}
	}
	if err := c.send(ctx, name, line); err != nil {
		slog.Warn("could not post restart in chat", "agent", name, "error", err)
	}
}
