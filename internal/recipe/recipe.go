// Package recipe loads the recipes temporary agents are spawned from
// (ADR-0006 point 5). A recipe is data: a profile, a workdir source and a tool
// set, in a YAML file under the recipes directory.
//
// A recipe's startup command comes from whoever wrote it and is run in a
// terminal when the agent spawns, exactly like a profile's. Use recipes only
// from a repository you trust.
package recipe

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/shell"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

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

// Recipe is one recipe file.
type Recipe struct {
	loader config.Loader
	// Name is the recipe's name; it must equal the file's name without .yaml.
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	// Profile is the template the agents spawned from the recipe run on
	// (ADR-0065 point 7), held to a template's rules: nothing of one agent's
	// own. Its startup command may use the placeholders {name}, {workdir} and
	// {tools}.
	Profile core.Profile `yaml:"profile"`
	// Tags are the tags each agent spawned from the recipe carries, before a
	// spawn's extra tags.
	Tags []string `yaml:"tags"`
	// Transcript is where a spawned agent's transcript is. Its path may use the
	// placeholders; empty is derived from the workdir by the backend.
	Transcript struct {
		Path string `yaml:"path"`
	} `yaml:"transcript"`
	Levels        core.Levels     `yaml:"levels"`
	Budget        core.BudgetRule `yaml:"budget"`
	MessagePrefix string          `yaml:"message_prefix"`
	// CompactPolicy is when each agent spawned from the recipe is compacted
	// (ADR-0069 point 2); none never compacts it.
	CompactPolicy core.CompactPolicy `yaml:"compact_policy"`
	// Account overrides the template's account, when set.
	Account    string `yaml:"account"`
	ShareLogin bool   `yaml:"share_login,omitempty"`
	// Workdir says where the agent's isolated workdir comes from.
	Workdir Workdir `yaml:"workdir"`
	// Tools is the tool set the agent may use. It reaches the startup command
	// as {tools}, comma-separated and shell-quoted; whether the backend honours
	// it is the startup command's business, and the gate (ADR-0004) still
	// decides every action.
	Tools []string `yaml:"tools"`
}

// Workdir is a recipe's workdir source: exactly one of Git and Files.
type Workdir struct {
	Git *Git `yaml:"git"`
	// Files are pushed files, path to content.
	Files map[string]string `yaml:"files"`
}

// Git is a git clone source.
type Git struct {
	URL string `yaml:"url"`
	Ref string `yaml:"ref"`
	// Dir is the directory inside the working directory the repository is
	// cloned into; empty is the working directory itself.
	Dir string `yaml:"dir"`
}

// AccountName is the account a spawn draws on: the recipe's own, or else its
// template's.
func (r Recipe) AccountName() string {
	if r.Account != "" {
		return r.Account
	}
	return r.Profile.Account
}

// Source returns the workdir source in the form the provisioner takes.
func (r Recipe) Source() workdir.Source {
	var src workdir.Source
	if r.Workdir.Git != nil {
		src.Git = &workdir.Git{URL: r.Workdir.Git.URL, Ref: r.Workdir.Git.Ref, Dir: r.Workdir.Git.Dir}
	}
	if r.Workdir.Files != nil {
		src.Files = make(map[string][]byte, len(r.Workdir.Files))
		for k, v := range r.Workdir.Files {
			src.Files[k] = []byte(v)
		}
	}
	return src
}

// Locator says where a backend writes the transcripts of agent p's sessions,
// for a transcript format; ok is false for a format it does not know.
type Locator func(format string, p core.Profile) (path string, ok bool)

