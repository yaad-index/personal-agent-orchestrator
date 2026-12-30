package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// conferralGate lets a node start only once carrying a tag can confer its
// bundle's tools without changing who reaches what unseen (ADR-0065 point
// 14). A node that converted, or has nothing to convert, carries the marker;
// one with anything to convert or confirm stops, naming each, until the operator
// has completed the conversion with an earlier release.
func conferralGate(cfg *config.Config) error {
	marker := filepath.Join(cfg.Orchestrator.StateDir, config.ConferralMarker)
	switch _, err := os.Stat(marker); {
	case err == nil:
		return nil
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	plan, err := config.PlanConferral(cfg)
	if err != nil {
		return err
	}
	if !plan.Clean() {
		var lines []string
		for agent, tags := range plan.Convert {
			lines = append(lines, fmt.Sprintf("agent:%s holds tool-tag grants %s, which become tags on it", agent, strings.Join(tags, ", ")))
		}
		lines = append(lines, plan.Problems()...)
		if len(lines) == 0 {
			lines = append(lines, fmt.Sprintf("%d agent tool-tag grant(s) for tags the agents already carry, which the conversion removes", len(plan.Drop)))
		}
		return fmt.Errorf("an agent now reaches a tool by the tags it carries (ADR-0065), and this node has not been converted:\n  %s\ncomplete tag conversion with pao 0.22.0 before upgrading", strings.Join(lines, "\n  "))
	}
	return os.WriteFile(marker, []byte("nothing to convert\n"), 0o600)
}

// carriedTags are the tags an agent carries that confer their bundles' tools
// (ADR-0065 points 2 and 8), read afresh at each call:
//   - a one-off: while it works its task, its task's tags,
//     every one of which the task's owner held when it was started (ADR-0068
//     point 6); none before it has a task or once the task is not its;
//   - another agent: the tags it was started with, as changed since;
//   - anything else: none.
func carriedTags(reg *registry.Registry, runOf func(agent string) (task.Task, bool)) func(string) []string {
	return func(name string) []string {
		if v, ok := reg.TempOf(name); ok {
			if v.Info.OneOff {
				if _, ok := runOf(name); ok {
					return v.Profile.Tags
				}
				return nil
			}
			return v.Profile.Tags
		}
		return nil
	}
}

// egressTags distinguishes a missing run (nil) from a live agent
// carrying no tags. Only injection includes the pre-assignment window.
func egressTags(reg *registry.Registry, dispatcher func() *task.Dispatcher) func(string) []string {
	return func(name string) []string {
		v, ok := reg.TempOf(name)
		if !ok {
			return nil
		}
		if v.Info.OneOff {
			d := dispatcher()
			if d == nil || !d.EgressRun(name, v.Profile.Tags) {
				return nil
			}
		}
		if v.Profile.Tags == nil {
			return []string{}
		}
		return v.Profile.Tags
	}
}

// launchTags gives the tags an agent starts with: its profile's, a one-off's
// included before its run is recorded, as its launch comes first.
func launchTags(reg *registry.Registry) func(string) []string {
	return func(name string) []string {
		if v, ok := reg.TempOf(name); ok {
			return v.Profile.Tags
		}
		return nil
	}
}
