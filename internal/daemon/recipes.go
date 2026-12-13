package daemon

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

// recipeOf reads one recipe for the Recipes page, afresh: what its agents run
// on, the tags they carry with what each tag's bundle gives, where their
// workdir comes from, and the temporary agents on this node spawned from it.
func recipeOf(o config.Orchestrator, reg *registry.Registry, m *temp.Manager) func(name string) (local.RecipeDetailJSON, error) {
	return func(name string) (local.RecipeDetailJSON, error) {
		if m == nil || m.Recipes == nil {
			return local.RecipeDetailJSON{}, fmt.Errorf("recipe %q: %w", name, local.ErrNotFound)
		}
		set, err := m.Recipes()
		if err != nil {
			return local.RecipeDetailJSON{}, err
		}
		r, ok := set.Get(name)
		if !ok {
			return local.RecipeDetailJSON{}, fmt.Errorf("recipe %q: %w", name, local.ErrNotFound)
		}
		file := set.Path(name)
		if rel, err := filepath.Rel(o.RecipesDir, file); err == nil {
			file = rel
		}
		v := local.RecipeDetailJSON{
			Name: r.Name, Description: r.Description, File: file,
			Backend: r.Profile.Backend, Account: r.AccountName(), Command: r.Profile.Startup.Command,
			Format: r.Profile.Transcript.Format, Transcript: r.Transcript.Path,
			Tools: nonNil(r.Tools), Tags: []local.RecipeTagJSON{}, Agents: []string{},
			Workdir: local.RecipeWorkdirJSON{Files: []string{}},
		}
		for _, t := range r.Tags {
			b, ok := o.Tags[t]
			v.Tags = append(v.Tags, local.RecipeTagJSON{Name: t, Bundle: ok, Tools: nonNil(b.Tools), Skills: nonNil(b.Skills)})
		}
		if g := r.Workdir.Git; g != nil {
			v.Workdir.Git = &local.RecipeGitJSON{URL: hideUserInfo(g.URL), Ref: g.Ref, Dir: g.Dir}
		}
		for f := range r.Workdir.Files {
			v.Workdir.Files = append(v.Workdir.Files, f)
		}
		slices.Sort(v.Workdir.Files)
		for _, a := range reg.All() {
			// another node's agent was spawned from that node's recipe of the name
			if a.Temp != nil && a.Profile.Node == "" && a.Temp.Info.Recipe == name {
				v.Agents = append(v.Agents, a.Profile.Name)
			}
		}
		return v, nil
	}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return slices.Clone(s)
}

// hideUserInfo replaces any user and password in a URL's authority, so a
// credential written into a clone URL is not shown. It works on the text, not
// a parse, so a URL that does not parse cannot carry one through. What has no
// "://", such as scp-like git@host:path, has no password and is left as it is.
func hideUserInfo(raw string) string {
	i := strings.Index(raw, "://")
	if i < 0 {
		return raw
	}
	start := i + len("://")
	authority := raw[start:]
	if end := strings.IndexAny(authority, "/?#"); end >= 0 {
		authority = authority[:end]
	}
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return raw
	}
	return raw[:start] + "xxxxx" + raw[start+at:]
}
