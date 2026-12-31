package daemon

import (
	"context"
	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
	"slices"
	"sync"
)

// Compare the sources of a grant independently. Neither a profile nor
// a user needs a live agent for its tag removal to take effect.
type taskGrants struct {
	mu       sync.Mutex
	tasks    *task.Service
	triggers *trigger.Engine
	previous *config.Config
}

func (g *taskGrants) apply(ctx context.Context, revoked task.Revoked) error {
	if err := g.triggers.ReconcileOwnership(ctx, g.tasks, revoked); err != nil {
		return err
	}
	return g.tasks.ReconcileOwnership(ctx, revoked)
}

func sourceTags(c *config.Config, profile, user string) ([]string, []string) {
	var tags []string
	if c.Profiles != nil {
		p, ok := c.Profiles.Get(profile)
		if ok {
			tags = append(slices.Clone(p.Tags), profile)
		}
	}
	for _, p := range c.People {
		if p.Name == user {
			return tags, p.Tags
		}
	}
	return tags, nil
}

func (g *taskGrants) update(ctx context.Context, next *config.Config) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	previous := g.previous
	err := g.apply(ctx, func(a task.Authority, tags []string) string {
		who, err := access.ParseSubject(a.Grantor)
		if err != nil || who.Kind != access.KindAgent {
			return ""
		}
		beforeP, beforeU := sourceTags(previous, a.GrantorProfile, a.GrantorUser)
		afterP, afterU := sourceTags(next, a.GrantorProfile, a.GrantorUser)
		for _, tag := range tags {
			if slices.Contains(beforeP, tag) && !slices.Contains(afterP, tag) || slices.Contains(beforeU, tag) && !slices.Contains(afterU, tag) {
				return tag
			}
		}
		return ""
	})
	if err == nil {
		g.previous = next
	}
	return err
}
