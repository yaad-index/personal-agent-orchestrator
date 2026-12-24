package config

import (
	"errors"
	"fmt"

	"go.yaml.in/yaml/v3"
)

// agentKeys are the top-level keys of an old profile that are the agent's own
// (ADR-0065 point 5); transcript.path is too, beneath transcript. An old
// profile's account becomes its template's default account.
var agentKeys = map[string]bool{
	"name": true, "tags": true, "workdir": true, "user": true,
	"log_channel": true, "message_prefix": true, "levels": true, "budget": true,
}

// splitFixture splits an old profile, which held both how to run a backend and
// who the agent is, into a template and an agent that names it, losing
// nothing: each key, with its comments, goes to the one file it belongs in.
// The template is named after the agent; templates that turn out alike can be
// merged by hand afterwards.
func splitFixture(b []byte) (name string, template, agent []byte, err error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return "", nil, nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return "", nil, nil, errors.New("not a profile: a mapping of settings")
	}
	m := doc.Content[0]
	tmpl := &yaml.Node{Kind: yaml.MappingNode, HeadComment: m.HeadComment, FootComment: m.FootComment}
	ag := &yaml.Node{Kind: yaml.MappingNode}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		switch {
		case k.Value == "name":
			name = v.Value
			ag.Content = append(ag.Content, k, v)
		case k.Value == "transcript" && v.Kind == yaml.MappingNode:
			tt := &yaml.Node{Kind: yaml.MappingNode}
			at := &yaml.Node{Kind: yaml.MappingNode}
			for j := 0; j+1 < len(v.Content); j += 2 {
				if v.Content[j].Value == "path" {
					at.Content = append(at.Content, v.Content[j], v.Content[j+1])
				} else {
					tt.Content = append(tt.Content, v.Content[j], v.Content[j+1])
				}
			}
			if len(tt.Content) > 0 {
				tmpl.Content = append(tmpl.Content, k, tt)
			}
			if len(at.Content) > 0 {
				ag.Content = append(ag.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "transcript"}, at)
			}
		case agentKeys[k.Value]:
			ag.Content = append(ag.Content, k, v)
		default:
			tmpl.Content = append(tmpl.Content, k, v)
		}
	}
	if !namePattern.MatchString(name) {
		return "", nil, nil, fmt.Errorf("no agent name to split by: name %q", name)
	}
	// the agent names its template right after its own name
	ref := []*yaml.Node{{Kind: yaml.ScalarNode, Value: "profile"}, {Kind: yaml.ScalarNode, Value: name}}
	ag.Content = append(append(append([]*yaml.Node{}, ag.Content[:2]...), ref...), ag.Content[2:]...)
	if template, err = encode(tmpl); err != nil {
		return "", nil, nil, err
	}
	if agent, err = encode(ag); err != nil {
		return "", nil, nil, err
	}
	return name, template, agent, nil
}
