package daemon

import (
	"log/slog"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

// templateLister lists the templates, and the template each agent file
// names.
type templateLister interface {
	Templates() ([]local.TemplateJSON, error)
	AgentTemplates() (map[string]string, error)
}

// backendsOf lists the backends in use for the Node page, read afresh: each
// with the templates that run it, the agents on it with the account each
// draws on, and the recipes that spawn onto it. A template that would not
// load is left out: the Profiles page shows it with why.
func backendsOf(reg *registry.Registry, files templateLister, m *temp.Manager) func() ([]local.BackendJSON, error) {
	return func() ([]local.BackendJSON, error) {
		by := map[string]*local.BackendJSON{}
		get := func(name string) *local.BackendJSON {
			b, ok := by[name]
			if !ok {
				b = &local.BackendJSON{Name: name, Templates: []local.BackendTemplateJSON{}, Agents: []local.BackendAgentJSON{}, Recipes: []string{}}
				by[name] = b
			}
			return b
		}
		templateOf := map[string]string{}
		if files != nil {
			ts, err := files.Templates()
			if err != nil {
				return nil, err
			}
			for _, t := range ts {
				if t.Error == "" {
					get(t.Backend).Templates = append(get(t.Backend).Templates, local.BackendTemplateJSON{Name: t.Name, Account: t.Account})
				}
			}
			if templateOf, err = files.AgentTemplates(); err != nil {
				return nil, err
			}
		}
		for _, a := range reg.All() {
			v := local.BackendAgentJSON{Name: a.Profile.Name, Account: a.Profile.Account, Node: a.Profile.Node, State: a.State.String()}
			if a.Temp != nil {
				v.Temporary, v.Recipe = true, a.Temp.Info.Recipe
			} else if a.Profile.Node == "" {
				v.Template = templateOf[a.Profile.Name]
			}
			get(a.Profile.Backend).Agents = append(get(a.Profile.Backend).Agents, v)
		}
		if m != nil && m.Recipes != nil {
			set, err := m.Recipes()
			if err != nil {
				slog.Warn("backends: the recipes could not be read, so the backends they spawn onto are not shown", "error", err)
			} else {
				for _, n := range set.Names() {
					r, _ := set.Get(n)
					get(r.Profile.Backend).Recipes = append(get(r.Profile.Backend).Recipes, n)
				}
			}
		}
		out := make([]local.BackendJSON, 0, len(by))
		for _, b := range by {
			out = append(out, *b)
		}
		slices.SortFunc(out, func(a, b local.BackendJSON) int { return strings.Compare(a.Name, b.Name) })
		return out, nil
	}
}
