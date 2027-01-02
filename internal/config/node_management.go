package config

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// decodeEdit accepts exactly one mapping and refuses unknown fields before
// any part of a candidate is changed.
func decodeEdit(edit Edit, text string, dst any) error {
	if _, err := definition(edit, text); err != nil {
		return err
	}
	if edit == Remove {
		return nil
	}
	return decodeStrict("definition", []byte(text), dst)
}

// EditAccount replaces one entire account. Decode the original accounts
// before path resolution so unchanged credential paths stay relative.
func EditAccount(edit Edit, name, text string) Change {
	return AccountsChange(func(accounts []Account) ([]Account, error) {
		i := slices.IndexFunc(accounts, func(a Account) bool { return a.Name == name })
		if err := edit.check(name, i >= 0); err != nil {
			return nil, err
		}
		var a Account
		if err := decodeEdit(edit, text, &a); err != nil {
			return nil, err
		}
		if edit == Remove {
			return slices.Delete(accounts, i, i+1), nil
		}
		if a.Name != "" && a.Name != name {
			return nil, errors.New("account name does not match")
		}
		a.Name = name
		if i < 0 {
			return append(accounts, a), nil
		}
		accounts[i] = a
		return accounts, nil
	})
}

// EditChannel addresses a channel by its owner and local name. Neither
// ownership nor a channel's numeric identity can move in a replacement.
func EditChannel(edit Edit, ref, text string) Change {
	person, name, _ := strings.Cut(ref, "/")
	return PersonChange(person, func(p *Person) error {
		if name == "" || strings.Contains(name, "/") {
			return errors.New("use person/channel as the name")
		}
		i := slices.IndexFunc(p.Channels, func(c Channel) bool { return c.Name == name })
		if err := edit.check(ref, i >= 0); err != nil {
			return err
		}
		var c Channel
		if err := decodeEdit(edit, text, &c); err != nil {
			return err
		}
		if edit == Remove {
			p.Channels = slices.Delete(p.Channels, i, i+1)
			return nil
		}
		if (c.Owner != "" && c.Owner != person) || (c.Name != "" && c.Name != name) {
			return errors.New("channel owner or name does not match")
		}
		c.Owner, c.Name = person, name
		if i < 0 {
			p.Channels = append(p.Channels, c)
			return nil
		}
		if c.ID != p.Channels[i].ID {
			return errors.New("a channel's id cannot change")
		}
		p.Channels[i] = c
		return nil
	})
}

// EditRoutes replaces a person's routes as a unit. An empty mapping clears them.
func EditRoutes(edit Edit, name, text string) Change {
	return PersonChange(name, func(p *Person) error {
		var routes Routes
		if err := decodeEdit(edit, text, &routes); err != nil {
			return err
		}
		p.Routes = routes
		return nil
	})
}

// EditPerson patches only named settings in the person's index. Attachments
// and remembered allows are outside this tool's input.
func EditPerson(edit Edit, name, text string) Change {
	return Change{fn: func(m *model) error {
		if !personNamePattern.MatchString(name) {
			return fmt.Errorf("invalid person name %q", name)
		}
		p, exists := m.people[name]
		if edit != Create && edit != Replace {
			return errors.New("only creation and editing are supported")
		}
		if err := edit.check(name, exists); err != nil {
			return err
		}
		var fields struct {
			Operator    *bool              `yaml:"operator"`
			Handles     *map[string]string `yaml:"handles"`
			Tags        *[]string          `yaml:"tags"`
			BaseChannel *string            `yaml:"base_channel"`
			Skills      *string            `yaml:"skills"`
		}
		if err := decodeEdit(edit, text, &fields); err != nil {
			return err
		}
		if !exists {
			p = &Person{Name: name}
			m.people[name] = p
		}
		if fields.Operator != nil {
			p.Operator = *fields.Operator
		}
		if fields.Handles != nil {
			p.Handles = *fields.Handles
		}
		if fields.Tags != nil {
			p.Tags = *fields.Tags
		}
		if fields.BaseChannel != nil {
			p.BaseChannel = *fields.BaseChannel
		}
		if fields.Skills != nil {
			p.Skills = *fields.Skills
		}
		return nil
	}}
}

// EditDangerGroup sets or removes one of the node's danger groups under gate:
// groups: (ADR-0106), keeping every other group and setting of gate:. A set
// takes the group's complete mapping.
func EditDangerGroup(edit Edit, name, text string) Change {
	return Change{fn: func(m *model) error {
		groups, err := keyIn(m.current(), KeyGate)
		if err != nil {
			return err
		}
		exists := false
		if groups != nil {
			if g := mappingValue(groups, "groups"); g != nil {
				exists = mappingValue(g, name) != nil
			}
		}
		if err := edit.check(name, exists); err != nil {
			return err
		}
		var g DangerGroup
		if err := decodeEdit(edit, text, &g); err != nil {
			return err
		}
		def, err := definition(edit, text)
		if err != nil {
			return err
		}
		return DangerGroupChange(name, def).fn(m)
	}}
}

// GateSettings are the settings of gate: an agent sets with EditGateSetting.
// The danger groups are set one by one with EditDangerGroup.
var GateSettings = []string{"ask_timeout", "auto_allow", "auto_floor", "exec", "levels"}

