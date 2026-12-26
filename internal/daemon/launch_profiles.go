package daemon

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

// launchProfileOf reads one profile for the LaunchProfiles page, afresh: what its agents run
// on, the tags they carry with what each tag's bundle gives, where their
// workdir comes from, and the temporary agents on this node spawned from it.
func launchProfileOf(orch orchestrator, reg *registry.Registry, m *temp.Manager) func(name string) (local.LaunchProfileDetailJSON, error) {
	return func(name string) (local.LaunchProfileDetailJSON, error) {
		if m == nil || m.LaunchProfiles == nil {
			return local.LaunchProfileDetailJSON{}, fmt.Errorf("profile %q: %w", name, local.ErrNotFound)
		}
		set, err := m.LaunchProfiles()
		if err != nil {
			return local.LaunchProfileDetailJSON{}, err
		}
		r, ok := set.Get(name)
		if !ok {
			return local.LaunchProfileDetailJSON{}, fmt.Errorf("profile %q: %w", name, local.ErrNotFound)
		}
		o := orch()
		file := set.Path(name)
		if rel, err := filepath.Rel(o.ProfilesDir, file); err == nil {
			file = rel
		}
		v := local.LaunchProfileDetailJSON{
			Name: r.Name, Description: r.Description, File: file,
			Backend: r.Profile.Backend, Account: r.Account, Command: r.Profile.Startup.Command,
			Format: r.Profile.Transcript.Format, Transcript: r.Transcript.Path,
			Tools: nonNil(r.LaunchTools), Tags: []local.LaunchProfileTagJSON{}, Agents: []string{},
			Workdir: local.LaunchProfileWorkdirJSON{Files: []string{}},
		}
		for _, t := range r.Tags {
			b, ok := o.Tags[t]
			v.Tags = append(v.Tags, local.LaunchProfileTagJSON{Name: t, Bundle: ok, Tools: nonNil(b.Tools), Skills: nonNil(b.Skills)})
		}
		if g := r.Fresh.Git; g != nil {
			v.Workdir.Git = &local.LaunchProfileGitJSON{URL: hideUserInfo(g.URL), Ref: g.Ref, Dir: g.Dir}
		}
		for f := range r.Fresh.Files {
			v.Workdir.Files = append(v.Workdir.Files, f)
		}
		slices.Sort(v.Workdir.Files)
		for _, a := range reg.All() {
			if a.Temp != nil && a.Temp.Info.Profile == name {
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
