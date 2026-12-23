package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	backends "github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"go.yaml.in/yaml/v3"
)

// profileFiles reads and writes the node's agent profiles for the management
// UI (ADR-0047 point 2), and applies what it writes: a new profile becomes an
// agent at once, a stopped agent takes its new profile at once, and a running
// agent keeps the profile it started with until it stops (ADR-0051).
//
// A profile is addressed by its file's name. Each file holds one profile, as
// the node loads them at start; a file is written whole, so its own comments
// and layout are kept exactly as the operator wrote them.
type profileFiles struct {
	// dir holds the agents, and templates the templates they run on (ADR-0065).
	dir       string
	templates string
	orch      config.Orchestrator
	reg       *registry.Registry
	// check is what else a profile must pass before the node runs it, such as
	// a transcript format it can read.
	check func(core.Profile) error
	// transcripts is where a backend keeps the transcripts of an agent working
	// in a directory, for a draft; false for a backend whose adapter cannot
	// tell.
	transcripts func(backend, workdir string) (string, bool)

	mu sync.Mutex
	// pending are profiles saved while their agent ran, applied when it stops.
	pending     map[string]core.Profile
	loginChange func(core.Profile, func() error) error
}

var _ local.ProfilesAPI = (*profileFiles)(nil)

func newProfileFiles(agents, templates string, orch config.Orchestrator, reg *registry.Registry, check func(core.Profile) error) *profileFiles {
	return &profileFiles{dir: agents, templates: templates, orch: orch, reg: reg, check: check, transcripts: transcriptsOf(backends.Table()), pending: map[string]core.Profile{}}
}

