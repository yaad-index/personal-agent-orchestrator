package daemon

import (
	"log/slog"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

// backendsOf groups agents and available profiles by backend.
func backendsOf(reg *registry.Registry, m *temp.Manager) func() ([]local.BackendJSON, error) {
	return func() ([]local.BackendJSON, error) {
		by := map[string]*local.BackendJSON{}
		get := func(name string) *local.BackendJSON {
			b, ok := by[name]
			if !ok {
				b = &local.BackendJSON{Name: name, Templates: []local.BackendTemplateJSON{}, Agents: []local.BackendAgentJSON{}, LaunchProfiles: []string{}}
				by[name] = b
			}
			return b
		}
		for _, a := range reg.All() {
			v := local.BackendAgentJSON{Name: a.Profile.Name, Account: a.Profile.Account, State: a.State.String(), Profile: a.Info.Profile}
			get(a.Profile.Backend).Agents = append(get(a.Profile.Backend).Agents, v)
		}
		if m != nil && m.LaunchProfiles != nil {
			set, err := m.LaunchProfiles()
			if err != nil {
				slog.Warn("backends: the profiles could not be read, so the backends they spawn onto are not shown", "error", err)
			} else {
				for _, n := range set.Names() {
					r, _ := set.Get(n)
					get(r.Backend).Templates = append(get(r.Backend).Templates, local.BackendTemplateJSON{Name: n, Account: r.Account})
					get(r.Backend).LaunchProfiles = append(get(r.Backend).LaunchProfiles, n)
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
