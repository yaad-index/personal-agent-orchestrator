package daemon

import (
	"path/filepath"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workfile"
)

// ownedFiles is what an agent owns in its working directory, for the gate
// (ADR-0085): a file there, as workfile.Within has it, that is in none of
// pao's own places. Those are pao's state, its configuration and what it
// reads from beside it, which an agent whose workdir holds them must still
// ask to touch: its own agent file among them, whose tags it would otherwise
// raise.
type ownedFiles struct {
	workdir func(agent string) (string, bool)
	kept    []string
	fences  func() []string
}

func (o ownedFiles) Owns(agent, path string) bool {
	wd, ok := o.workdir(agent)
	if !ok || !filepath.IsAbs(wd) || !workfile.Within(wd, path, o.kept) {
		return false
	}
	real, ok := workfile.Real(path)
	if !ok {
		return false
	}
	root, ok := workfile.Real(wd)
	if !ok {
		return false
	}
	for _, f := range o.fences() {
		if f == "" {
			continue
		}
		fence, ok := workfile.Real(f)
		if !ok {
			return false
		}
		// A fence inside the workdir, or the workdir itself, keeps its files
		// gated. A workdir inside a fence, as a temporary agent's is inside
		// pao's state, is the agent's own.
		if under(fence, real) && !strictlyUnder(fence, root) {
			return false
		}
	}
	return true
}

// under reports whether p is dir or below it.
func under(dir, p string) bool { return p == dir || strictlyUnder(dir, p) }

// strictlyUnder reports whether p is below dir.
func strictlyUnder(dir, p string) bool {
	return strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// agentWorkdir is the working directory of an agent the node runs.
func agentWorkdir(reg *registry.Registry) func(string) (string, bool) {
	return func(agent string) (string, bool) {
		p, _, ok := reg.Lookup(agent)
		return p.Workdir, ok && p.Workdir != ""
	}
}

// paoPlaces are the places of pao's own an agent's workdir allowance never
// covers: its state, the configuration's directory and everything the
// configuration reads from, and each person's skills source.
func paoPlaces(o config.Orchestrator, configPath string, ids *identity.Store) func() []string {
	return func() []string {
		out := []string{o.StateDir, o.ProfilesDir, o.AgentsDir, o.RecipesDir, o.Skills, o.MeshFile, o.MeshKey, o.ManagedPath()}
		if configPath != "" {
			out = append(out, filepath.Dir(configPath))
		}
		for _, s := range o.Secrets {
			out = append(out, s.File)
		}
		if ids != nil {
			if subs, err := ids.Subjects(); err == nil {
				for _, s := range subs {
					out = append(out, s.Skills)
				}
			}
		}
		for i, p := range out {
			if p != "" && !filepath.IsAbs(p) {
				if abs, err := filepath.Abs(p); err == nil {
					out[i] = abs
				}
			}
		}
		return out
	}
}
