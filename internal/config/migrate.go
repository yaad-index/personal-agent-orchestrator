package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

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
	// Recipe is set, instead of Template and Agent, for a recipe converted in
	// place.
	Recipe string
	// Config is set for the orchestrator config, its tools' tags moved into
	// the tag registry.
	Config string
	// Tags are the tags added to Agent, each from a tool-tag grant it held.
	Tags []string
	// Groups is set, with Config, for the orchestrator config converted to
	// danger groups (ADR-0114): its tags' rules, and its red groups given a
	// description.
	Groups bool
}

// Migrate converts every old profile of the configuration at path into a
// template and an agent, once (ADR-0065 point 5): the template replaces the
// profile under the same file name, the agent goes into the agents directory,
// and the original is kept beside it with the suffix .pre-0065. A profile that
// is already a template is left alone, and an agent file that already exists
// is never overwritten. Each old recipe is converted in place, its spawned
// agent's own settings moved out of its profile (point 7), the original kept
// the same way. Last, the config's per-tool tags become tags in its registry
// (point 14), the config kept beside it the same way. Then the config's tag
// rules become danger groups and its red groups are given a description
// (ADR-0114), the config kept beside it with the suffix .pre-0114.
func Migrate(path string, confer ...string) ([]Migration, error) {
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
		kept, err := keepOriginal(f, b, info.Mode().Perm())
		if err != nil {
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
	recipes := o.RecipesDir
	if recipes == "" {
		recipes = filepath.Join(resolve(o.StateDir, ""), "recipes")
	}
	rs, err := migrateRecipes(resolve(recipes, ""))
	out = append(out, rs...)
	if err != nil {
		return out, err
	}
	cs, err := migrateToolTags(path)
	out = append(out, cs...)
	if err != nil {
		return out, err
	}
	// before the conferral, which loads the config, and load refuses a tag's
	// older rules and a red group with no description
	ds, err := migrateGroups(path)
	out = append(out, ds...)
	if err != nil {
		return out, err
	}
	gs, err := convertConferral(path, confer)
	return append(out, gs...), err
}

// recipeKeys are the keys of a recipe's old inline profile that are the
// spawned agent's own, and move to the recipe's top level (ADR-0065 point 7);
// transcript.path does too.
var recipeKeys = map[string]bool{"tags": true, "levels": true, "budget": true, "message_prefix": true}

// SplitLegacyRecipe moves a spawned agent's own settings out of a recipe's
// inline profile to the recipe's top level, keeping comments. changed is false
// for a recipe that needs nothing moved. A profile setting a recipe cannot
// hold at all (a name, a workdir, a user or a log channel) is left for the
// operator to resolve.
func SplitLegacyRecipe(b []byte) (out []byte, changed bool, err error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, false, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, false, errors.New("not a recipe: a mapping of settings")
	}
	top := doc.Content[0]
	has := map[string]bool{}
	var prof *yaml.Node
	for i := 0; i+1 < len(top.Content); i += 2 {
		has[top.Content[i].Value] = true
		if top.Content[i].Value == "profile" && top.Content[i+1].Kind == yaml.MappingNode {
			prof = top.Content[i+1]
		}
	}
	if prof == nil {
		return b, false, nil
	}
	var keep, lift []*yaml.Node
	for i := 0; i+1 < len(prof.Content); i += 2 {
		k, v := prof.Content[i], prof.Content[i+1]
		switch {
		case k.Value == "name" || k.Value == "workdir" || k.Value == "user" || k.Value == "log_channel":
			return nil, false, fmt.Errorf("profile.%s has no place in a recipe; remove it by hand", k.Value)
		case recipeKeys[k.Value]:
			lift = append(lift, k, v)
		case k.Value == "transcript" && v.Kind == yaml.MappingNode:
			rest := &yaml.Node{Kind: yaml.MappingNode, Style: v.Style}
			for j := 0; j+1 < len(v.Content); j += 2 {
				if v.Content[j].Value == "path" {
					lift = append(lift, &yaml.Node{Kind: yaml.ScalarNode, Value: "transcript"}, &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{v.Content[j], v.Content[j+1]}})
				} else {
					rest.Content = append(rest.Content, v.Content[j], v.Content[j+1])
				}
			}
			if len(rest.Content) > 0 {
				keep = append(keep, k, rest)
			}
		default:
			keep = append(keep, k, v)
		}
	}
	if len(lift) == 0 {
		return b, false, nil
	}
	for i := 0; i < len(lift); i += 2 {
		if has[lift[i].Value] {
			return nil, false, fmt.Errorf("%s is set both in profile and at the top level; resolve it by hand", lift[i].Value)
		}
	}
	prof.Content = keep
	top.Content = append(top.Content, lift...)
	if out, err = encode(top); err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// RecipeFiles are the recipe files under dir, as the node loads them: *.yaml
