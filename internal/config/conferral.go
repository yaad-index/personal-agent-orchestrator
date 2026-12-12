package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
)

// ADR-0065 point 2 makes carrying a tag confer its bundle's tools, where an
// agent reached a tool only by a grant before. Turning that on must never
// change who reaches what unseen (point 14), so a node converts once: each
// agent's tool-tag grant becomes the tag on the agent, and every tag an agent
// or recipe already carries that would now confer tools is listed and refused
// until the operator confirms or renames it. The marker file records that the
// conversion was done; carrying confers only on a node that has it.

// GrantedTools are pao's own tools an agent still reaches by a grant naming
// the tool, as the governor reaches its propose tool: no bundle carries them.
var GrantedTools = []string{"propose_command"}

// ConferralMarker is the file in the state directory that records the
// conversion (ADR-0065 point 14).
const ConferralMarker = "tags-0065"

// Conferral is what turning conferral on would change, found before anything
// is changed.
type Conferral struct {
	// Convert are the agents' tool-tag grants that become tags on them, by
	// agent: the agent keeps exactly the tools the grant gave it.
	Convert map[string][]string
	// Collisions are tags an agent or recipe carries that would newly confer a
	// bundle's tools, as "<agent-or-recipe>:<tag>".
	Collisions []string
	// Refused are grants that cannot be converted, each with why.
	Refused []string
	// Drop are the agents' tool-tag grants the conversion removes: each is a
	// tag on its agent afterwards.
	Drop []grants.Entry
}

// Clean says there is nothing to convert, confirm or resolve.
func (c Conferral) Clean() bool {
	return len(c.Drop) == 0 && len(c.Collisions) == 0 && len(c.Refused) == 0
}

// Problems are what stops a conversion, after confirmations: the refusals and
// each collision not confirmed.
func (c Conferral) Problems(confirmed map[string]bool) []string {
	out := slices.Clone(c.Refused)
	for _, col := range c.Collisions {
		if !confirmed[col] {
			out = append(out, fmt.Sprintf("%s: carrying the tag would now give the tools of its bundle, which nothing granted before; confirm it with --confer %s, or rename the tag or the bundle", col, col))
		}
	}
	return out
}

