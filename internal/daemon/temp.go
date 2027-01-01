package daemon

import (
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agentops"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// locate is the launch.Locator for this node.
func (nb nodeBackends) locate(format string, p core.Profile) (string, bool) {
	path, ok, err := nb.locateIn(format, p)
	return path, ok && err == nil
}

// locateTranscript resolves path, as an agent's profile gives it, to the one
// file of its session: the backend's own locator for a directory of sessions
// (ADR-0122 point 4), the newest file for a flat directory, or path itself.
func (nb nodeBackends) locateTranscript(p core.Profile, path string) (string, error) {
	rd, _ := nb.formats.lookup(p.Transcript.Format)
	return mirror.LocateFor(path, rd)
}

// locateIn is locate that tells a failed home lookup from a format with no
// locator: ok is false only when no locator is registered for the format.
func (nb nodeBackends) locateIn(format string, p core.Profile) (path string, ok bool, err error) {
	f, ok := nb.locators[format]
	if !ok {
		return "", false, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", true, err
	}
	return f(home, p), true, nil
}

// resolveTranscript returns p with its transcript path derived from the
// backend and the agent's assigned home and workdir, the place the harness
// writes, so a stored path that is blank, or that points at a location the
// harness no longer writes to (the old shared home), never decides where pao
// reads (#843). A profile with no workdir keeps a stored path the backend's own
// checks accept. A path that cannot be resolved is an error: the agent is not
// started or taken back, rather than run with no delivery.
func (nb nodeBackends) resolveTranscript(p core.Profile) (core.Profile, error) {
	if p.Workdir != "" {
		if path, ok, err := nb.locateIn(p.Transcript.Format, p); ok {
			if err != nil {
				return p, fmt.Errorf("agent %q: its transcript path cannot be resolved, the home directory is unknown: %w", p.Name, err)
			}
			if path == "" {
				return p, fmt.Errorf("agent %q: the backend cannot resolve where its %q transcript is written", p.Name, p.Transcript.Format)
			}
			p.Transcript.Path = path
			return p, nil
		}
	}
	if p.Transcript.Path == "" {
		return p, fmt.Errorf("agent %q: its transcript path cannot be resolved: set a workdir so it can be derived from the agent's home", p.Name)
	}
	return p, nil
}

// checkProfile refuses a profile this node has no reader for.
func (nb nodeBackends) checkProfile(p core.Profile) error {
	if _, ok := nb.formats[p.Transcript.Format]; !ok {
		return fmt.Errorf("unknown transcript format %q", p.Transcript.Format)
	}
	return nil
}

// tempProfileCheck is how an agent's profile is checked at spawn. It
// comes from a profile, which may name an account this node does not have or
// ask its backend for what it cannot do; it is refused then as a profile file
// is refused at load.
func (nb nodeBackends) tempProfileCheck(live orchestrator) func(core.Profile) error {
	return func(p core.Profile) error {
		o := live()
		if err := resolveProvisionedLogin(&p, o); err != nil {
			return err
		}
		if err := nb.checkProfile(p); err != nil {
			return err
		}
		if err := nb.CheckBackend(p, o); err != nil {
			return err
		}
		if err := o.CheckSkillsDelivered(p); err != nil {
			return err
		}
		if err := o.CheckTagsRequired(p.Tags); err != nil {
			return err
		}
		if err := o.CheckSkillNames(p, ""); err != nil {
			return err
		}
		return o.CheckAccount(p.Account)
	}
}

// loadLaunchProfiles loads the node's profiles, holding each to its backend with the
// node's default tools applied. A profile that asks its backend for what it
// cannot do is left out of the set as a file that does not parse is, and
// recorded as its failure, so it is shown and nothing spawns from it until it
// is fixed, while every other profile stays usable.
func (nb nodeBackends) loadLaunchProfiles(o config.Orchestrator) (*launch.Set, error) {
	return nb.LoadProfiles(o)
}

// CheckLaunchProfiles checks the node's profiles as config check does: every file
// loads, and each account a profile names is one the node has. It returns a
// note for each profile that names no account: an agent may still be spawned
// from it by hand, but no task's one-off starts from it, since an account
// that cannot be read never has budget headroom.
func CheckLaunchProfiles(o config.Orchestrator) ([]string, error) {
	return compiledBackends().CheckLaunchProfiles(o)
}
func (nb nodeBackends) CheckLaunchProfiles(o config.Orchestrator) ([]string, error) {
	set, err := nb.loadLaunchProfiles(o)
	if err != nil {
		return nil, err
	}
	return nb.profileNotes(o, set)
}
func (nb nodeBackends) profileNotes(o config.Orchestrator, set *launch.Set) ([]string, error) {
	if err := set.Err(); err != nil {
		return nil, err
	}
	var notes []string
	for _, n := range set.Names() {
		r, _ := set.Get(n)
		if note := nb.ToolsNote(fmt.Sprintf("profile %q (%s)", n, set.Path(n)), r.Profile, o); note != "" {
			notes = append(notes, note)
		}
		if r.Account == "" {
			notes = append(notes, fmt.Sprintf("profile %q (%s) names no account: no task's one-off will start from it", n, set.Path(n)))
		}
	}
	return notes, nil
}

// translated carries a domain error under the status-bearing sentinel the
// channel maps to a code, keeping the domain error's own words.
type translated struct {
	kind error
	err  error
}

func (t translated) Error() string        { return t.err.Error() }
func (t translated) Is(target error) bool { return target == t.kind }
func (t translated) Unwrap() error        { return t.err }

// translate carries a domain error under the sentinel an API maps to a
// status: those of agents (agentops.Translate), and the node's own.
func translate(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errViewer), errors.Is(err, errOneOff):
		return translated{apitypes.ErrConflict, err}
	case errors.Is(err, errTooManyWatches):
		return translated{apitypes.ErrBusy, err}
	}
	return agentops.Translate(err)
}

// launchedBy reports whether s launched the agent of that name, which
// it reaches while the agent is registered (ADR-0078).
func launchedBy(reg *registry.Registry) func(s access.Subject, agent string) bool {
	return func(s access.Subject, agent string) bool {
		v, ok := reg.TempOf(agent)
		return ok && v.Info.Launcher != "" && v.Info.Launcher == s.String()
	}
}

// isPerson reports, read afresh, whether name is one of the node's human
// subjects: one an agent may belong to (ADR-0078).
func isPerson(ids subjectLister) func(name string) bool {
	return func(name string) bool {
		subs, err := ids.Subjects()
		if err != nil {
			slog.Warn("could not list the subjects to tell whom a spawned agent belongs to", "error", err)
			return false
		}
		for _, s := range subs {
			if s.Name == name {
				return true
			}
		}
		return false
	}
}

// resolveProvisionedLogin pins the account for the entire session. A change to
// either the user or workspace requires a new launch.
func resolveProvisionedLogin(p *core.Profile, o config.Orchestrator) error {
	if !p.ProvisionedLogin {
		return nil
	}
	a, ok := o.Account(p.Account)
	if !ok || a.LoginOwner == "" || a.LoginOwner != p.User || a.WorkspaceID == "" {
		return errors.New("share_login requires an account with workspace_id and login_owner matching the agent user")
	}
	if (p.LoginOwner != "" && p.LoginOwner != a.LoginOwner) || (p.WorkspaceID != "" && p.WorkspaceID != a.WorkspaceID) {
		return errors.New("profile login changed since launch")
	}
	p.LoginOwner, p.WorkspaceID = a.LoginOwner, a.WorkspaceID
	return nil
}
