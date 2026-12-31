package daemon

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

// launchProfileOf reads current runtime settings and lists active instances.
func launchProfileOf(orch orchestrator, reg *registry.Registry, m *temp.Manager) func(name string) (apitypes.LaunchProfileDetailJSON, error) {
	return func(name string) (apitypes.LaunchProfileDetailJSON, error) {
		if m == nil || m.LaunchProfiles == nil {
			return apitypes.LaunchProfileDetailJSON{}, fmt.Errorf("profile %q: %w", name, apitypes.ErrNotFound)
		}
		set, err := m.LaunchProfiles()
		if err != nil {
			return apitypes.LaunchProfileDetailJSON{}, err
		}
		r, ok := set.Get(name)
		if !ok {
			return apitypes.LaunchProfileDetailJSON{}, fmt.Errorf("profile %q: %w", name, apitypes.ErrNotFound)
		}
		o := orch()
		file := set.Path(name)
		if rel, err := filepath.Rel(o.ProfilesDir, file); err == nil {
			file = rel
		}
		v := apitypes.LaunchProfileDetailJSON{
			Name: r.Name, Description: r.Description, File: file,
			Backend: r.Backend, Account: r.Account, Model: r.Model, Instructions: r.Instructions, ShareLogin: r.ShareLogin, Command: r.Startup.Command,
			Format: r.Transcript.Format, Transcript: r.Transcript.Path,
			Tools: nonNil(r.LaunchTools), Agents: []string{},
			Workdir: apitypes.LaunchProfileWorkdirJSON{Files: []string{}},
		}
		if g := r.Fresh.Git; g != nil {
			v.Workdir.Git = &apitypes.LaunchProfileGitJSON{URL: hideUserInfo(g.URL), Ref: g.Ref, Dir: g.Dir}
		}
		for f := range r.Fresh.Files {
			v.Workdir.Files = append(v.Workdir.Files, f)
		}
		slices.Sort(v.Workdir.Files)
		for _, a := range reg.All() {
			if a.Info.Profile == name {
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
