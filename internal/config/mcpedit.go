package config

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
)

// KeyMCPUpstreams is the key of pao.yaml holding the proxied MCP servers. pao
// rewrites it only for a node-root agent's change to a URL upstream (ADR-0138
// point 1); every other change to it is the operator's, by hand.
const KeyMCPUpstreams = "mcp_upstreams"

// ErrOperatorUpstream is an upstream, or a change to one, that stays the
// operator's under ADR-0138 points 5 to 7.
var ErrOperatorUpstream = errors.New("stays the operator's")

// AgentMCPUpstreamChange creates, replaces or removes the URL upstream name
// under mcp_upstreams in pao.yaml, as a node-root agent asks (ADR-0138 point
// 1). text is the whole entry for a create or an edit, and empty for a remove:
// an edit replaces the entry in full, so a binding the edit does not restate is
// dropped (point 4).
//
// It refuses, before anything is judged or written, whatever ADR-0138 keeps
// the operator's, on the entry as it is and as it would be: an entry with an
// oauth credential (point 5), one marked per_agent, view or forms (point 6),
// and a command entry, so a URL entry never becomes one nor one a URL entry
// (point 7). It does not check the binding against the operator's marks, which
// needs the configuration as loaded; the caller does (Orchestrator.CheckMCPBinding).
func AgentMCPUpstreamChange(edit Edit, name, text string) Change {
	return Change{fn: func(m *model) error {
		if !namePattern.MatchString(name) || strings.Contains(name, "_") {
			return fmt.Errorf("%q is not an MCP server's name: lower-case letters, digits and '-', no underscore", name)
		}
		cur, err := upstreamsIn(m.current())
		if err != nil {
			return fmt.Errorf("pao.yaml %s: %w", KeyMCPUpstreams, err)
		}
		i := slices.IndexFunc(cur, func(u MCPUpstream) bool { return u.Name == name })
		if err := edit.check(name, i >= 0); err != nil {
			return err
		}
		if i >= 0 {
			if err := AgentMayManage(cur[i]); err != nil {
				return fmt.Errorf("MCP server %q %w: %v", name, ErrOperatorUpstream, err)
			}
		}
		var u MCPUpstream
		if err := decodeEdit(edit, text, &u); err != nil {
			return err
		}
		if edit == Remove {
			return m.rewrite(KeyMCPUpstreams, nil, name, nil, true)
		}
		if u.Name != "" && u.Name != name {
			return errors.New("the entry's name does not match")
		}
		if err := AgentMayManage(u); err != nil {
			return fmt.Errorf("the new entry for %q %w: %v", name, ErrOperatorUpstream, err)
		}
		def, err := definition(edit, text)
		if err != nil {
			return err
		}
		// The entry is written as given, its name filled in when left out, so
		// the loader sees every field the agent wrote.
		if u.Name == "" {
			def, err = withName(def, name)
			if err != nil {
				return err
			}
		}
		return m.rewrite(KeyMCPUpstreams, nil, name, def, true)
	}}
}

// AgentMayManage refuses an upstream a node-root agent may not create, edit,
// remove or replace (ADR-0138 points 5 to 7): one that is not a URL entry, one
// with an oauth credential, one marked per_agent, view or forms, and one that
// sets secret_env, which only a command entry takes.
func AgentMayManage(u MCPUpstream) error {
	switch {
	case len(u.Command) > 0:
		return errors.New("it is a command upstream, a program pao starts, which only the operator manages (ADR-0138 point 7)")
	case u.URL == "":
		return errors.New("it has no url; a node-root agent manages URL upstreams only (ADR-0138 point 7)")
	case u.OAuth != nil:
		return errors.New("it has an oauth credential, which only the operator manages (ADR-0138 point 5)")
	case u.PerAgent:
		return errors.New("it is marked per_agent, a mark only the operator sets or clears (ADR-0138 point 6)")
	case u.View:
		return errors.New("it is marked view, a mark only the operator sets or clears (ADR-0138 point 6)")
	case u.Forms != nil:
		return errors.New("it is marked forms, a mark only the operator sets or clears (ADR-0138 point 6)")
	case u.SecretEnv != "":
		return errors.New("it sets secret_env, which only a command upstream takes (ADR-0138 point 7)")
	}
	return nil
}

// upstreamsIn reads the mcp_upstreams: key of a pao.yaml as written.
func upstreamsIn(b []byte) ([]MCPUpstream, error) {
	n, err := keyIn(b, KeyMCPUpstreams)
	if err != nil || n == nil {
		return nil, err
	}
	var us []MCPUpstream
	if err := n.Decode(&us); err != nil {
		return nil, err
	}
	return us, nil
}

// withName is a definition with name: set to name.
func withName(def any, name string) (any, error) {
	var u map[string]any
	n, ok := def.(interface{ Decode(any) error })
	if !ok {
		return nil, errors.New("expected a YAML mapping")
	}
	if err := n.Decode(&u); err != nil {
		return nil, err
	}
	out := map[string]any{"name": name}
	maps.Copy(out, u)
	out["name"] = name
	return out, nil
}

