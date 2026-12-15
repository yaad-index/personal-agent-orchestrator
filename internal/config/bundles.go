package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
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
	// server's tool as "<server>__<tool>", or the exec tool, which listed here
	// reaches no host (ADR-0074 point 7).
	Tools []string `yaml:"tools"`
	// Exec is the tag's command scope (ADR-0074 point 2): the hosts carrying
	// the tag reaches with the exec tool, and the commands it may run there.
	// A tag with one carries the exec tool.
	Exec *action.Scope `yaml:"exec"`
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
	// Mode is the permission mode the tag carries (ADR-0094 point 1): an
	// agent carrying it runs in the most restrictive of the modes its file and
	// its tags set (point 5). Empty carries none.
	Mode core.Mode `yaml:"mode"`
	// SSH are the hosts a confined agent carrying the tag reaches over its
	// own ssh, unasked, each address[:port], 22 by default (ADR-0104 point
	// 5). It is apart from Exec's hosts: an exec tag does not widen to a
	// shell.
	SSH []string `yaml:"ssh"`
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
	if len(o.ExecTags()) > 0 {
		known[action.ExecTool] = true
	}
	for _, name := range slices.Sorted(maps.Keys(o.Tags)) {
		b := o.Tags[name]
		at := fmt.Sprintf("tags.%s", name)
		if !namePattern.MatchString(name) {
			return fmt.Errorf("%s: a tag must be lowercase letters, digits, '-' or '_'", at)
		}
		if err := core.CheckMode(b.Mode); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		carried, listed := map[string]bool{}, map[string]bool{}
		if b.Exec != nil {
			if err := checkExecScope(*b.Exec, o.Hosts); err != nil {
				return fmt.Errorf("%s.exec: %w", at, err)
			}
			carried[action.ExecTool] = true
		}
		for _, t := range b.Tools {
			switch {
			case action.LegacyExec(t):
				return fmt.Errorf("%s: tool %q was removed for the one %s tool (ADR-0074 point 5): list %s, and give a tag an exec block naming its hosts", at, t, action.ExecTool, action.ExecTool)
			case t == action.ExecTool && !known[t]:
				return fmt.Errorf("%s: tool %q reaches no host: no tag has an exec block naming one", at, t)
			case !known[t]:
				return fmt.Errorf("%s: tool %q is no tool this node offers (an upstream server's \"<server>__<tool>\", or %s)", at, t, action.ExecTool)
			}
			if listed[t] {
				return fmt.Errorf("%s: tool %q is listed twice", at, t)
			}
			listed[t], carried[t] = true, true
		}
		for i, h := range b.SSH {
			if _, err := egress.CheckSSHHost(h); err != nil {
				return fmt.Errorf("%s.ssh[%d]: %w", at, i, err)
			}
			if o.SSH == nil {
				return fmt.Errorf("%s.ssh: the node has no ssh key to connect with (ssh.key)", at)
			}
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

// SSHHosts are the ssh hosts the tags name, each address:port, sorted and
// each once (ADR-0104 point 5).
func (o Orchestrator) SSHHosts(tags []string) []string {
	var out []string
	for _, t := range tags {
		for _, h := range o.Tags[t].SSH {
			if hp, err := egress.CheckSSHHost(h); err == nil && !slices.Contains(out, hp) {
				out = append(out, hp)
			}
		}
	}
	sort.Strings(out)
	return out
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
