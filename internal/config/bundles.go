package config

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"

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
	// Mounts are the folders a confined agent carrying the tag sees, each at
	// its own path, in the mode the tag gives (ADR-0112). Every confined
	// agent that carries no tag naming a folder sees it empty.
	Mounts []TagMount `yaml:"mounts"`
}

// TagMount is a folder a tag mounts into the agents that carry it.
type TagMount struct {
	// Folder is the folder's absolute path. It is not under the config
	// file's directory, which is one of pao's own places.
	Folder string `yaml:"folder"`
	// Mode is MountReadOnly or MountReadWrite.
	Mode string `yaml:"mode"`
	// Concurrent lets more than one agent hold a read-write folder at once.
	// By default one agent holds it read-write at a time (ADR-0112 point 3).
	Concurrent bool `yaml:"concurrent"`
}

// The modes a tag mounts a folder in.
const (
	MountReadOnly  = "ro"
	MountReadWrite = "rw"
)

// Mount is one folder an agent sees, from the union of its tags' mounts.
type Mount struct {
	Folder string
	// Write says it is mounted read-write: a tag the agent carries gives it so.
	Write bool
	// Concurrent says another agent may hold it read-write at the same time.
	Concurrent bool
	// Tags are the agent's tags that name the folder, sorted.
	Tags []string
}

// Mounts are the folders the tags give an agent carrying them, sorted by
// folder: each folder once, read-write if any of the tags mounts it so
// (ADR-0112 point 2), concurrent only if every tag that mounts it read-write
// allows that.
func (o Orchestrator) Mounts(tags []string) []Mount {
	by := map[string]*Mount{}
	strict := map[string]bool{}
	for _, t := range slices.Sorted(slices.Values(tags)) {
		for _, m := range o.Tags[t].Mounts {
			got := by[m.Folder]
			if got == nil {
				got = &Mount{Folder: m.Folder}
				by[m.Folder] = got
			}
			if !slices.Contains(got.Tags, t) {
				got.Tags = append(got.Tags, t)
			}
			if m.Mode == MountReadWrite {
				got.Write = true
				if !m.Concurrent {
					strict[m.Folder] = true
				}
			}
		}
	}
	out := make([]Mount, 0, len(by))
	for _, f := range slices.Sorted(maps.Keys(by)) {
		m := *by[f]
		m.Concurrent = m.Write && !strict[f]
		out = append(out, m)
	}
	return out
}

// MountFolders are every folder any tag mounts, sorted: each is hidden from a
// confined agent that carries no tag naming it.
func (o Orchestrator) MountFolders() []string {
	seen := map[string]bool{}
	for _, b := range o.Tags {
		for _, m := range b.Mounts {
			seen[m.Folder] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// checkMounts checks every tag's mounts: an absolute folder, a mode, concurrent only for read-write, no folder twice in
// one tag, and no folder that holds, or is held in, one of pao's own places
// (ADR-0112 point 7): its state, its config, its templates and agents, and
// its secret files. A mount there would bind back into a confined agent what
// confinement hides from it.
func checkMounts(path string, o *Orchestrator) error {
	own := []string{o.StateDir, filepath.Dir(path), o.ProfilesDir, o.AgentsDir}
	for _, s := range o.Secrets {
		if s.File != "" {
			own = append(own, s.File)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(o.Tags)) {
		b := o.Tags[name]
		seen := map[string]bool{}
		for i := range b.Mounts {
			m := &b.Mounts[i]
			at := fmt.Sprintf("%s: tags.%s.mounts[%d]", path, name, i)
			if !filepath.IsAbs(m.Folder) {
				return fmt.Errorf("%s: folder must be an absolute path", at)
			}
			m.Folder = filepath.Clean(m.Folder)
			switch {
			case m.Folder == "/":
				return fmt.Errorf("%s: folder may not be the root", at)
			case m.Mode != MountReadOnly && m.Mode != MountReadWrite:
				return fmt.Errorf("%s: mode must be %s or %s", at, MountReadOnly, MountReadWrite)
			case m.Concurrent && m.Mode != MountReadWrite:
				return fmt.Errorf("%s: concurrent is for a read-write folder", at)
			case seen[m.Folder]:
				return fmt.Errorf("%s: folder %s is mounted twice by the tag", at, m.Folder)
			}
			seen[m.Folder] = true
			for _, p := range own {
				if p == "" {
					continue
				}
				p = filepath.Clean(p)
				if within(m.Folder, p) || within(p, m.Folder) {
					return fmt.Errorf("%s: folder %s overlaps %s, one of pao's own places, which no agent may be given", at, m.Folder, p)
				}
			}
		}
		o.Tags[name] = b
	}
	return nil
}

// within reports whether path is dir or under it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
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