// Upstream is the configured upstream name, and whether there is one.
func (o Orchestrator) Upstream(name string) (MCPUpstream, bool) {
	i := slices.IndexFunc(o.MCPUpstreams, func(u MCPUpstream) bool { return u.Name == name })
	if i < 0 {
		return MCPUpstream{}, false
	}
	return o.MCPUpstreams[i], true
}

// FollowsName lists, one line each, what in cfg is keyed on the MCP server
// name and so reaches whatever endpoint the name points to (ADR-0138 point 4):
// the access grants on its tools, the tags that carry its tools and the grants
// on those tags, the danger groups and older level settings of the gate and of
// each tag that name its tools, and each person's remembered allows on them.
// tools are the server's own tool names known to either side of the change,
// so a pattern written over the pao-side names is caught too.
func FollowsName(cfg *Config, name string, tools []string) []string {
	if cfg == nil {
		return nil
	}
	probes := []string{ToolName(name, "*")}
	for _, t := range tools {
		probes = append(probes, ToolName(name, t))
	}
	// The gate sees a proxied tool as pao.<name>__<tool>, and an agent's own
	// hook as mcp__pao__<name>__<tool>; a rule may be written over either.
	var spelled []string
	for _, p := range probes {
		spelled = append(spelled, p, "pao."+p, "mcp__pao__"+p)
	}
	keyed := func(rule string) bool {
		if r := strings.TrimSpace(rule); r != "" {
			if mentions(r, name) {
				return true
			}
			for _, p := range spelled {
				if r == p {
					return true
				}
				if ok, _ := path.Match(r, p); ok {
					return true
				}
			}
		}
		return false
	}
	var out []string
	add := func(f string, a ...any) { out = append(out, fmt.Sprintf(f, a...)) }
	o := cfg.Orchestrator
	carrying := map[string]bool{}
	for _, tag := range slices.Sorted(maps.Keys(o.Tags)) {
		b := o.Tags[tag]
		for _, t := range b.Tools {
			if keyed(t) {
				add("tag %s carries the tool %s", tag, t)
				carrying[tag] = true
			}
		}
		for _, g := range slices.Sorted(maps.Keys(b.Groups)) {
			for _, line := range groupNaming(b.Groups[g], keyed) {
				add("tag %s's danger group %s (%s) names %s", tag, g, b.Groups[g].Level, line)
			}
		}
	}
	for _, g := range cfg.Access {
		switch {
		case g.Kind == "tool" && g.Name != "" && keyed(g.Name):
			add("access grant: %s may call %s", g.Subject, g.Name)
		case g.Tag != "" && carrying[g.Tag]:
			add("access grant: %s may use what tag %s carries (%s)", g.Subject, g.Tag, g.Kind)
		}
	}
	for _, g := range slices.Sorted(maps.Keys(o.Gate.Groups)) {
		for _, line := range groupNaming(o.Gate.Groups[g], keyed) {
			add("the gate's danger group %s (%s) names %s", g, o.Gate.Groups[g].Level, line)
		}
	}
	for _, t := range o.Gate.Levels.Yellow.Tools {
		if keyed(t) {
			add("the gate's yellow level names %s", t)
		}
	}
	for _, t := range o.Gate.Levels.Red.Tools {
		if keyed(t) {
			add("the gate's red level names %s", t)
		}
	}
	for _, t := range o.Gate.AutoFloor.Tools {
		if keyed(t) {
			add("the gate's auto_floor names %s", t)
		}
	}
	for _, p := range cfg.People {
		for _, tag := range p.Tags {
			if carrying[tag] {
				add("person:%s holds tag %s", p.Name, tag)
			}
		}
		for _, r := range p.Trusted {
			if keyed(r.Tool) {
				how := string(r.Effect)
				if how == "" {
					how = "risk " + string(r.Risk)
				}
				if r.Match != "" {
					add("%s's remembered allow on %s, for input matching %q (%s)", p.Name, r.Tool, r.Match, how)
				} else {
					add("%s's remembered allow on %s (%s)", p.Name, r.Tool, how)
				}
			}
		}
	}
	return out
}

// groupNaming is what of a danger group keyed reports as naming the server.
func groupNaming(g DangerGroup, keyed func(string) bool) []string {
	var out []string
	for _, t := range g.Tools {
		if keyed(t) {
			out = append(out, t)
		}
	}
	for _, m := range g.Matches {
		if keyed(m.Tool) {
			out = append(out, fmt.Sprintf("%s for input matching %q", m.Tool, m.Match))
		}
	}
	return out
}

// mentions reports whether a tool name or pattern names the server name's
// tools literally: name__ at its start, or after '.' or '_' as in the gate's
// and a hook's spellings. A server's name holds no underscore, so another
// server whose name ends in this one's is not taken for it.
func mentions(rule, name string) bool {
	needle := name + "__"
	for i := 0; ; {
		j := strings.Index(rule[i:], needle)
		if j < 0 {
			return false
		}
		at := i + j
		if at == 0 || rule[at-1] == '.' || rule[at-1] == '_' {
			return true
		}
		i = at + 1
	}
}
