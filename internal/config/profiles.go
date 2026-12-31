package config

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/shell"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

var braced = regexp.MustCompile(`\{([a-z_]+)\}`)

// placeholders finds the {word} placeholders in s as [start, end, nameStart,
// nameEnd]. A ${word} is a shell variable and is not one.
func placeholders(s string) [][]int {
	var out [][]int
	for _, m := range braced.FindAllStringSubmatchIndex(s, -1) {
		if m[0] > 0 && s[m[0]-1] == '$' {
			continue
		}
		out = append(out, m)
	}
	return out
}

// Definition is a parsed profile identified by its file name.
type Definition struct {
	loader Loader
	trial  *core.Profile
	Name   string
	core.Profile
}

// Source returns the workdir source in the form the provisioner takes.
func (r Definition) Source() workdir.Source {
	var src workdir.Source
	if r.Fresh.Git != nil {
		src.Git = &workdir.Git{URL: r.Fresh.Git.URL, Ref: r.Fresh.Git.Ref, Dir: r.Fresh.Git.Dir}
	}
	if r.Fresh.Git == nil || r.Fresh.Files != nil {
		src.Files = make(map[string][]byte, len(r.Fresh.Files))
		for k, v := range r.Fresh.Files {
			src.Files[k] = []byte(v)
		}
	}
	return src
}

// Locator says where a backend writes the transcripts of agent p's sessions,
// for a transcript format; ok is false for a format it does not know.
type Locator func(format string, p core.Profile) (path string, ok bool)

// Extra is what the tags of a launch add to the profile it starts from (#914).
type Extra struct {
	// Tools are built-in tools added to the profile's launch_tools.
	Tools []string
	// Sandbox is the backend's sandbox mode; empty keeps the startup command's.
	Sandbox string
}

// Instantiate returns the profile of an agent named name, running in workdir.
// The result is a complete profile that passes the same checks as one in the
// profiles directory.
func (r Definition) Instantiate(name, workdir string, locate Locator) (core.Profile, error) {
	return r.InstantiateWith(name, workdir, locate, Extra{})
}

// InstantiateWith is Instantiate with what the launch's tags add: their tools
// join the profile's launch_tools, each once, and their sandbox mode replaces
// the one in the startup command, on a backend that has one.
func (r Definition) InstantiateWith(name, workdir string, locate Locator, extra Extra) (core.Profile, error) {
	tools := slices.Clone(r.LaunchTools)
	for _, t := range extra.Tools {
		if !slices.Contains(tools, t) {
			tools = append(tools, t)
		}
	}
	p := r.Profile
	// The profile is shared by every spawn from it: nothing a profile holds by
	// reference may point back into it.
	p.Tags = nil
	p.LaunchTools = nil
	p.ShareLogin = false
	p.Levels = maps.Clone(r.Levels)
	p.Inherit = slices.Clone(r.Inherit)
	p.Tools = r.Tools.Clone()

	p.TemplateName = r.Name
	p.Fresh = core.WorkdirSource{}
	p.Name = name
	p.Workdir = workdir
	p.ProvisionedLogin = r.ShareLogin
	if r.ShareLogin {
		if p.Account == "" || r.Transcript.Path != "" {
			return core.Profile{}, errors.New("share_login requires a named account and a derived transcript path")
		}
		if g := r.Fresh.Git; g != nil && (g.Dir == "" || filepath.Clean(g.Dir) == "." || strings.HasPrefix(filepath.Clean(g.Dir), ".")) {
			return core.Profile{}, errors.New("share_login requires a checkout in a non-hidden subdirectory")
		}
	}

	cmdVars := map[string]string{"model": shell.Quote(r.Model), "name": shell.Quote(name), "workdir": shell.Quote(workdir), "tools": shell.Quote(strings.Join(tools, ","))}
	rawVars := map[string]string{"model": r.Model, "name": name, "workdir": workdir, "tools": strings.Join(tools, ",")}
	p.Startup.Command = substitute(p.Startup.Command, cmdVars)
	if extra.Sandbox != "" {
		sb, ok := r.loader.Drivers()[r.Backend].(backend.Sandboxer)
		if !ok {
			return core.Profile{}, fmt.Errorf("profile %q: backend %q has no sandbox mode for a tag to set", r.Name, r.Backend)
		}
		cmd, err := sb.WithSandbox(p.Startup.Command, extra.Sandbox)
		if err != nil {
			return core.Profile{}, fmt.Errorf("profile %q: %w", r.Name, err)
		}
		p.Startup.Command = cmd
	}
	p.Transcript.Path = substitute(p.Transcript.Path, rawVars)
	if p.Transcript.Path == "" && locate != nil {
		if path, ok := locate(p.Transcript.Format, p); ok {
			p.Transcript.Path = path
		}
	}
	if p.Transcript.Path == "" {
		return core.Profile{}, fmt.Errorf("profile %q: no transcript.path, and the backend cannot locate one for format %q", r.Name, p.Transcript.Format)
	}
	if err := r.loader.ValidateProfile(p); err != nil {
		return core.Profile{}, fmt.Errorf("profile %q: %w", r.Name, err)
	}
	return p, nil
}