// PlanConferral finds what turning conferral on would change for cfg, given
// the grants stored in the state directory and the recipes in its recipes
// directory.
func PlanConferral(cfg *Config) (Conferral, error) {
	o := cfg.Orchestrator
	var doc grants.Document
	path := filepath.Join(o.StateDir, "grants.json")
	switch b, err := os.ReadFile(path); {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return Conferral{}, err
	default:
		if err := json.Unmarshal(b, &doc); err != nil {
			return Conferral{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	confers := func(tag string) bool { return len(o.Tags[tag].Tools) > 0 || o.Tags[tag].Exec != nil }
	agents := map[string][]string{}
	for _, p := range cfg.Profiles {
		agents[p.Name] = p.Tags
	}
	c := Conferral{Convert: map[string][]string{}}
	granted := map[string]bool{}
	for _, e := range doc.Grants {
		agent, ok := strings.CutPrefix(e.Subject, "agent:")
		if !ok || e.Kind != "tool" {
			continue
		}
		switch _, known := agents[agent]; {
		case e.Name != "" && slices.Contains(GrantedTools, e.Name):
			// pao's own tool, still reached by its grant
		case e.Name != "":
			c.Refused = append(c.Refused, fmt.Sprintf("agent:%s reaches the tool %s by name; an agent now reaches a tool only by a tag it carries: put the tool in a tag's bundle and the tag on the agent, or revoke the grant", agent, e.Name))
		case !known:
			c.Refused = append(c.Refused, fmt.Sprintf("agent:%s reaches tag %s, and no agent file here is %s; revoke the grant (pao access revoke agent:%s --tool-tag %s)", agent, e.Tag, agent, agent, e.Tag))
		default:
			granted[agent+":"+e.Tag] = true
			c.Drop = append(c.Drop, e)
			if !slices.Contains(agents[agent], e.Tag) {
				c.Convert[agent] = append(c.Convert[agent], e.Tag)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		for _, t := range agents[name] {
			if confers(t) && !granted[name+":"+t] {
				c.Collisions = append(c.Collisions, name+":"+t)
			}
		}
	}
	recipes, err := recipeTags(o.RecipesDir)
	if err != nil {
		return Conferral{}, err
	}
	for _, name := range slices.Sorted(maps.Keys(recipes)) {
		for _, t := range recipes[name] {
			if confers(t) {
				c.Collisions = append(c.Collisions, name+":"+t)
			}
		}
	}
	for a := range c.Convert {
		sort.Strings(c.Convert[a])
	}
	sort.Strings(c.Refused)
	return c, nil
}

// recipeTags are the tags each recipe under dir carries, by recipe name.
func recipeTags(dir string) (map[string][]string, error) {
	files, err := RecipeFiles(dir)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, f := range files {
		var r struct {
			Name string   `yaml:"name"`
			Tags []string `yaml:"tags"`
		}
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		if err := yaml.Unmarshal(b, &r); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		out[r.Name] = r.Tags
	}
	return out, nil
}

// convertConferral does the conversion for the config at path, once nothing
// stops it: each converted grant's tag goes onto its agent's file, the grant
// leaves the grants file, and the marker is written last, so a conversion
// that stops part way is run again, never taken as done. confirmed are the
// collisions the operator confirmed, as "<agent-or-recipe>:<tag>".
func convertConferral(path string, confirmed []string) ([]Migration, error) {
	cfg, err := Load(path)
	if err != nil {
		return nil, err
	}
	o := cfg.Orchestrator
	marker := filepath.Join(o.StateDir, ConferralMarker)
	if _, err := os.Stat(marker); err == nil {
		return nil, nil
	}
	plan, err := PlanConferral(cfg)
	if err != nil {
		return nil, err
	}
	ok := map[string]bool{}
	for _, c := range confirmed {
		if !slices.Contains(plan.Collisions, c) {
			return nil, fmt.Errorf("--confer %s: no agent or recipe carries that tag as a collision", c)
		}
		ok[c] = true
	}
	if problems := plan.Problems(ok); len(problems) > 0 {
		return nil, fmt.Errorf("carrying a tag now gives its bundle's tools (ADR-0065), and turning that on here would change who reaches what:\n  %s", strings.Join(problems, "\n  "))
	}
	var out []Migration
	files, err := filepath.Glob(filepath.Join(o.AgentsDir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return out, err
		}
		in, err := ParseInstance(b)
		if err != nil {
			return out, fmt.Errorf("%s: %w", f, err)
		}
		add := plan.Convert[in.Name]
		if len(add) == 0 {
			continue
		}
		nb, err := ChangeAgentTags(b, add, nil)
		if err != nil {
			return out, fmt.Errorf("%s: %w", f, err)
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
		out = append(out, Migration{Agent: f, Kept: kept, Tags: add})
	}
	if len(plan.Drop) > 0 {
		gpath := filepath.Join(o.StateDir, "grants.json")
		b, err := os.ReadFile(gpath)
		if err != nil {
			return out, err
		}
		if _, err := keepOriginal(gpath, b, 0o600); err != nil {
			return out, err
		}
		store, err := grants.Open(gpath)
		if err != nil {
			return out, err
		}
		for _, e := range plan.Drop {
			g, err := e.Grant()
			if err != nil {
				return out, err
			}
			if _, err := store.Remove(g); err != nil {
				return out, err
			}
		}
	}
	if err := os.MkdirAll(o.StateDir, 0o700); err != nil {
		return out, err
	}
	if err := os.WriteFile(marker, []byte("converted\n"), 0o600); err != nil {
		return out, err
	}
	return out, nil
}

// SetAgentMode sets an agent file's permission mode (ADR-0094 point 6),
// keeping everything else in the file, its comments included.
func SetAgentMode(b []byte, mode core.Mode) ([]byte, error) {
	if err := core.CheckMode(mode); err != nil || mode == "" {
		return nil, fmt.Errorf("mode %q is not one of %s, %s, %s", mode, core.ModeAsk, core.ModeAuto, core.ModePlan)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("an agent file is a mapping")
	}
	top := doc.Content[0]
	for i := 0; i+1 < len(top.Content); i += 2 {
		if top.Content[i].Value == "mode" {
			v := top.Content[i+1]
			v.Kind, v.Tag, v.Style, v.Value, v.Content = yaml.ScalarNode, "", 0, string(mode), nil
			return encode(top)
		}
	}
	top.Content = append(top.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "mode"}, &yaml.Node{Kind: yaml.ScalarNode, Value: string(mode)})
	return encode(top)
}

// ChangeAgentTags removes remove from an agent file's tags and adds add, each
// once, keeping everything else in the file, its comments included.
func ChangeAgentTags(b []byte, add, remove []string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	top := doc.Content[0]
	var seq *yaml.Node
	for i := 0; i+1 < len(top.Content); i += 2 {
		if top.Content[i].Value == "tags" {
			seq = top.Content[i+1]
		}
	}
	if seq == nil {
		seq = &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
		// after name and profile, where an agent's tags are read
		at := min(4, len(top.Content))
		top.Content = append(top.Content[:at], append([]*yaml.Node{{Kind: yaml.ScalarNode, Value: "tags"}, seq}, top.Content[at:]...)...)
	}
	seq.Content = slices.DeleteFunc(seq.Content, func(n *yaml.Node) bool { return slices.Contains(remove, n.Value) })
	for _, t := range add {
		if !slices.ContainsFunc(seq.Content, func(n *yaml.Node) bool { return n.Value == t }) {
			seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: t})
		}
	}
	return encode(top)
}