// Instantiate returns the profile of an agent named name, running in workdir.
// The result is a complete profile that passes the same checks as one in the
// profiles directory.
func (r Recipe) Instantiate(name, workdir string, locate Locator) (core.Profile, error) {
	p := r.Profile
	// The recipe is shared by every spawn from it: nothing a profile holds by
	// reference may point back into it.
	p.Tags = slices.Clone(r.Tags)
	p.Levels = maps.Clone(r.Levels)
	p.Inherit = slices.Clone(r.Profile.Inherit)
	p.Tools = r.Profile.Tools.Clone()
	p.Transcript.Path = r.Transcript.Path
	p.Budget, p.MessagePrefix, p.CompactPolicy = r.Budget, r.MessagePrefix, r.CompactPolicy
	p.Account = r.AccountName()
	p.Name = name
	p.Workdir = workdir
	// Backend checks must see the same workdir provenance at load and spawn.
	p.Provisioned = true
	p.RecipeLogin = r.ShareLogin
	if r.ShareLogin {
		if p.Account == "" || r.Transcript.Path != "" {
			return core.Profile{}, errors.New("share_login requires a named account and a derived transcript path")
		}
		if g := r.Workdir.Git; g != nil && (g.Dir == "" || filepath.Clean(g.Dir) == "." || strings.HasPrefix(filepath.Clean(g.Dir), ".")) {
			return core.Profile{}, errors.New("share_login requires a checkout in a non-hidden subdirectory")
		}
	}

	cmdVars := map[string]string{"name": shell.Quote(name), "workdir": shell.Quote(workdir), "tools": shell.Quote(strings.Join(r.Tools, ","))}
	rawVars := map[string]string{"name": name, "workdir": workdir, "tools": strings.Join(r.Tools, ",")}
	p.Startup.Command = substitute(p.Startup.Command, cmdVars)
	p.Transcript.Path = substitute(p.Transcript.Path, rawVars)
	if p.Transcript.Path == "" && locate != nil {
		if path, ok := locate(p.Transcript.Format, p); ok {
			p.Transcript.Path = path
		}
	}
	if p.Transcript.Path == "" {
		return core.Profile{}, fmt.Errorf("recipe %q: no transcript.path, and the backend cannot locate one for format %q", r.Name, p.Transcript.Format)
	}
	if err := r.loader.ValidateProfile(p); err != nil {
		return core.Profile{}, fmt.Errorf("recipe %q: profile: %w", r.Name, err)
	}
	return p, nil
}

// Check reports whether the recipe is well formed. It does not touch the file
// system or the network.
func (r Recipe) Check() error {
	if !namePattern.MatchString(r.Name) {
		return fmt.Errorf("name %q must be lowercase letters, digits, '-' or '_'", r.Name)
	}
	if err := config.CheckTemplate(r.Profile); err != nil {
		return fmt.Errorf("profile: %w", err)
	}
	for _, s := range []string{r.Profile.Startup.Command, r.Transcript.Path} {
		for _, m := range placeholders(s) {
			switch word := s[m[2]:m[3]]; word {
			case "name", "workdir", "tools":
			default:
				return fmt.Errorf("unknown placeholder {%s} (known: {name}, {workdir}, {tools})", word)
			}
		}
	}
	for _, t := range r.Tools {
		if t == "" || strings.ContainsAny(t, ",\n\r\x00") {
			return fmt.Errorf("tool %q must be non-empty with no comma or line break", t)
		}
	}
	if err := workdir.Validate(r.Source()); err != nil {
		return fmt.Errorf("workdir: %w", err)
	}
	// Instantiate against stand-ins, so the profile is held to the same rules
	// here as at spawn, and a bad recipe fails when it is loaded.
	_, err := r.Instantiate("check", "/check", func(string, core.Profile) (string, bool) { return "/check/transcript", true })
	return err
}

