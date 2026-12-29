package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// agentTagger changes the tags an agent carries while it runs, from the
// operator's surface alone (ADR-0068 point 7). A configured agent's file is
// rewritten, so a restart neither undoes a removal nor drops an addition; a
// temporary agent has no file and does not outlive the node, so its record
// here is all there is. Either way what the agent carries is read afresh at
// each call, so the change applies from its next one.
type agentTagger struct {
	reg     *registry.Registry
	drivers backend.Table
	// profiles rewrites a configured agent's file; nil where the node has no
	// agents directory.
	profiles *profileFiles
	// pause pauses the runs that need a tag the agent no longer carries.
	pause func(ctx context.Context, agent string, lost []string)
	// changed tells the MCP sessions that what an agent reaches changed; nil
	// tells no one.
	changed func(context.Context)
	// skills delivers the agent's skills again, for its new tags (ADR-0070
	// point 6); nil delivers none.
	skills func(ctx context.Context, agent string)
	// retag keeps a temporary agent's new tags in its record before they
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
}

func (a agentTagger) ChangeAgentTags(ctx context.Context, name string, c local.TagChangeJSON) (local.AgentTagsJSON, error) {
	tags, mounts, err := a.changeTags(ctx, name, c)
	return local.AgentTagsJSON{Tags: tags, Mounts: mounts}, err
}

func (a agentTagger) changeTags(ctx context.Context, name string, c local.TagChangeJSON) ([]string, []string, error) {
	for _, t := range append(slices.Clone(c.Add), c.Remove...) {
		if err := config.CheckTagName(t); err != nil {
			return nil, nil, translated{local.ErrBadRequest, err}
		}
		if slices.Contains(c.Add, t) && slices.Contains(c.Remove, t) {
			return nil, nil, translated{local.ErrBadRequest, fmt.Errorf("tag %q is both added and removed", t)}
		}
	}
	p, _, ok := a.reg.Lookup(name)
	if !ok {
		return nil, nil, translated{local.ErrNotFound, fmt.Errorf("no agent %q", name)}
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
			return nil, nil, translated{local.ErrBadRequest, fmt.Errorf("agent %q: %w", name, err)}
		}
	}
	var after []string
	if _, temp := a.reg.TempOf(name); temp {
		after = changedTags(p.Tags, c)
		if a.retag != nil {
			if err := a.retag(name, after); err != nil {
				return nil, nil, err
			}
		}
	} else {
		if a.profiles == nil {
			return nil, nil, translated{local.ErrBadRequest, errors.New("this node has no agents directory to write the change to")}
		}
		np, err := a.profiles.ChangeTags(name, c.Add, c.Remove)
		if err != nil {
			if errors.Is(err, local.ErrNotFound) {
				return nil, nil, translated{local.ErrNotFound, err}
			}
			return nil, nil, translated{local.ErrBadRequest, err}
		}
		after = np.Tags
	}
	before, err := a.reg.SetTags(name, after)
	if err != nil {
		return nil, nil, translated{local.ErrNotFound, err}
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
func changedTags(tags []string, c local.TagChangeJSON) []string {
	out := slices.DeleteFunc(slices.Clone(tags), func(t string) bool { return slices.Contains(c.Remove, t) })
	for _, t := range c.Add {
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}
