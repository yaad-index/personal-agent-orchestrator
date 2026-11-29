package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"go.yaml.in/yaml/v3"
)

// agentKeys are the top-level keys of an old profile that are the agent's own
// (ADR-0065 point 5); transcript.path is too, beneath transcript. An old
// profile's account becomes its template's default account.
var agentKeys = map[string]bool{
	"name": true, "tags": true, "workdir": true, "user": true,
	"log_channel": true, "message_prefix": true, "levels": true, "budget": true,
}

// SplitLegacy splits an old profile, which held both how to run a backend and
// who the agent is, into a template and an agent that names it, losing
// nothing: each key, with its comments, goes to the one file it belongs in.
// The template is named after the agent; templates that turn out alike can be
// merged by hand afterwards.
func SplitLegacy(b []byte) (name string, template, agent []byte, err error) {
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

func encode(n *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Migration is what Migrate did: each old profile, the template and the agent
// it became, and where the original was kept.
type Migration struct {
	Profile, Template, Agent, Kept string
}

// Migrate converts every old profile of the configuration at path into a
// template and an agent, once (ADR-0065 point 5): the template replaces the
// profile under the same file name, the agent goes into the agents directory,
// and the original is kept beside it with the suffix .pre-0065. A profile that
// is already a template is left alone, and an agent file that already exists
// is never overwritten.
func Migrate(path string) ([]Migration, error) {
	var o Orchestrator
	if err := decodeFile(path, &o); err != nil {
		return nil, err
	}
	base := filepath.Dir(path)
	resolve := func(dir, def string) string {
		if dir == "" {
			dir = def
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(base, dir)
		}
		return dir
	}
	profiles, agents := resolve(o.ProfilesDir, ""), resolve(o.AgentsDir, "agents")
	if o.ProfilesDir == "" {
		return nil, errors.New("profiles_dir is not set")
	}
	files, err := filepath.Glob(filepath.Join(profiles, "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var out []Migration
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return out, err
		}
		if _, err := ParseTemplate(b); err == nil {
			continue // already a template
		} else if !errors.Is(err, ErrLegacyProfile) {
			return out, fmt.Errorf("%s: %w", f, err)
		}
		name, tmpl, agent, err := SplitLegacy(b)
		if err != nil {
			return out, fmt.Errorf("%s: %w", f, err)
		}
		if err := os.MkdirAll(agents, 0o755); err != nil {
			return out, err
		}
		agentFile := filepath.Join(agents, name+".yaml")
		if _, err := os.Stat(agentFile); err == nil {
			return out, fmt.Errorf("%s: agent file %s already exists; resolve it by hand", f, agentFile)
		}
		templateFile := filepath.Join(profiles, name+".yaml")
		if _, err := os.Stat(templateFile); templateFile != f && err == nil {
			return out, fmt.Errorf("%s: template file %s already exists; resolve it by hand", f, templateFile)
		}
		info, err := os.Stat(f)
		if err != nil {
			return out, err
		}
		kept := f + ".pre-0065"
		if err := os.WriteFile(kept, b, info.Mode().Perm()); err != nil {
			return out, err
		}
		if err := os.WriteFile(agentFile, agent, info.Mode().Perm()); err != nil {
			return out, err
		}
		if templateFile != f {
			if err := os.Remove(f); err != nil {
				return out, err
			}
		}
		if err := os.WriteFile(templateFile, tmpl, info.Mode().Perm()); err != nil {
			return out, err
		}
		out = append(out, Migration{Profile: f, Template: templateFile, Agent: agentFile, Kept: kept})
	}
	return out, nil
}
