package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

// skillDeliverer delivers an agent's skills into its working directory
// (ADR-0070 point 4): the skills its tags carry, each from its user's own
// source or else the node's (point 2). What cannot be delivered is told to
// the operator; it never keeps the agent from starting.
type skillDeliverer struct {
	o   config.Orchestrator
	ids subjectLister
	// tell tells the operator.
	tell func(ctx context.Context, text string)
}

func (d skillDeliverer) deliver(ctx context.Context, p core.Profile) {
	if p.Instructions == "" || p.Workdir == "" {
		// nowhere to list skills; such an agent carrying any was refused
		// when it was loaded
		return
	}
	names := d.o.SkillsOf(p.Tags)
	src, err := userSkills(d.ids, p.User)
	if err != nil {
		d.tell(ctx, fmt.Sprintf("agent %q: its skills were left as they were: %v", p.Name, err))
		return
	}
	var layers []skills.Index
	if len(names) > 0 {
		for _, dir := range []string{src, d.o.Skills} {
			if dir == "" {
				continue
			}
			x, err := skills.Load(dir)
			if err != nil {
				// which layer any name is in is unknown while an index does
				// not read, so nothing is changed (point 7)
				d.tell(ctx, fmt.Sprintf("agent %q: its skills were left as they were, since a source it looks in does not read: %v", p.Name, err))
				return
			}
			layers = append(layers, x)
		}
	}
	ds, missing := skills.Resolve(names, layers...)
	if len(missing) > 0 {
		d.tell(ctx, fmt.Sprintf("agent %q: its tags carry skills in no source it looks in, so they were not delivered: %s", p.Name, strings.Join(missing, ", ")))
	}
	res, err := skills.Deliver(p.Workdir, p.Instructions, ds)
	if err != nil {
		d.tell(ctx, fmt.Sprintf("agent %q: its skills could not be delivered: %v", p.Name, err))
		return
	}
	if res.Block != nil {
		d.tell(ctx, fmt.Sprintf("agent %q: its skills were copied to %s, but %s was left as it was, so they are not listed there: %v", p.Name, skills.Dir, p.Instructions, res.Block))
	}
	if res.Changed {
		slog.Info("skills delivered", "agent", p.Name, "skills", len(ds))
	}
}