// EditGateSetting sets one setting of gate: to the YAML value text, of any
// shape the setting takes, or removes it, back to its default, when edit is
// Remove.
func EditGateSetting(edit Edit, key, text string) Change {
	return Change{fn: func(m *model) error {
		if !slices.Contains(GateSettings, key) {
			return fmt.Errorf("gate setting %q: one of %s (a danger group is set with set_danger_group)", key, strings.Join(GateSettings, ", "))
		}
		if edit == Remove {
			if text != "" {
				return errors.New("remove takes no value")
			}
			return GateSettingChange(key, nil).fn(m)
		}
		if edit != Set {
			return fmt.Errorf("unknown edit %q", edit)
		}
		v, err := valueNode(text)
		if err != nil {
			return err
		}
		return GateSettingChange(key, v).fn(m)
	}}
}

// valueNode is the one YAML value text holds, of any shape.
func valueNode(text string) (*yaml.Node, error) {
	dec := yaml.NewDecoder(strings.NewReader(text))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil || len(doc.Content) != 1 {
		return nil, errors.New("expected one YAML value")
	}
	if err := dec.Decode(&yaml.Node{}); err != io.EOF {
		return nil, errors.New("expected one YAML document")
	}
	return doc.Content[0], nil
}

// mappingValue is the value of key in mapping n, nil when n is not a mapping
// or has no such key.
func mappingValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// Keys of pao.yaml that no node tool rewrites (ADR-0137 point 8): a wrong
// hosts: or listen: can cut the node off, agents_dir is withdrawn, and the
// bindable marks are the operator's alone (ADR-0138 point 3).
const (
	KeyHosts       = "hosts"
	KeyListen      = "listen"
	KeyAgentsDir   = "agents_dir"
	KeyMCPBindable = "mcp_bindable"
)

// OperatorKeys are the keys of pao.yaml that stay the operator's alone.
var OperatorKeys = []string{KeyAgentsDir, KeyHosts, KeyListen, KeyMCPBindable}

// SettingKeys are the keys of pao.yaml that have no editor of their own and
// that a node tool sets whole (ADR-0137 point 8): every key of the node's
// configuration but OperatorKeys and the keys with an editor of their own
// (accounts:, tags:, gate:, secrets:, mcp_upstreams:). Sorted.
var SettingKeys = settingKeys()

func settingKeys() []string {
	edited := []string{KeyAccounts, KeyGate, KeyMCPUpstreams, KeySecrets, KeyTags}
	t := reflect.TypeFor[Orchestrator]()
	var out []string
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if !f.IsExported() || name == "" || name == "-" || slices.Contains(edited, name) || slices.Contains(OperatorKeys, name) {
			continue
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// rootSettings are the SettingKeys whose change is a node-root change
// (ADR-0137 points 1 and 8), each with why: a key that holds or names a
// credential, a path pao trusts or reads instructions from, the node's network
// fence or identity, or what runs or is allowed without the gate.
var rootSettings = map[string]string{
	"bindings":         "it changes who follows the node's agents",
	"channels":         "it changes the node's channels",
	"egress_lan":       "it changes the addresses agents are fenced from",
	"logs":             "it changes where and how long the node keeps its logs",
	"managed":          "it changes the file pao manages beside pao.yaml",
	"metrics":          "it changes the file the metrics token is read from",
	"node":             "it changes the node's name",
	"owner":            "it changes who owns the node",
	"profile_defaults": "it changes what every profile carries",
	"profiles_dir":     "it changes where profiles are read from",
	"providers":        "it changes the platform connections and their credentials",
	"self_update":      "it changes how the node updates its own build",
	"skills":           "it changes the skills every agent loads",
	"speech":           "it changes where voice is sent and with what credential",
	"ssh":              "it changes the node's ssh keys and host keys",
	"state_dir":        "it changes where pao keeps its state",
	"tmux_socket":      "it changes the tmux server agents run in",
	"token_env":        "it changes the variable the local channel's token is read from",
	"ui":               "it changes operator session lifetime or cookie security",
	"unattended_tags":  "it changes which tasks run without the gate asking",
}

// EditNodeSetting sets one key of pao.yaml that has no editor of its own to
// the YAML value text, whole, or removes it, back to its default, when edit
// is Remove. Only SettingKeys are set here.
func EditNodeSetting(edit Edit, key, text string) Change {
	return Change{fn: func(m *model) error {
		if !slices.Contains(SettingKeys, key) {
			switch {
			case slices.Contains(OperatorKeys, key):
				return fmt.Errorf("pao.yaml %s: is the operator's alone", key)
			case slices.Contains(RewrittenKeys, key):
				return fmt.Errorf("pao.yaml %s: has its own tools", key)
			}
			return fmt.Errorf("pao.yaml has no setting %q", key)
		}
		var val *yaml.Node
		switch edit {
		case Remove:
			if text != "" {
				return errors.New("remove takes no value")
			}
		case Set:
			v, err := valueNode(text)
			if err != nil {
				return err
			}
			val = v
		default:
			return fmt.Errorf("unknown edit %q", edit)
		}
		b, err := withKey(m.current(), key, val)
		if err != nil {
			return err
		}
		ks, err := changedKeys(m.paoBefore, b)
		if err != nil {
			return err
		}
		if len(ks) == 0 {
			m.pao = nil
			return nil
		}
		m.pao = b
		return nil
	}}
}