// CheckWith holds the recipe's profile, instantiated against stand-ins, to
// check: the node's own checks, which a recipe file alone cannot know.
func (r Recipe) CheckWith(check func(core.Profile) error) error {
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

// Parse reads and checks the recipe file at path.
func Parse(path string) (Recipe, error) { return parseWithLoader(path, config.Loader{}) }

func parseWithLoader(path string, loader config.Loader) (Recipe, error) {
	var r Recipe
	r.loader = loader
	if err := config.DecodeFile(path, &r); err != nil {
		return Recipe{}, err
	}
	if stem := strings.TrimSuffix(filepath.Base(path), ".yaml"); r.Name != stem {
		return Recipe{}, fmt.Errorf("%s: name %q must match the file name %q", path, r.Name, stem)
	}
	if err := r.Check(); err != nil {
		return Recipe{}, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

// Set is the recipes found under one directory, and the files under it that
// gave no recipe.
type Set struct {
	byName map[string]Recipe
	paths  map[string]string
	failed []Failure
}

// Failure is a recipe file left out of a set, and why. Err names the file.
type Failure struct {
	Path string
	Err  error
}

// Failed returns the files left out of the set, in the order they were found.
func (s *Set) Failed() []Failure { return slices.Clone(s.failed) }

// Err joins the reasons the set left a file out, or is nil when it left none.
func (s *Set) Err() error {
	errs := make([]error, 0, len(s.failed))
	for _, f := range s.failed {
		errs = append(errs, f.Err)
	}
	return errors.Join(errs...)
}

// fail leaves the file at path out of the set; err names the file.
func (s *Set) fail(path string, err error) {
	s.failed = append(s.failed, Failure{Path: path, Err: err})
}

// Drop holds every recipe in the set to check and leaves out each that fails,
// recording its file as a failure, so the rest stay usable.
func (s *Set) Drop(check func(core.Profile) error) {
	for _, n := range s.Names() {
		if err := s.byName[n].CheckWith(check); err != nil {
			s.fail(s.paths[n], fmt.Errorf("%s: %w", s.paths[n], err))
			delete(s.byName, n)
			delete(s.paths, n)
		}
	}
}

// Get returns the named recipe.
func (s *Set) Get(name string) (Recipe, bool) {
	r, ok := s.byName[name]
	return r, ok
}

// Names returns every recipe name, sorted.
func (s *Set) Names() []string {
	out := make([]string, 0, len(s.byName))
	for n := range s.byName {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Path returns the file a recipe was loaded from.
func (s *Set) Path(name string) string { return s.paths[name] }

// CheckWith holds every recipe in the set to check, naming the file of the
// first that fails.
func (s *Set) CheckWith(check func(core.Profile) error) error {
	for _, n := range s.Names() {
		if err := s.byName[n].CheckWith(check); err != nil {
			return fmt.Errorf("%s: %w", s.paths[n], err)
		}
	}
	return nil
}

// LoadDir loads every recipe in dir: *.yaml files directly in it, and in each
// directory in it. Directories whose name starts with
// '.' are skipped. A directory that does not exist holds no recipes. A file
// that does not parse is left out and recorded as a failure, and so is every
// file of a name used twice, so a broken or ambiguous recipe never hides the
// others and is never silently dropped. Only a directory that cannot be read
// fails the load.
func LoadDir(dir string) (*Set, error) { return LoadDirWithLoader(dir, config.Loader{}) }

// LoadDirWithLoader validates recipes with the adapters used to instantiate them.
func LoadDirWithLoader(dir string, loader config.Loader) (*Set, error) {
	s := &Set{byName: make(map[string]Recipe), paths: make(map[string]string)}
	files, err := config.RecipeFiles(dir)
	if err != nil {
		return nil, err
	}
	twice := map[string]string{}
	for _, f := range files {
		r, err := parseWithLoader(f, loader)
		if err != nil {
			s.fail(f, err)
			continue
		}
		if first, dup := twice[r.Name]; dup {
			s.fail(f, fmt.Errorf("%s: recipe %q already defined in %s", f, r.Name, first))
			continue
		}
		if prev, dup := s.paths[r.Name]; dup {
			s.fail(prev, fmt.Errorf("%s: recipe %q also defined in %s", prev, r.Name, f))
			s.fail(f, fmt.Errorf("%s: recipe %q already defined in %s", f, r.Name, prev))
			twice[r.Name] = prev
			delete(s.byName, r.Name)
			delete(s.paths, r.Name)
			continue
		}
		s.byName[r.Name] = r
		s.paths[r.Name] = f
	}
	return s, nil
}
