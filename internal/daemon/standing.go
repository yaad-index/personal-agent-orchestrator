package daemon

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// standingRuns is the part of the task service a standing authorization reads.
type standingRuns interface {
	RunOf(agent string) (task.Task, bool)
	Unauthorized(t task.Task) (string, bool)
}

// standing is a task's standing authorization as the gate asks it (ADR-0062):
// a call a one-off makes for an operator-owned task whose every tag is opted
// in, within the task's own scope, runs unasked.
type standing struct {
	runs standingRuns
	// pause stops a run whose owner no longer holds tag.
	pause func(ctx context.Context, id, tag string)
	// unattended are the tags opted in (point 8).
	unattended map[string]bool
	// toolTags are the tags of each of pao's proxied tools, by the action name
	// the gate judges its call under.
	toolTags map[string][]string
}

// standingLink is the task service and the dispatcher's pause, for a
// standing authorization made before either exists; until they are linked
// no run is found, so nothing is covered.
type standingLink struct {
	runs  standingRuns
	pause func(ctx context.Context, id, tag string)
}

// RunOf implements standingRuns.
func (l *standingLink) RunOf(agent string) (task.Task, bool) {
	if l.runs == nil {
		return task.Task{}, false
	}
	return l.runs.RunOf(agent)
}

// Unauthorized implements standingRuns.
func (l *standingLink) Unauthorized(t task.Task) (string, bool) {
	if l.runs == nil {
		return "", false
	}
	return l.runs.Unauthorized(t)
}

func (l *standingLink) pauseRun(ctx context.Context, id, tag string) {
	if l.pause != nil {
		l.pause(ctx, id, tag)
	}
}

// standingFor is the node's standing authorization: over every tool pao
// offers by tag, an upstream server's and the exec tool alike.
func standingFor(o config.Orchestrator, runs standingRuns, pause func(ctx context.Context, id, tag string)) *standing {
	return newStanding(runs, pause, o.UnattendedTags, offeredTools(o))
}

// offeredTools are the tools pao offers by tag: the upstream servers' and the
// exec tool.
func offeredTools(o config.Orchestrator) []upstream.Tool {
	return append(upstream.Offered(o.MCPUpstreams), execTools(o)...)
}

func newStanding(runs standingRuns, pause func(ctx context.Context, id, tag string), unattended []string, proxied []upstream.Tool) *standing {
	s := &standing{runs: runs, pause: pause, unattended: map[string]bool{}, toolTags: map[string][]string{}}
	for _, t := range unattended {
		s.unattended[t] = true
	}
	for _, t := range proxied {
		s.toolTags[mcpsrv.ProxiedAction(t.Name)] = t.Tags
	}
	return s
}

// Covers says whether agent's call to tool is made under a task's standing
// authorization.
func (s *standing) Covers(ctx context.Context, agent, tool string) (gate.Coverage, string) {
	if len(s.unattended) == 0 {
		return gate.NotCovered, ""
	}
	t, ok := s.runs.RunOf(agent)
	if !ok || (t.Grantor != "" && t.Grantor != access.Operator.String()) || t.Owner != access.Operator.String() || t.StillAsk || t.Unaccepted {
		// Only the operator's task carries standing authorization; an agent's
		// keeps the gate (point 1), as does one its owner chose to watch
		// (point 9), and one whose text or comments someone else added to
		// until the operator accepts it (ADR-0072 point 6).
		return gate.NotCovered, ""
	}
	for _, tag := range t.Tags {
		if !s.unattended[tag] {
			return gate.NotCovered, ""
		}
	}
	// Checked on every call, not by a human: a tag the owner lost stops the
	// run (point 4).
	if tag, missing := s.runs.Unauthorized(t); missing {
		s.pause(ctx, t.ID, tag)
		return gate.Refused, fmt.Sprintf("task %s is paused: its owner %s no longer holds tag %q", t.ID, t.Owner, tag)
	}
	if s.inScope(t, tool) {
		return gate.Covered, fmt.Sprintf("in the scope of task %s", t.ID)
	}
	return gate.NotCovered, ""
}

// inScope reports whether tool is one of pao's proxied tools a tag of t
// grants, or a backend tool t declares (points 2 and 3). The shell is never in
// scope, declared or not, nor implied by a declared script: a command reaches
// a host only through a command grant, which pao's exec tool runs (ADR-0063
// point 10, ADR-0064 point 1), so a shell call goes to the gate.
func (s *standing) inScope(t task.Task, tool string) bool {
	if tags, proxied := s.toolTags[tool]; proxied {
		return slices.ContainsFunc(tags, func(tag string) bool { return slices.Contains(t.Tags, tag) })
	}
	// A declared name covers a backend tool only, never one of pao's own
	// actions or another MCP server's tool.
	if strings.HasPrefix(tool, "pao.") || action.IsMCP(tool) || tool == action.ShellTool {
		return false
	}
	return slices.Contains(t.Attachments.Tools, tool)
}
