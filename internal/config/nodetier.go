package config

import (
	"fmt"
	"maps"
	"slices"

	"go.yaml.in/yaml/v3"
)

// The values of a bundle's node: setting (ADR-0137 point 1).
const (
	// NodeAdminTag lets an agent ask to change the node's configuration, and
	// to restart and update it.
	NodeAdminTag = "admin"
	// NodeRootTag lets an agent ask for all of that and to change the node's
	// keys: secret entries, access grants, the gate's own rules and the
	// remembered allows.
	NodeRootTag = "root"
)

// NodeTier is how far a change to the node reaches, and so which of the two
// tags it needs (ADR-0137 point 1). NodeRoot is a strict superset of
// NodeAdmin.
type NodeTier int

const (
	// NodeNone needs no tag: no change at all.
	NodeNone NodeTier = iota
	// NodeAdmin is a change to the node's configuration.
	NodeAdmin
	// NodeRoot is a change to the node's keys, or to a setting point 1
	// protects.
	NodeRoot
)

func (t NodeTier) String() string {
	switch t {
	case NodeAdmin:
		return "node-admin"
	case NodeRoot:
		return "node-root"
	}
	return "none"
}

// checkNodeTags refuses a node: setting that is not one of the two.
func checkNodeTags(path string, o Orchestrator) error {
	for _, name := range slices.Sorted(maps.Keys(o.Tags)) {
		switch o.Tags[name].Node {
		case "", NodeAdminTag, NodeRootTag:
		default:
			return fmt.Errorf("%s: tags.%s.node: %q is neither %q nor %q", path, name, o.Tags[name].Node, NodeAdminTag, NodeRootTag)
		}
	}
	return nil
}

// NodeTierOf is the highest tier the tags give an agent carrying them: NodeRoot
// if one of them is a node-root tag, NodeAdmin if one is a node-admin tag,
// otherwise NodeNone. A tag nothing defines gives none.
func (o Orchestrator) NodeTierOf(tags []string) NodeTier {
	best := NodeNone
	for _, t := range tags {
		switch o.Tags[t].Node {
		case NodeRootTag:
			return NodeRoot
		case NodeAdminTag:
			best = NodeAdmin
		}
	}
	return best
}

// ChangeTier is the tier a change from before to after needs, decided by what
// it does to the configuration and never by which tool made it (ADR-0137
// point 1), with why for NodeRoot. Any change is at least NodeAdmin. It is
// NodeRoot when it changes, adds or removes:
//   - a secret entry, an access grant, the gate's settings, a proxied MCP
//     server (ADR-0138 point 1), or any person's remembered allows;
//   - a tag's danger groups, its mode, or whether it is a node-admin or
//     node-root tag;
//   - an account's credentials, login, workspace_id or login_owner;
//   - any person's operator flag, handles, tags or attachments;
//   - the base channel, a channel, a route or the skills source of
//     a person who is an operator before or after it.
func ChangeTier(before, after *Config) (NodeTier, []string) {
	var why []string
	root := func(f string, a ...any) { why = append(why, fmt.Sprintf(f, a...)) }
	if before == nil {
		before = &Config{}
	}
	if after == nil {
		after = &Config{}
	}
	bo, ao := before.Orchestrator, after.Orchestrator
	if bo.Logs.HookWindow != ao.Logs.HookWindow {
		root("it changes the log hook polling interval")
	}
	if !sameYAML(bo.Secrets, ao.Secrets) {
		root("it changes the secret entries")
	}
	if !sameYAML(bo.Gate, ao.Gate) {
		root("it changes the gate's settings")
	}
	if !sameYAML(bo.MCPUpstreams, ao.MCPUpstreams) {
		root("it changes the proxied MCP servers")
	}
	if !sameYAML(before.Access, after.Access) {
		root("it changes the access grants")
	}
	for _, name := range unionKeys(bo.Tags, ao.Tags) {
		b, a := bo.Tags[name], ao.Tags[name]
		if !sameYAML(b.Groups, a.Groups) {
			root("it changes the danger groups of tag %s", name)
		}
		if b.Mode != a.Mode {
			root("it changes the mode of tag %s", name)
		}
		if !sameYAML(b.Hooks, a.Hooks) {
			root("it changes the hooks of tag %s", name)
		}
		if b.AdminOnly != a.AdminOnly {
			root("it changes the admin-only restriction of tag %s", name)
		}
		if b.Node != a.Node {
			root("it changes whether tag %s manages the node", name)
		}
	}
	ba, aa := accountsByName(bo.Accounts), accountsByName(ao.Accounts)
	for _, name := range unionKeys(ba, aa) {
		b, a := ba[name], aa[name]
		if b.Credentials != a.Credentials || b.LoginOwner != a.LoginOwner || b.WorkspaceID != a.WorkspaceID || !sameYAML(b.Login, a.Login) {
			root("it changes the credentials, login or login owner of account %s", name)
		}
	}
	bp, ap := peopleByName(before.People), peopleByName(after.People)
	for _, name := range unionKeys(bp, ap) {
		b, a := bp[name], ap[name]
		if b.Operator != a.Operator {
			root("it changes whether %s is an operator", name)
		}
		if !sameYAML(b.Tags, a.Tags) {
			root("it changes the tags of %s", name)
		}
		if !sameYAML(b.Attachments, a.Attachments) {
			root("it changes the attachments of %s", name)
		}
		if !sameYAML(b.Trusted, a.Trusted) {
			root("it changes the remembered allows of %s", name)
		}
		if !sameYAML(b.Handles, a.Handles) {
			root("it changes the handles of %s", name)
		}
		if !b.Operator && !a.Operator {
			continue
		}
		if b.BaseChannel != a.BaseChannel || !sameYAML(b.Channels, a.Channels) {
			root("it changes the channels of %s, an operator", name)
		}
		if !sameYAML(b.Routes, a.Routes) {
			root("it changes the routes of %s, an operator", name)
		}
		if b.Skills != a.Skills {
			root("it changes the skills source of %s, an operator", name)
		}
	}
	if len(why) > 0 {
		return NodeRoot, why
	}
	return NodeAdmin, nil
}

// SetAttachmentValue returns a person and system whose attachment the change
// gives a value it did not have, and whether there is one. An agent may add or
// remove an attachment's entry, but its value is the operator's to set out of
// band (ADR-0137 point 6).
func SetAttachmentValue(before, after *Config) (person, system string, ok bool) {
	if before == nil {
		before = &Config{}
	}
	bp := peopleByName(before.People)
	for _, p := range after.People {
		for _, sys := range slices.Sorted(maps.Keys(p.Attachments)) {
			if v := p.Attachments[sys]; v != "" && v != bp[p.Name].Attachments[sys] {
				return p.Name, sys, true
			}
		}
	}
	return "", "", false
}

// sameYAML reports whether a and b write the same, so an empty map or list is
// the same as none.
func sameYAML(a, b any) bool {
	ya, errA := yaml.Marshal(a)
	yb, errB := yaml.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return string(ya) == string(yb)
}

func unionKeys[V any](a, b map[string]V) []string {
	m := map[string]bool{}
	for k := range a {
		m[k] = true
	}
	for k := range b {
		m[k] = true
	}
	return slices.Sorted(maps.Keys(m))
}

func accountsByName(as []Account) map[string]Account {
	out := map[string]Account{}
	for _, a := range as {
		out[a.Name] = a
	}
	return out
}

func peopleByName(ps []Person) map[string]Person {
	out := map[string]Person{}
	for _, p := range ps {
		out[p.Name] = p
	}
	return out
}