// fileName is a profile file's name: a plain name ending in .yaml, never a path.
func fileName(file string) error {
	if !strings.HasSuffix(file, ".yaml") || file != filepath.Base(file) || strings.HasPrefix(file, ".") || strings.ContainsAny(file, `/\`) {
		return fmt.Errorf("%w: %q", local.ErrNotFound, file)
	}
	return nil
}

// parse reads an agent's file, resolved over its template as the node loads
// it; the templates are read afresh, so one added since start counts.
func (f *profileFiles) parse(b []byte) (core.Profile, error) {
	templates, err := config.LoadTemplates(f.templates)
	if err != nil {
		return core.Profile{}, fmt.Errorf("%w: %v", local.ErrInvalid, err)
	}
	p, err := config.ParseAgent(b, templates, f.orch)
	if err == nil && f.check != nil {
		err = f.check(p)
	}
	if err != nil {
		return core.Profile{}, fmt.Errorf("%w: %v", local.ErrInvalid, err)
	}
	return p, nil
}

// view is a profile file as the UI lists it, read with f.mu held.
func (f *profileFiles) view(file string, b []byte) local.ProfileJSON {
	v := local.ProfileJSON{File: file, Tags: []string{}}
	p, err := f.parse(b)
	if err != nil {
		v.Status, v.Error = local.ProfileInvalid, strings.TrimPrefix(err.Error(), local.ErrInvalid.Error()+": ")
		return v
	}
	v.Name, v.Backend = p.Name, p.Backend
	if in, err := config.ParseInstance(b); err == nil {
		v.Template = in.Profile
	}
	if p.Tags != nil {
		v.Tags = slices.Clone(p.Tags)
	}
	running, state, ok := f.reg.Lookup(p.Name)
	v.Running = ok && state == core.Running
	switch pending, isPending := f.pending[p.Name]; {
	case ok && reflect.DeepEqual(running, p):
		v.Status = local.ProfileLoaded
	case isPending && reflect.DeepEqual(pending, p):
		v.Status = local.ProfileRestart
	default:
		v.Status = local.ProfileNotApplied
	}
	return v
}

func (f *profileFiles) List() ([]local.ProfileJSON, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	files, err := filepath.Glob(filepath.Join(f.dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	out := []local.ProfileJSON{}
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		out = append(out, f.view(filepath.Base(path), b))
	}
	return out, nil
}

func (f *profileFiles) Get(file string) (local.ProfileFileJSON, error) {
	if err := fileName(file); err != nil {
		return local.ProfileFileJSON{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := os.ReadFile(filepath.Join(f.dir, file))
	if errors.Is(err, os.ErrNotExist) {
		return local.ProfileFileJSON{}, fmt.Errorf("%w: %q", local.ErrNotFound, file)
	}
	if err != nil {
		return local.ProfileFileJSON{}, err
	}
	return local.ProfileFileJSON{ProfileJSON: f.view(file, b), Text: string(b)}, nil
}

// AgentTemplates are the template each agent file names, by agent: read
// from the file alone, so an agent whose file would not be saved as it is now
// still shows the template it runs on.
func (f *profileFiles) AgentTemplates() (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	files, err := filepath.Glob(filepath.Join(f.dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if in, err := config.ParseInstance(b); err == nil && in.Name != "" {
			out[in.Name] = in.Profile
		}
	}
	return out, nil
}

// Templates lists the templates, each read on its own, so one that would not
// load is shown with why rather than hiding the others.
func (f *profileFiles) Templates() ([]local.TemplateJSON, error) {
	files, err := filepath.Glob(filepath.Join(f.templates, "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	out := make([]local.TemplateJSON, 0, len(files))
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		out = append(out, templateView(strings.TrimSuffix(filepath.Base(file), ".yaml"), b))
	}
	return out, nil
}

// Template reads one template with its text.
func (f *profileFiles) Template(name string) (local.TemplateFileJSON, error) {
	if err := fileName(name + ".yaml"); err != nil {
		return local.TemplateFileJSON{}, err
	}
	b, err := os.ReadFile(filepath.Join(f.templates, name+".yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return local.TemplateFileJSON{}, fmt.Errorf("%w: template %q", local.ErrNotFound, name)
	}
	if err != nil {
		return local.TemplateFileJSON{}, err
	}
	return local.TemplateFileJSON{TemplateJSON: templateView(name, b), Text: string(b)}, nil
}

func templateView(name string, b []byte) local.TemplateJSON {
	t, err := config.ParseTemplate(b)
	if err != nil {
		return local.TemplateJSON{Name: name, Error: err.Error()}
	}
	_, drafts := transcriptsOf(backends.Table())(t.Backend, "/")
	return local.TemplateJSON{Name: name, Backend: t.Backend, Account: t.Account, Drafts: drafts}
}

func (f *profileFiles) Create(text string) (local.ProfileJSON, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, err := f.parse([]byte(text))
	if err != nil {
		return local.ProfileJSON{}, err
	}
	file := p.Name + ".yaml"
	if _, err := os.Stat(filepath.Join(f.dir, file)); err == nil {
		return local.ProfileJSON{}, fmt.Errorf("%w: a profile file %s", local.ErrExists, file)
	}
	if err := f.nameFree(p.Name, ""); err != nil {
		return local.ProfileJSON{}, err
	}
	if err := os.MkdirAll(f.dir, 0o755); err != nil {
		return local.ProfileJSON{}, err
	}
	if err := writeFile(filepath.Join(f.dir, file), []byte(text), 0o644); err != nil {
		return local.ProfileJSON{}, err
	}
	if err := f.apply(p); err != nil {
		return local.ProfileJSON{}, err
	}
	return f.view(file, []byte(text)), nil
}

func (f *profileFiles) Save(file, text string) (local.ProfileJSON, error) {
	if err := fileName(file); err != nil {
		return local.ProfileJSON{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	path := filepath.Join(f.dir, file)
	old, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return local.ProfileJSON{}, fmt.Errorf("%w: %q", local.ErrNotFound, file)
	}
	if err != nil {
		return local.ProfileJSON{}, err
	}
	p, err := f.parse([]byte(text))
	if err != nil {
		return local.ProfileJSON{}, err
	}
	// A profile keeps its agent's name: a new name is a new agent, made as a
	// new profile, and the old agent is left as it is.
	if before, err := f.parse(old); err == nil && before.Name != p.Name {
		return local.ProfileJSON{}, fmt.Errorf("%w: this file defines agent %q; a new name is a new profile", local.ErrInvalid, before.Name)
	} else if err != nil {
		if err := f.nameFree(p.Name, file); err != nil {
			return local.ProfileJSON{}, err
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		return local.ProfileJSON{}, err
	}
	if err := writeFile(path, []byte(text), info.Mode().Perm()); err != nil {
		return local.ProfileJSON{}, err
	}
	if err := f.apply(p); err != nil {
		return local.ProfileJSON{}, err
	}
	return f.view(file, []byte(text)), nil
}

// ChangeTags rewrites the tags in agent name's file, keeping the rest of it,
// held to the same checks as a save from the UI, and returns the agent as the
// file now defines it (ADR-0068 point 7). A profile saved while the agent ran
// and still waiting for it to stop is what the file holds, so it takes the
// change too. Putting the tags on the running agent is the caller's.
func (f *profileFiles) ChangeTags(name string, add, remove []string) (core.Profile, error) {
	return f.rewrite(name, func(b []byte) ([]byte, error) { return config.ChangeAgentTags(b, add, remove) })
}

// SetMode sets the permission mode in name's agent file (ADR-0094 point 6),
// keeping the rest of it, and returns the agent as the file now defines it.
func (f *profileFiles) SetMode(name string, mode core.Mode) (core.Profile, error) {
	return f.rewrite(name, func(b []byte) ([]byte, error) { return config.SetAgentMode(b, mode) })
}

// rewrite changes the agent file that defines name with change, and returns
// the agent as the file now defines it.
func (f *profileFiles) rewrite(name string, change func([]byte) ([]byte, error)) (core.Profile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	files, err := filepath.Glob(filepath.Join(f.dir, "*.yaml"))
	if err != nil {
		return core.Profile{}, err
	}
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			return core.Profile{}, err
		}
		if in, err := config.ParseInstance(b); err != nil || in.Name != name {
			continue
		}
		nb, err := change(b)
		if err != nil {
			return core.Profile{}, fmt.Errorf("%w: %s: %v", local.ErrInvalid, filepath.Base(path), err)
		}
		p, err := f.parse(nb)
		if err != nil {
			return core.Profile{}, err
		}
		info, err := os.Stat(path)
		if err != nil {
			return core.Profile{}, err
		}
		if err := writeFile(path, nb, info.Mode().Perm()); err != nil {
			return core.Profile{}, err
		}
		if _, ok := f.pending[name]; ok {
			f.pending[name] = p
		}
		return p, nil
	}
	return core.Profile{}, fmt.Errorf("%w: no agent file defines %q", local.ErrNotFound, name)
}

// nameFree refuses a name another profile file, or an agent the node runs,
// already has; except names the file being saved.
func (f *profileFiles) nameFree(name, except string) error {
	files, err := filepath.Glob(filepath.Join(f.dir, "*.yaml"))
	if err != nil {
		return err
	}
	for _, path := range files {
		if filepath.Base(path) == except {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if p, err := f.parse(b); err == nil && p.Name == name {
			return fmt.Errorf("%w: agent %q is defined in %s", local.ErrExists, name, filepath.Base(path))
		}
	}
	if _, _, ok := f.reg.Lookup(name); ok {
		if _, temp := f.reg.TempOf(name); temp {
			return fmt.Errorf("%w: a temporary agent is named %q", local.ErrExists, name)
		}
	}
	return nil
}

// apply puts p into the node: a new agent is added stopped, a stopped one
// takes p at once, and a running one keeps its profile until it stops, when
// takePending hands p over.
func (f *profileFiles) apply(p core.Profile) error {
	if f.loginChange != nil {
		return f.loginChange(p, func() error { return f.install(p) })
	}
	return f.install(p)
}

func (f *profileFiles) install(p core.Profile) error {
	_, state, ok := f.reg.Lookup(p.Name)
	switch {
	case !ok:
		delete(f.pending, p.Name)
		return f.reg.Add(p)
	case state == core.Running:
		f.pending[p.Name] = p
		return nil
	default:
		delete(f.pending, p.Name)
		return f.reg.Replace(p)
	}
}

// takePending is a profile saved while the agent ran, now that it has
// stopped, and forgets it.
func (f *profileFiles) takePending(name string) (core.Profile, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pending[name]
	delete(f.pending, name)
	return p, ok
}

// writeFile replaces path with b whole: a reader sees the old file or the new
// one, never part of either.
func writeFile(path string, b []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

var (
	draftName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

// Draft is a new profile's starting text: commented, with the transcript where
// its template's backend writes it for that working directory. It is checked as
// a saved profile would be, so it is one the node would load.
func (f *profileFiles) Draft(d local.ProfileDraftJSON) (string, error) {
	switch {
	case !draftName.MatchString(d.Name):
		return "", fmt.Errorf("%w: name %q must be lowercase letters, digits, '-' or '_'", local.ErrInvalid, d.Name)
	case d.Workdir != "" && (!filepath.IsAbs(d.Workdir) || filepath.Clean(d.Workdir) != d.Workdir):
		return "", fmt.Errorf("%w: workdir must be an absolute path", local.ErrInvalid)
	case d.Model != "":
		return "", fmt.Errorf("%w: a model belongs to a template, not an agent: choose the template that runs the model", local.ErrInvalid)
	}
	template, backendName, err := f.draftTemplate(d.Profile)
	if err != nil {
		return "", err
	}
	for _, t := range d.Tags {
		if !draftName.MatchString(t) {
			return "", fmt.Errorf("%w: tag %q must be lowercase letters, digits, '-' or '_'", local.ErrInvalid, t)
		}
	}
	// Every agent belongs to a person (ADR-0078): the node's owner, whom the
	// operator acts for, and carries their name as its owner tag.
	user := f.orch.Owner
	if user == "" {
		return "", fmt.Errorf("%w: every agent belongs to a person, and the node has no owner to make it belong to: set owner in the config", local.ErrInvalid)
	}
	tags := d.Tags
	if !slices.Contains(tags, user) {
		tags = append(slices.Clone(tags), user)
	}
	q := func(s string) string {
		b, _ := yaml.Marshal(s)
		return strings.TrimSpace(string(b))
	}
	text := "# " + d.Name + ": an agent run on template " + template + ".\n" +
		"name: " + d.Name + "\n" +
		"profile: " + template + "\n" +
		"user: " + user + "\n" +
		"tags: [" + strings.Join(tags, ", ") + "]\n"
	if d.Workdir != "" {
		transcript, ok := f.transcripts(backendName, d.Workdir)
		if !ok {
			return "", fmt.Errorf("%w: the node cannot tell where %s keeps transcripts", local.ErrInvalid, backendName)
		}
		text += "workdir: " + q(d.Workdir) + "\n" +
			"transcript:\n" +
			"  path: " + q(transcript) + "\n"
	}
	p, err := f.parse([]byte(text))
	if err != nil {
		return "", err
	}
	if account, ok := f.orch.Account(p.Account); ok && account.LoginOwner == user {
		text += "# This agent uses a private login by default. Uncomment only if you trust\n" +
			"# it to read and change the service user's login, settings and history.\n" +
			"# share_login: true\n"
	}
	return text, nil
}

// draftTemplate is the template a draft runs on, and its backend: the one
// named, whose backend's adapter can tell where an agent's transcripts are
// kept, or the node's only such template.
func (f *profileFiles) draftTemplate(name string) (string, string, error) {
	templates, err := config.LoadTemplates(f.templates)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", local.ErrInvalid, err)
	}
	drafts := func(t core.Profile) bool {
		_, ok := f.transcripts(t.Backend, "/")
		return ok
	}
	if name != "" {
		t, ok := templates[name]
		switch {
		case !ok:
			return "", "", fmt.Errorf("%w: profile %q is no template on this node", local.ErrInvalid, name)
		case !drafts(t):
			return "", "", fmt.Errorf("%w: template %q runs %s, which the node cannot make an agent file for", local.ErrInvalid, name, t.Backend)
		}
		return name, t.Backend, nil
	}
	var can []string
	for n, t := range templates {
		if drafts(t) {
			can = append(can, n)
		}
	}
	sort.Strings(can)
	switch len(can) {
	case 1:
		return can[0], templates[can[0]].Backend, nil
	case 0:
		return "", "", fmt.Errorf("%w: the node has no template in its profiles directory that it can make an agent from", local.ErrInvalid)
	}
	return "", "", fmt.Errorf("%w: the node has several templates to make an agent from (%s): name the one to use", local.ErrInvalid, strings.Join(can, ", "))
}

// transcriptsOf is where each backend in table keeps an agent's transcripts,
// for the node user.
func transcriptsOf(table backend.Table) func(name, workdir string) (string, bool) {
	return func(name, workdir string) (string, bool) {
		tr, ok := table[name].(backend.Transcripter)
		if !ok {
			return "", false
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		return tr.TranscriptDir(home, workdir), true
	}
}

// configuredIn reports whether an agent is one the operator's profiles define,
// those added from the management UI after start included, and never a
// temporary agent.
func configuredIn(reg *registry.Registry) func(string) bool {
	return func(name string) bool {
		_, _, ok := reg.Lookup(name)
		_, temp := reg.TempOf(name)
		return ok && !temp
	}
}
