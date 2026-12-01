package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

// A tag is a capability bundle, defined once in configuration (ADR-0065 point
// 1): the tools it carries and the deny and ask rules that ship with them. A
// tag nothing defines is an empty bundle: it carries nothing, so it confers
// nothing (fail closed), and is still a tag for tasks, grants and identity.

// Bundle is one tag's definition.
type Bundle struct {
	// Tools are the pao-side names of the tools the tag carries: an upstream
	// server's tool as "<server>__<tool>", or a command grant's exec tool.
	Tools []string `yaml:"tools"`
	// Policy are rules on the bundle's tools. Each binds its tool for every
	// caller, whichever tag gave it the tool (point 4).
	Policy []BundleRule `yaml:"policy"`
	// Skills are the names of the skills the tag carries, each looked up in
	// the skills sources of the agent carrying it (ADR-0070 point 2).
	Skills []string `yaml:"skills"`
	// TaskAdmin makes the tag a task-admin tag (ADR-0071): an agent carrying
	// it lists and reads the tasks the operator may see, and may cancel one
	// that is not over. A task may not carry it.
	TaskAdmin bool `yaml:"task_admin"`
}

// BundleRule is a deny or an ask on one of the bundle's tools. A bundle never
// allows: its tools are the capability, and a rule only narrows them.
type BundleRule struct {
	Tool string `yaml:"tool"`
	// Match is a regular expression over the call's canonical input, as a
	// rule in policy.json; empty matches every call.
	Match  string      `yaml:"match"`
	Effect gate.Effect `yaml:"effect"`
}

// ErrLegacyToolTags is a configuration that still gives an upstream tool its
// tags one tool at a time: a tool is now in the bundles that list it, and
// `pao config migrate` converts the one to the other.
var ErrLegacyToolTags = errors.New("tags are given to a tool by the bundles under tags: that list it, not on the tool (ADR-0065); run `pao config migrate <config>` to convert")

// checkBundles checks the tag registry against the tools the node offers.
func checkBundles(o Orchestrator) error {
	known := map[string]bool{}
	for _, u := range o.MCPUpstreams {
		for t := range u.Tools {
			known[ToolName(u.Name, t)] = true
		}
	}
	for g := range o.CommandGrants {
		known[action.ExecTool(g)] = true
	}
	for _, name := range slices.Sorted(maps.Keys(o.Tags)) {
		b := o.Tags[name]
		at := fmt.Sprintf("tags.%s", name)
		if !namePattern.MatchString(name) {
			return fmt.Errorf("%s: a tag must be lowercase letters, digits, '-' or '_'", at)
		}
		if _, ok := o.CommandGrants[name]; ok {
			return fmt.Errorf("%s: command grant %q is already the tag of that name, carrying its exec tool", at, name)
		}
		carried := map[string]bool{}
		for _, t := range b.Tools {
			if !known[t] {
				return fmt.Errorf("%s: tool %q is no tool this node offers (an upstream server's \"<server>__<tool>\", or a command grant's %s)", at, t, action.ExecTool("<grant>"))
			}
			if carried[t] {
				return fmt.Errorf("%s: tool %q is listed twice", at, t)
			}
			carried[t] = true
		}
		named := map[string]bool{}
		for _, s := range b.Skills {
			if !skills.ValidName(s) {
				return fmt.Errorf("%s: skill %q must be lowercase letters, digits and hyphens, at most 64", at, s)
			}
			if named[s] {
				return fmt.Errorf("%s: skill %q is listed twice", at, s)
			}
			named[s] = true
		}
		for i, r := range b.Policy {
			switch {
			case !carried[r.Tool]:
				return fmt.Errorf("%s.policy[%d]: tool %q is not one of the tag's tools", at, i, r.Tool)
			case r.Effect != gate.EffectDeny && r.Effect != gate.EffectAsk:
				return fmt.Errorf("%s.policy[%d]: effect must be deny or ask: a tag's rules only narrow what it carries", at, i)
			}
			rule := gate.Rule{Tool: r.Tool, Match: r.Match, Effect: r.Effect}
			if err := rule.Check(); err != nil {
				return fmt.Errorf("%s.policy[%d]: %w", at, i, err)
			}
		}
	}
	return nil
}

// TaskAdmin reports whether the tag's bundle marks it a task-admin tag
// (ADR-0071 point 1). A tag nothing defines is not one.
func (o Orchestrator) TaskAdmin(tag string) bool { return o.Tags[tag].TaskAdmin }

// BundlesOf are the tags whose bundles carry the tool, sorted.
func (o Orchestrator) BundlesOf(tool string) []string {
	var out []string
	for name, b := range o.Tags {
		if slices.Contains(b.Tools, tool) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// BundleRules are the tags' rules as the gate reads them, each on the tool as
// the gate names it, by toolAction. The gate counts them among its builtin
// rules, which no stored rule can stand for.
func (o Orchestrator) BundleRules(toolAction func(string) string) []gate.Rule {
	var out []gate.Rule
	for _, name := range slices.Sorted(maps.Keys(o.Tags)) {
		for _, r := range o.Tags[name].Policy {
			out = append(out, gate.Rule{Tool: toolAction(r.Tool), Match: r.Match, Effect: r.Effect})
		}
	}
	return out
}

// giveToolsTheirTags sets each upstream tool's tags to the bundles that carry
// it, so access reads a tool's tags as before.
func giveToolsTheirTags(o *Orchestrator) {
	for i, u := range o.MCPUpstreams {
		for t, conf := range u.Tools {
			conf.Tags = o.BundlesOf(ToolName(u.Name, t))
			o.MCPUpstreams[i].Tools[t] = conf
		}
	}
}
