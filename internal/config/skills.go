package config

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

func (o Orchestrator) skillSourceProblems() []error {
	var problems []error
	var x skills.Index
	if o.Skills != "" {
		var err error
		x, err = skills.Load(o.Skills)
		if err != nil {
			return []error{err}
		}
	}
	for _, tag := range slices.Sorted(maps.Keys(o.Tags)) {
		for _, name := range o.Tags[tag].Skills {
			if _, ok := x.Get(name); !ok {
				problems = append(problems, fmt.Errorf("tag %q names unknown skill %q in the node's skills source", tag, name))
			}
		}
	}
	return problems
}

// checkInstructions checks a template's instruction file (ADR-0070 point 3):
// none, or a path inside the working directory.
func checkInstructions(p core.Profile) error {
	if p.Instructions == "" {
		return nil
	}
	if !filepath.IsLocal(p.Instructions) || strings.Contains(p.Instructions, `\`) {
		return fmt.Errorf("instructions %q must be a file inside the working directory", p.Instructions)
	}
	return nil
}

// SkillsOf are the skills the tags carry, by their bundles: each once, sorted
// by name (ADR-0070 point 4).
func (o Orchestrator) SkillsOf(tags []string) []string {
	var out []string
	for _, t := range tags {
		for _, s := range o.Tags[t].Skills {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	slices.Sort(out)
	return out
}

// CheckSkillsDelivered refuses an agent whose tags carry skills on a template
// that names no instruction file to list them in (ADR-0070 point 3), when the
// agent is loaded, saved or spawned, not when its skills would first be
// delivered.
func (o Orchestrator) CheckSkillsDelivered(p core.Profile) error {
	if s := o.SkillsOf(p.Tags); len(s) > 0 && p.Instructions == "" {
		return fmt.Errorf("its tags carry skills (%s), but its template names no instructions file to list them in", strings.Join(s, ", "))
	}
	return nil
}

// CheckSkillNames checks that each skill p's tags carry is in its user's own
// source, userSource ("" for none), or else in the global source (ADR-0070
// points 2 and 3). An index that does not read as valid is an error too:
// what it holds cannot be checked. It is the check of an agent being saved or
// a profile being accepted.
func (o Orchestrator) CheckSkillNames(p core.Profile, userSource string) error {
	if problems := o.SkillProblems(p, userSource); len(problems) > 0 {
		return problems[0]
	}
	return nil
}

// SkillProblems are what stands between p and the skills its tags carry: an
// index that does not read as valid, and each skill in neither its user's own
// source (userSource, "" for none) nor the global source.
func (o Orchestrator) SkillProblems(p core.Profile, userSource string) []error {
	names := o.SkillsOf(p.Tags)
	if len(names) == 0 {
		return nil
	}
	var out []error
	var layers []skills.Index
	for _, dir := range []string{userSource, o.Skills} {
		if dir == "" {
			continue
		}
		x, err := skills.Load(dir)
		if err != nil {
			out = append(out, err)
			continue
		}
		layers = append(layers, x)
	}
	if len(out) > 0 {
		// with a layer unread, whether a name is missing is unknown
		return out
	}
	for _, n := range names {
		if !slices.ContainsFunc(layers, func(x skills.Index) bool { _, ok := x.Get(n); return ok }) {
			out = append(out, fmt.Errorf("agent %q: its tags carry skill %q, which is in no skills source it looks in (%s)", p.Name, n, lookedIn(userSource, o.Skills)))
		}
	}
	return out
}

// lookedIn names the sources a skill is looked up in, in order.
func lookedIn(userSource, global string) string {
	var in []string
	if userSource != "" {
		in = append(in, "its user's "+userSource)
	}
	if global != "" {
		in = append(in, "the node's "+global)
	}
	if len(in) == 0 {
		return "none: neither its user nor the node keeps one"
	}
	return strings.Join(in, ", then ")
}
