package daemon

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

// skillsView is the node's skills for the Skills page (ADR-0070), read
// afresh: its own source and each person's, with the tags carrying each
// skill, and what each local agent resolves to, last had delivered, and the
// operator was last told of.
func skillsView(orch orchestrator, reg *registry.Registry, ids subjectLister, ref *skillRefresher) func(context.Context) (apitypes.SkillsJSON, error) {
	return func(context.Context) (apitypes.SkillsJSON, error) {
		o := orch()
		out := apitypes.SkillsJSON{Node: sourceView("", o.Skills, o), Users: []apitypes.SkillSourceJSON{}, Agents: []apitypes.AgentSkillsJSON{}}
		if ids != nil {
			subs, err := ids.Subjects()
			if err != nil {
				slog.Warn("skills: the people could not be read, so their sources are not shown", "error", err)
			}
			for _, sub := range subs {
				if sub.Skills != "" {
					out.Users = append(out.Users, sourceView(sub.Name, sub.Skills, o))
				}
			}
			slices.SortFunc(out.Users, func(a, b apitypes.SkillSourceJSON) int { return strings.Compare(a.Owner, b.Owner) })
		}
		// reg.All is in order of name
		for _, a := range reg.All() {
			out.Agents = append(out.Agents, agentSkillsView(a.Profile, a.State == core.Running, ref))
		}
		return out, nil
	}
}

// sourceView is the skills source at dir, kept by owner ("" for the node).
func sourceView(owner, dir string, o config.Orchestrator) apitypes.SkillSourceJSON {
	v := apitypes.SkillSourceJSON{Owner: owner, Dir: dir, Skills: []apitypes.SkillJSON{}}
	if dir == "" {
		return v
	}
	x, err := skills.Load(dir)
	if err != nil {
		v.Error = err.Error()
		return v
	}
	for _, s := range x.Skills() {
		tags := []string{}
		for name, b := range o.Tags {
			if slices.Contains(b.Skills, s.Name) {
				tags = append(tags, name)
			}
		}
		slices.Sort(tags)
		v.Skills = append(v.Skills, apitypes.SkillJSON{Name: s.Name, File: s.File, Description: s.Description, Tags: tags})
	}
	return v
}

// agentSkillsView is what p resolves to, and what was last delivered to it
// and told of it.
func agentSkillsView(p core.Profile, running bool, ref *skillRefresher) apitypes.AgentSkillsJSON {
	v := apitypes.AgentSkillsJSON{Agent: p.Name, User: p.User, Instructions: p.Instructions, Running: running,
		Skills: []apitypes.ResolvedSkillJSON{}, Missing: []string{}, Problems: []string{}}
	r := ref.d.resolve(p)
	if r.problem != "" {
		v.Error = r.problem
	} else {
		for _, d := range r.ds {
			from := "node"
			if r.user[d.Skill.Name] {
				from = "user"
			}
			v.Skills = append(v.Skills, apitypes.ResolvedSkillJSON{Name: d.Skill.Name, Description: d.Skill.Description, From: from})
		}
		v.Missing = append(v.Missing, r.missing...)
	}
	delivered, text, told := ref.state(p.Name)
	v.DeliveredText = text
	if delivered != nil {
		v.Delivered = slices.Sorted(maps.Keys(delivered))
		if running && r.problem == "" {
			// a file that does not read now is a problem the next delivery
			// tells; it is not shown as pending
			ds, _, err := ref.d.prepare(p, r, true)
			if now, readErr := skills.Sums(ds); err == nil && readErr == nil {
				v.Pending = !maps.Equal(now, delivered)
			}
		}
	}
	if told != "" {
		v.Problems = strings.Split(told, "\n")
	}
	return v
}