// Check reports whether the profile is well formed. It does not touch the file
// system or the network.
func (r Definition) Check() error { return r.check(nil) }

func (r *Definition) check(o *Orchestrator) error {
	if !namePattern.MatchString(r.Name) {
		return fmt.Errorf("name %q must be lowercase letters, digits, '-' or '_'", r.Name)
	}
	for _, s := range []string{r.Startup.Command, r.Transcript.Path} {
		for _, m := range placeholders(s) {
			switch word := s[m[2]:m[3]]; word {
			case "model", "name", "workdir", "tools":
			default:
				return fmt.Errorf("unknown placeholder {%s} (known: {model}, {name}, {workdir}, {tools})", word)
			}
		}
	}
	for _, t := range r.LaunchTools {
		if t == "" || strings.ContainsAny(t, ",\n\r\x00") {
			return fmt.Errorf("tool %q must be non-empty with no comma or line break", t)
		}
	}
	if err := workdir.Validate(r.Source()); err != nil {
		return fmt.Errorf("workdir: %w", err)
	}
	// Instantiate against stand-ins, so the profile is held to the same rules
	// here as at spawn, and a bad profile fails when it is loaded.
	p, err := r.Instantiate("check", "/check", func(string, core.Profile) (string, bool) { return "/check/transcript", true })
	r.trial = &p
	if err != nil || o == nil {
		return err
	}
	return r.loader.CheckLaunchProfile(p, *o)
}

func (ld Loader) CheckLaunchProfile(p core.Profile, o Orchestrator) error {
	if _, ok := ld.Drivers().TranscriptReaders()[p.Transcript.Format]; !ok {
		return fmt.Errorf("unknown transcript format %q", p.Transcript.Format)
	}
	if err := o.CheckAccount(p.Account); err != nil {
		return err
	}
	if p.ProvisionedLogin {
		a, ok := o.Account(p.Account)
		if !ok || a.LoginOwner == "" || a.WorkspaceID == "" {
			return errors.New("share_login requires an account with workspace_id and login_owner")
		}
	}
	if err := ld.CheckBackend(p, o); err != nil {
		return err
	}
	if err := o.CheckSkillsDelivered(p); err != nil {
		return err
	}
	// a profile's agents have no user of their own: the node's source
	return o.CheckSkillNames(p, "")
}

// CheckWith holds the trial instance used during loading to
// check: the node's own checks, which a profile file alone cannot know.
func (r Definition) CheckWith(check func(core.Profile) error) error {
	if r.trial != nil {
		return check(*r.trial)
	}
	p, err := r.Instantiate("check", "/check", func(string, core.Profile) (string, bool) { return "/check/transcript", true })
	if err != nil {
		return err
	}
	return check(p)
}

