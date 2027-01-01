package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// agentTagger changes the tags an agent carries while it runs, from the
// operator's surface alone (ADR-0068 point 7). The agent's record is
// rewritten, so a restart neither undoes a removal nor drops an addition (ADR-0093).
// What the agent carries is read afresh at each call, so the change applies
// from its next one.
type agentTagger struct {
	policy  access.TagPolicy
	reg     *registry.Registry
	drivers backend.Table
	// pause pauses the runs that need a tag the agent no longer carries.
	pause func(ctx context.Context, agent string, lost []string)
	// changed tells the MCP sessions that what an agent reaches changed; nil
	// tells no one.
	changed func(context.Context)
	// skills delivers the agent's skills again, for its new tags (ADR-0070
	// point 6); nil delivers none.
	skills func(ctx context.Context, agent string)
	// retag keeps an agent's new tags in its record before they
	// apply, so a restart takes it back with them (ADR-0093); nil keeps none.
	retag func(name string, tags []string) error
	// announceMounts are the lines of the changes to a running agent's
	// mounts its tags would make at its next start, which wait for it, not
	// said before (ADR-0144); nil says none.
	announceMounts func(agent string, tags []string) []string
	// memory is the memory folder tags give an agent, refused where they give
	// more than one (ADR-0116 point 4); nil gives none.
	memory func(tags []string) (string, error)
	// remember restarts an agent whose memory folder its tags no longer give,
	// so its session does not write memory where the folder is no longer
	// mounted (ADR-0116 point 5); nil restarts none.
	remember func(ctx context.Context, agent string)
	// required refuses tags among which one requires a tag not there
	// (#613); nil refuses none.
	required func(tags []string) error
}

func (a agentTagger) ChangeAgentTags(ctx context.Context, name string, c apitypes.TagChangeJSON) (apitypes.AgentTagsJSON, error) {
	tags, mounts, err := a.changeTags(ctx, name, c)
	return apitypes.AgentTagsJSON{Tags: tags, Mounts: mounts}, err
}

func (a agentTagger) changeTags(ctx context.Context, name string, c apitypes.TagChangeJSON) ([]string, []string, error) {
	for _, t := range append(slices.Clone(c.Add), c.Remove...) {
		if err := config.CheckTagName(t); err != nil {
			return nil, nil, translated{apitypes.ErrBadRequest, err}
		}
		if slices.Contains(c.Add, t) && slices.Contains(c.Remove, t) {
			return nil, nil, translated{apitypes.ErrBadRequest, fmt.Errorf("tag %q is both added and removed", t)}
		}
	}
	p, _, ok := a.reg.Lookup(name)
	if !ok {
		return nil, nil, translated{apitypes.ErrNotFound, fmt.Errorf("no agent %q", name)}
	}
	if a.memory != nil {
		// Refused before anything is written: the tags it would carry give it
		// one memory folder at most (ADR-0116 point 4).
		candidate := p
		candidate.Tags = changedTags(p.Tags, c)
		folder, err := a.memory(candidate.Tags)
		if err == nil && folder != "" {
			err = a.drivers.CheckMemoryMount(candidate)
		}
		if err != nil {
			return nil, nil, translated{apitypes.ErrBadRequest, fmt.Errorf("agent %q: %w", name, err)}
		}
	}
	after := changedTags(p.Tags, c)
	if len(after) > 0 && p.User == "" && a.policy.AdminOnly != nil {
		return nil, nil, translated{apitypes.ErrBadRequest, fmt.Errorf("agent %q has no owner", name)}
	}
	if tag, blocked := a.policy.Restricted(p.User, after); blocked {
		return nil, nil, translated{apitypes.ErrBadRequest, fmt.Errorf("tag %q requires an admin owner", tag)}
	}
	if a.required != nil {
		// Refused before anything is written, as a spawn with these tags
		// would be (#613).
		if err := a.required(after); err != nil {
			return nil, nil, translated{apitypes.ErrBadRequest, fmt.Errorf("agent %q: %w", name, err)}
		}
	}
	if a.retag != nil {
		if err := a.retag(name, after); err != nil {
			return nil, nil, err
		}
	}
	before, err := a.reg.SetTags(name, after)
	if err != nil {
		return nil, nil, translated{apitypes.ErrNotFound, err}
	}
	if a.changed != nil {
		a.changed(ctx)
	}
	var lost []string
	for _, t := range before {
		if !slices.Contains(after, t) {
			lost = append(lost, t)
		}
	}
	// A running agent's mounts wait for its next start: what changes is
	// said, never done while it runs (ADR-0144).
	var mounts []string
	if a.announceMounts != nil {
		for _, line := range a.announceMounts(name, after) {
			slog.Info("tag mounts: a change waits for the agent's next restart", "agent", name, "change", line)
			mounts = append(mounts, line)
		}
	}
	if a.skills != nil {
		a.skills(ctx, name)
	}
	if len(lost) > 0 && a.pause != nil {
		a.pause(ctx, name, lost)
	}
	if len(lost) > 0 && a.memory != nil && a.remember != nil {
		was, _ := a.memory(before)
		now, _ := a.memory(after)
		if was != "" && was != now {
			a.remember(ctx, name)
		}
	}
	return after, mounts, nil
}

// changedTags are tags with c's removals taken out and its additions put in.
func changedTags(tags []string, c apitypes.TagChangeJSON) []string {
	out := slices.DeleteFunc(slices.Clone(tags), func(t string) bool { return slices.Contains(c.Remove, t) })
	for _, t := range c.Add {
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}