// in it, and in each directory in it (a set pulled from git) not starting with
// '.', sorted. A directory that does not exist holds none.
func RecipeFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		switch {
		case e.IsDir() && !strings.HasPrefix(e.Name(), "."):
			sub, err := filepath.Glob(filepath.Join(dir, e.Name(), "*.yaml"))
			if err != nil {
				return nil, err
			}
			files = append(files, sub...)
		case !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml"):
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)
	return files, nil
}

// migrateRecipes converts each old recipe under dir in place, keeping the
// original beside it with the suffix .pre-0065.
func migrateRecipes(dir string) ([]Migration, error) {
	files, err := RecipeFiles(dir)
	if err != nil {
		return nil, err
	}
	var out []Migration
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return out, err
		}
		nb, changed, err := SplitLegacyRecipe(b)
		if err != nil {
			return out, fmt.Errorf("%s: %w", f, err)
		}
		if !changed {
			continue
		}
		info, err := os.Stat(f)
		if err != nil {
			return out, err
		}
		kept, err := keepOriginal(f, b, info.Mode().Perm())
		if err != nil {
			return out, err
		}
		if err := os.WriteFile(f, nb, info.Mode().Perm()); err != nil {
			return out, err
		}
		out = append(out, Migration{Profile: f, Recipe: f, Kept: kept})
	}
	return out, nil
}

// SplitToolTags moves each upstream tool's own tags into the tag registry of
// an orchestrator config: a tool tagged t becomes a tool of the bundle t
// (ADR-0065 point 14), keeping every other setting and comment. changed is
// false for a config with no per-tool tags.
func SplitToolTags(b []byte) (out []byte, changed bool, err error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, false, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, false, errors.New("not an orchestrator config: a mapping of settings")
	}
	top := doc.Content[0]
	value := func(m *yaml.Node, key string) *yaml.Node {
		for i := 0; i+1 < len(m.Content); i += 2 {
			if m.Content[i].Value == key {
				return m.Content[i+1]
			}
		}
		return nil
	}
	bundles := map[string][]string{}
	var order []string
	if ups := value(top, "mcp_upstreams"); ups != nil && ups.Kind == yaml.SequenceNode {
		for _, u := range ups.Content {
			name, tools := value(u, "name"), value(u, "tools")
			if name == nil || tools == nil || tools.Kind != yaml.MappingNode {
				continue
			}
			for i := 0; i+1 < len(tools.Content); i += 2 {
				tool, conf := tools.Content[i].Value, tools.Content[i+1]
				if conf.Kind != yaml.MappingNode {
					continue
				}
				var keep []*yaml.Node
				for j := 0; j+1 < len(conf.Content); j += 2 {
					if conf.Content[j].Value != "tags" {
						keep = append(keep, conf.Content[j], conf.Content[j+1])
						continue
					}
					for _, t := range conf.Content[j+1].Content {
						if _, seen := bundles[t.Value]; !seen {
							order = append(order, t.Value)
						}
						bundles[t.Value] = append(bundles[t.Value], ToolName(name.Value, tool))
					}
				}
				conf.Content = keep
			}
		}
	}
	if len(order) == 0 {
		return b, false, nil
	}
	reg := value(top, "tags")
	if reg == nil {
		reg = &yaml.Node{Kind: yaml.MappingNode}
		top.Content = append(top.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "tags", HeadComment: "Capability bundles: each tag's tools (ADR-0065), moved here from the tools' own tags."}, reg)
	}
	for _, name := range order {
		if value(reg, name) != nil {
			return nil, false, fmt.Errorf("tags.%s is already defined; add its tools %v to it by hand", name, bundles[name])
		}
		tools := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
		for _, t := range bundles[name] {
			tools.Content = append(tools.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: t})
		}
		reg.Content = append(reg.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: name},
			&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: "tools"}, tools}})
	}
	if out, err = encode(top); err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// migrateToolTags converts the orchestrator config at path in place, keeping
// the original beside it with the suffix .pre-0065.
func migrateToolTags(path string) ([]Migration, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	nb, changed, err := SplitToolTags(b)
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
	kept, err := keepOriginal(path, b, info.Mode().Perm())
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, nb, info.Mode().Perm()); err != nil {
		return nil, err
	}
	return []Migration{{Profile: path, Config: path, Kept: kept}}, nil
}

// keepOriginal writes b, a file's content before a conversion, beside it with
// the suffix .pre-0065, never over one already there: that is an earlier
// original, and the operator moves it aside.
func keepOriginal(path string, b []byte, perm os.FileMode) (string, error) {
	return keepOriginalAs(path, ".pre-0065", b, perm)
}

// keepOriginalAs is keepOriginal with the suffix a conversion names.
func keepOriginalAs(path, suffix string, b []byte, perm os.FileMode) (string, error) {
	kept := path + suffix
	f, err := os.OpenFile(kept, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if errors.Is(err, os.ErrExist) {
		return "", fmt.Errorf("%s: %s already exists; move it aside first", path, kept)
	}
	if err != nil {
		return "", err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return "", err
	}
	return kept, f.Close()
}