func substitute(s string, vars map[string]string) string {
	var b strings.Builder
	last := 0
	for _, m := range placeholders(s) {
		v, ok := vars[s[m[2]:m[3]]]
		if !ok {
			continue
		}
		b.WriteString(s[last:m[0]])
		b.WriteString(v)
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

// ParseDefinition reads and checks the profile file at path.
func ParseDefinition(path string) (Definition, error) { return parseWithLoader(path, Loader{}, nil) }

func parseWithLoader(path string, loader Loader, o *Orchestrator) (Definition, error) {
	data, err := loader.readProfile(path)
	if err != nil {
		return Definition{}, err
	}
	return loader.decodeDefinition(path, data, o)
}

func (loader Loader) decodeDefinition(path string, data []byte, o *Orchestrator) (Definition, error) {
	profile, err := loader.DecodeProfileFields(data)
	r := Definition{loader: loader, Profile: profile, Name: strings.TrimSuffix(filepath.Base(path), ".yaml")}
	if err != nil {
		return r, fmt.Errorf("%s: %w", path, err)
	}
	if o != nil {
		raw := profile
		raw.ProvisionedLogin = raw.ShareLogin
		if err := loader.CheckBackend(raw, *o); err != nil {
			return r, fmt.Errorf("%s: profile %q: %w", path, r.Name, err)
		}
	}
	if err := r.check(o); err != nil {
		return r, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

// ProfileSet is the profiles found under one directory, and the files under it that
// gave no profile.
type ProfileSet struct {
	byName map[string]Definition
	paths  map[string]string
	failed []Failure
}

// Failure is a profile file left out of a set, and why. Err names the file.
type Failure struct {
	Path    string
	Profile core.Profile
	Err     error
}

// Failed returns parse and launch check failures in discovery order.
func (s *ProfileSet) Failed() []Failure { return slices.Clone(s.failed) }

// Err joins the errors in Failed, or is nil when there are none.
func (s *ProfileSet) Err() error {
	errs := make([]error, 0, len(s.failed))
	for _, f := range s.failed {
		errs = append(errs, f.Err)
	}
	return errors.Join(errs...)
}

// fail leaves the file at path out of the set; err names the file.
func (s *ProfileSet) fail(path string, err error) {
	s.failed = append(s.failed, Failure{Path: path, Err: err})
}

// Drop holds every profile in the set to check and leaves out each that fails,
// recording its file as a failure, so the rest stay usable.
func (s *ProfileSet) Drop(check func(core.Profile) error) {
	for _, n := range s.Names() {
		if err := s.byName[n].CheckWith(check); err != nil {
			s.fail(s.paths[n], fmt.Errorf("%s: %w", s.paths[n], err))
			delete(s.byName, n)
			delete(s.paths, n)
		}
	}
}

// Get returns the named profile.
func (s *ProfileSet) Get(name string) (Definition, bool) {
	r, ok := s.byName[name]
	return r, ok
}

// Names returns every profile name, sorted.
func (s *ProfileSet) Names() []string {
	out := make([]string, 0, len(s.byName))
	for n := range s.byName {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Path returns the file a profile was loaded from.
func (s *ProfileSet) Path(name string) string { return s.paths[name] }

// CheckWith names every file whose profile fails the supplied check.
func (s *ProfileSet) CheckWith(check func(core.Profile) error) error {
	var errs problems
	for _, n := range s.Names() {
		if err := s.byName[n].CheckWith(check); err != nil {
			errs.report("%s: %w", s.paths[n], err)
		}
	}
	return errors.Join(errs...)
}

// LoadProfiles checks each file against the node, keeping failures beside valid profiles.
func (loader Loader) LoadProfiles(o Orchestrator) (*ProfileSet, error) {
	return loader.loadProfiles(o.ProfilesDir, &o)
}

// LoadDefinitions checks standalone files when no node is available.
func (loader Loader) LoadDefinitions(dir string) (*ProfileSet, error) {
	return loader.loadProfiles(dir, nil)
}

func (loader Loader) loadProfiles(dir string, o *Orchestrator) (*ProfileSet, error) {
	s := &ProfileSet{byName: make(map[string]Definition), paths: make(map[string]string)}
	if dir == "" {
		return s, nil
	}
	paths, err := loader.profilePaths(dir)
	if err != nil {
		return nil, err
	}
	for _, f := range paths {
		r, err := parseWithLoader(f, loader, o)
		if err != nil {
			s.failed = append(s.failed, Failure{Path: f, Err: err, Profile: r.Profile})
			continue
		}
		s.byName[r.Name] = r
		s.paths[r.Name] = f
	}
	return s, nil
}

func (ld Loader) LoadProfileFile(path string, data []byte, o Orchestrator) (Definition, error) {
	return ld.decodeDefinition(path, data, &o)
}
