package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// The groups a tag's older rules become (ADR-0114 point 6), and what each
// says on the question until the operator says better. Both are red: a deny
// is asked now rather than refused, and an ask stays asked in every mode.
const (
	deniedGroup = "denied"
	askedGroup  = "asked"

	deniedText = "This tag refused it outright until danger groups replaced its rules; now it is asked each time. Say here what allowing it does."
	askedText  = "This tag asked about it each time before danger groups replaced its rules, and still does. Say here what allowing it does."
)

// seededText is the description a red group the operator wrote without one is
// given, naming it.
func seededText(name string) string {
	return "Marked dangerous by the operator, as " + name + ". Say here what allowing it does."
}

// ConvertGroups converts the orchestrator config b to danger groups (ADR-0114),
// keeping comments: each tag's deny and ask rules become its red groups
// "denied" and "asked", a rule matching some calls a match on them, and each
// red group that names something and says nothing of it is given a
// description, a shipped group's own text where it has the shipped group's
// name. changed is false for a config that needs neither.
func ConvertGroups(b []byte) (out []byte, changed bool, err error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, false, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, false, errors.New("not an orchestrator config: a mapping of settings")
	}
	top := doc.Content[0]
	if tags := mapValue(top, "tags"); tags != nil && tags.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(tags.Content); i += 2 {
			name, tag := tags.Content[i].Value, tags.Content[i+1]
			if tag.Kind != yaml.MappingNode {
				continue
			}
			c, err := convertTagRules(tag)
			if err != nil {
				return nil, false, fmt.Errorf("tags.%s: %w", name, err)
			}
			changed = changed || c
			changed = describeRed(mapValue(tag, "groups")) || changed
		}
	}
	if g := mapValue(top, "gate"); g != nil && g.Kind == yaml.MappingNode {
		changed = describeRed(mapValue(g, "groups")) || changed
	}
	if !changed {
		return b, false, nil
	}
	if out, err = encode(top); err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// convertTagRules moves a tag's policy into its groups.
func convertTagRules(tag *yaml.Node) (bool, error) {
	at := -1
	for i := 0; i+1 < len(tag.Content); i += 2 {
		if tag.Content[i].Value == "policy" {
			at = i
		}
	}
	if at < 0 {
		return false, nil
	}
	policy := tag.Content[at+1]
	var rules []BundleRule
	if err := policy.Decode(&rules); err != nil {
		return false, fmt.Errorf("policy: %w", err)
	}
	groups := mapValue(tag, "groups")
	if groups == nil {
		groups = &yaml.Node{Kind: yaml.MappingNode}
		tag.Content = append(tag.Content, scalar("groups"), groups)
	}
	var denied, asked []BundleRule
	for i, r := range rules {
		switch r.Effect {
		case gate.EffectDeny:
			denied = append(denied, r)
		case gate.EffectAsk:
			asked = append(asked, r)
		default:
			return false, fmt.Errorf("policy[%d]: effect %q is neither deny nor ask", i, r.Effect)
		}
	}
	for _, g := range []struct {
		name, text string
		rules      []BundleRule
	}{{deniedGroup, deniedText, denied}, {askedGroup, askedText, asked}} {
		if len(g.rules) == 0 {
			continue
		}
		if mapValue(groups, g.name) != nil {
			return false, fmt.Errorf("groups.%s is already defined; move its policy rules into groups by hand", g.name)
		}
		groups.Content = append(groups.Content, scalar(g.name), ruleGroup(g.text, g.rules))
	}
	tag.Content = append(tag.Content[:at], tag.Content[at+2:]...)
	return true, nil
}

// ruleGroup is a red group naming what rules named: a tool every call of
// which a rule named, and the calls a rule's match named.
func ruleGroup(text string, rules []BundleRule) *yaml.Node {
	tools := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
	matches := &yaml.Node{Kind: yaml.SequenceNode}
	for _, r := range rules {
		if r.Match == "" {
			tools.Content = append(tools.Content, scalar(r.Tool))
			continue
		}
		matches.Content = append(matches.Content, &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle,
			Content: []*yaml.Node{scalar("tool"), scalar(r.Tool), scalar("match"), quoted(r.Match)}})
	}
	g := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{scalar("level"), scalar("red"), scalar("description"), quoted(text)}}
	if len(tools.Content) > 0 {
		g.Content = append(g.Content, scalar("tools"), tools)
	}
	if len(matches.Content) > 0 {
		g.Content = append(g.Content, scalar("matches"), matches)
	}
	return g
}

// describeRed gives each red group in groups that names something and has no
// description one, and reports whether it gave any.
func describeRed(groups *yaml.Node) bool {
	if groups == nil || groups.Kind != yaml.MappingNode {
		return false
	}
	shipped := map[string]string{}
	for _, s := range gate.ShippedGroups() {
		shipped[s.Name] = s.Description
	}
	changed := false
	for i := 0; i+1 < len(groups.Content); i += 2 {
		name, g := groups.Content[i].Value, groups.Content[i+1]
		var d DangerGroup
		if g.Kind != yaml.MappingNode || g.Decode(&d) != nil {
			continue // load says what is wrong with it
		}
		if d.Level != "red" || !d.names() || strings.TrimSpace(d.Description) != "" {
			continue
		}
		text := shipped[name]
		if text == "" {
			text = seededText(name)
		}
		if at := mapKey(g, "description"); at >= 0 {
			g.Content[at+1] = quoted(text)
		} else {
			g.Content = append(g.Content, scalar("description"), quoted(text))
		}
		changed = true
	}
	return changed
}

func mapKey(m *yaml.Node, key string) int {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func mapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	if i := mapKey(m, key); i >= 0 {
		return m.Content[i+1]
	}
	return nil
}

func scalar(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Value: v} }

func quoted(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Value: v, Style: yaml.DoubleQuotedStyle}
}

// migrateGroups converts the orchestrator config at path in place, keeping the
// original beside it with the suffix .pre-0114.
func migrateGroups(path string) ([]Migration, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	nb, changed, err := ConvertGroups(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if !changed {
		return nil, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	kept, err := keepOriginalAs(path, ".pre-0114", b, info.Mode().Perm())
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, nb, info.Mode().Perm()); err != nil {
		return nil, err
	}
	return []Migration{{Config: path, Kept: kept, Groups: true}}, nil
}
