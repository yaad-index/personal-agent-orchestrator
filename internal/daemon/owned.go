package daemon

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workfile"
)

// ownedFiles is what an agent owns, for the gate and for pao's file tools
// (ADR-0085, ADR-0086): a file in its working directory or in its own inbox,
// as workfile.Within has it, that is in none of pao's own places. Those are
// pao's state, its configuration and what it reads from beside it, which an
// agent whose workdir holds them must still ask to touch: its own agent file
// among them, whose tags it would otherwise raise.
type ownedFiles struct {
	// roots are the directories an agent owns: its working directory and
	// its inbox, each where it has one.
	roots  func(agent string) []string
	kept   []string
	fences func() []string
	// workdir is an agent's working directory, for a path named from it.
	workdir func(agent string) string
}

func (o ownedFiles) Owns(agent, path string) bool {
	_, _, ok := o.Place(agent, path)
	return ok
}

// Place is where path really is in a directory agent owns: that directory,
// resolved, and the path below it. ok is false for a path the agent does not
// own.
func (o ownedFiles) Place(agent, path string) (root, rel string, ok bool) {
	for _, r := range o.roots(agent) {
		if root, rel, ok := o.placeIn(r, path); ok {
			return root, rel, true
		}
	}
	return "", "", false
}

func (o ownedFiles) placeIn(dir, path string) (root, rel string, ok bool) {
	if !filepath.IsAbs(dir) || !workfile.Within(dir, path, o.kept) {
		return "", "", false
	}
	real, ok := workfile.Real(path)
	if !ok {
		return "", "", false
	}
	if root, ok = workfile.Real(dir); !ok {
		return "", "", false
	}
	for _, f := range o.fences() {
		if f == "" {
			continue
		}
		fence, ok := workfile.Real(f)
		if !ok {
			return "", "", false
		}
		// A fence inside the directory, or the directory itself, keeps its
		// files gated. A directory inside a fence, as a temporary agent's
		// workdir and every inbox are inside pao's state, is the agent's own.
		if under(fence, real) && !strictlyUnder(fence, root) {
			return "", "", false
		}
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", "", false
	}
	return root, rel, true
}

// under reports whether p is dir or below it.
func under(dir, p string) bool { return p == dir || strictlyUnder(dir, p) }

// strictlyUnder reports whether p is below dir.
func strictlyUnder(dir, p string) bool {
	return strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// agentRoots are the directories an agent the node runs owns: its working
// directory, and its inbox in inboxes, pao's directory of them.
func agentRoots(reg *registry.Registry, inboxes string) func(string) []string {
	return func(agent string) []string {
		p, _, ok := reg.Lookup(agent)
		if !ok {
			return nil
		}
		var out []string
		if p.Workdir != "" {
			out = append(out, p.Workdir)
		}
		if p.Node == "" && inboxes != "" && agent != "" && filepath.IsLocal(agent) && filepath.Base(agent) == agent {
			out = append(out, filepath.Join(inboxes, agent))
		}
		return out
	}
}

// paoPlaces are the places of pao's own an agent's allowance never covers: its
// state, the configuration's directory and everything the configuration reads
// from, and each person's skills source.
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

// Paos reports whether path is in one of pao's own places: what an agent in
// auto mode is asked about naming (ADR-0094 point 4). A directory the agent
// owns that is inside one of them, as a temporary agent's workdir and every
// inbox are inside pao's state, is the agent's, all of it, directories
// included: the same answer as for one outside them; but for what a backend
// keeps there, its settings among them, which can turn the gate hook off, and
// .git, whose hooks and configuration run in whatever else works in it. A
// relative path is from the agent's working directory; with none to take it
// from, it is reported, so the agent is asked.
func (o ownedFiles) Paos(agent, path string) bool {
	if !filepath.IsAbs(path) {
		if o.workdir == nil {
			return true
		}
		wd := o.workdir(agent)
		if !filepath.IsAbs(wd) {
			return true
		}
		path = filepath.Join(wd, path)
	}
	real := realOrClean(path)
	var roots []string
	for _, r := range o.roots(agent) {
		// A relative root would be taken from the daemon's own directory,
		// and resolved through a link could land anywhere: it exempts
		// nothing, as placeIn owns nothing in it.
		if filepath.IsAbs(r) {
			roots = append(roots, realOrClean(r))
		}
	}
	for _, r := range roots {
		for _, k := range append([]string{".git"}, o.kept...) {
			if under(filepath.Join(r, k), real) {
				return true
			}
		}
	}
	for _, f := range o.fences() {
		if f == "" {
			continue
		}
		fence := realOrClean(f)
		if under(fence, real) && !slices.ContainsFunc(roots, func(r string) bool { return strictlyUnder(fence, r) && under(r, real) }) {
			return true
		}
	}
	return false
}

// realOrClean is where p really is, or p cleaned where that cannot be said.
func realOrClean(p string) string {
	if real, ok := workfile.Real(p); ok {
		return real
	}
	return filepath.Clean(p)
}
