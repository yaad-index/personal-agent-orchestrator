package config

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// A profile is a template and an agent is an instance of one, never the same
// record (ADR-0065 point 5). A template, a file in the profiles directory named
// by its file, holds how to run a backend; an instance, a file in the agents
// directory, names one template and carries what is the agent's own. Loading
// resolves each instance over its template into the core.Profile the rest of
// pao runs.

// Instance is an agent: an instance of one template, with what is its own.
type Instance struct {
	// Name addresses exactly one agent.
	Name string `yaml:"name"`
	// Profile names the template the agent runs on: a file in the profiles
	// directory, without .yaml.
	Profile string `yaml:"profile"`
	Workdir string `yaml:"workdir"`
	// Tags are the agent's tags, capability and identity alike.
	Tags []string `yaml:"tags"`
	// User is the human subject the agent belongs to (ADR-0058 point 6).
	User string `yaml:"user"`
	// Account overrides the template's account, when set.
	Account string `yaml:"account"`
	// ShareLogin selects the account owner's native login for this agent.
	// An account alone shares only the budget and workspace selection.
	ShareLogin bool `yaml:"share_login,omitempty"`
	// Transcript is where the agent's transcript is: its path depends on the
	// agent's working directory, so it is the agent's own.
	Transcript struct {
		Path string `yaml:"path"`
	} `yaml:"transcript"`
	LogChannel    string          `yaml:"log_channel"`
	MessagePrefix string          `yaml:"message_prefix"`
	Levels        core.Levels     `yaml:"levels"`
	Budget        core.BudgetRule `yaml:"budget"`
	// CompactPolicy is when the agent is compacted (ADR-0069 point 2); none
	// never compacts it.
	CompactPolicy core.CompactPolicy `yaml:"compact_policy"`
	// Mode is the agent's permission mode (ADR-0094); none leaves it to its
	// tags, and with none there either it asks.
	Mode core.Mode `yaml:"mode"`
	// Unconfined runs the agent outside the sandbox; every other agent is
	// sandboxed, and not started on a node that cannot sandbox it.
	Unconfined bool `yaml:"unconfined,omitempty"`
}

// ErrLegacyProfile is a profile that still holds an agent's identity, from
// before profiles and agents were separate (ADR-0065 point 5).
var ErrLegacyProfile = errors.New("holds an agent (a name, tags, a workdir, a user or another agent's own setting), not a template: profiles and agents are now separate files (ADR-0065)")

// instanceFields reports which of an agent's own settings p carries, by their
// names in a file.
func instanceFields(p core.Profile) []string {
	var out []string
	add := func(set bool, name string) {
		if set {
			out = append(out, name)
		}
	}
	add(p.Name != "", "name")
	add(len(p.Tags) > 0, "tags")
	add(p.Workdir != "", "workdir")
	add(p.User != "", "user")

	add(p.LogChannel != "", "log_channel")

	add(p.Mode != "", "mode")
	add(p.Unconfined, "unconfined")
	return out
}

// ParseTemplate reads a template: a profile with nothing of any one agent's in
// it. One that still holds an agent is ErrLegacyProfile.
func ParseTemplate(b []byte) (core.Profile, error) { return Loader{}.ParseTemplate(b) }

func (ld Loader) ParseTemplate(b []byte) (core.Profile, error) {
	// An instance has a directory path. A template can only specify a source.
	// Normalize the two overloaded keys before strict decoding.
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return core.Profile{}, err
	}
	if len(doc.Content) > 0 && doc.Content[0].Kind == yaml.MappingNode {
		fields := doc.Content[0].Content
		for i := 0; i < len(fields); i += 2 {
			key, value := fields[i], fields[i+1]
			if key.Value == "workdir" && value.Kind == yaml.MappingNode {
				key.Value = "workdir_source"
			}
			if key.Value == "tools" && value.Kind == yaml.SequenceNode {
				key.Value = "launch_tools"
			}
		}
		data, err := yaml.Marshal(&doc)
		if err != nil {
			return core.Profile{}, err
		}
		b = data
	}
	var p core.Profile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil {
		return core.Profile{}, errors.New(strings.TrimSpace(err.Error()))
	}
	if err := CheckTemplate(p); err != nil {
		return core.Profile{}, err
	}
	if err := checkPrompts(p); err != nil {
		return core.Profile{}, err
	}
	if err := checkInstructions(p); err != nil {
		return core.Profile{}, err
	}
	if err := ld.checkCompactHowTo(p); err != nil {
		return core.Profile{}, err
	}
	return p, nil
}

// CheckTemplate refuses a template that carries anything of one agent's own:
// ErrLegacyProfile, naming what it carries.
func CheckTemplate(p core.Profile) error {
	if own := instanceFields(p); len(own) > 0 {
		return fmt.Errorf("%w (it sets %s)", ErrLegacyProfile, strings.Join(own, ", "))
	}
	return nil
}

// ParseInstance reads an agent's file.
func ParseInstance(b []byte) (Instance, error) {
	var in Instance
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&in); err != nil {
		return Instance{}, errors.New(strings.TrimSpace(err.Error()))
	}
	if in.Profile == "" {
		return Instance{}, errors.New("profile is required: the template the agent runs on")
	}
	return in, nil
}

// Resolve is the agent as it runs: its template, with the agent's own settings
// over it.
func (in Instance) Resolve(t core.Profile) core.Profile {
	p := t

	p.LoginOwner = ""
	p.Name, p.Tags, p.Workdir, p.User = in.Name, in.Tags, in.Workdir, in.User
	p.Transcript.Path = in.Transcript.Path
	p.LogChannel, p.MessagePrefix, p.Levels, p.Budget = in.LogChannel, in.MessagePrefix, in.Levels, in.Budget
	p.CompactPolicy, p.Mode, p.Unconfined = in.CompactPolicy, in.Mode, in.Unconfined
	if in.Account != "" {
		p.Account = in.Account
	}
	return p
}

// Templates are the node's templates by name.
type Templates map[string]core.Profile

// LoadTemplates reads every template in dir, each named by its file.
func LoadTemplates(dir string) (Templates, error) { return Loader{}.LoadTemplates(dir) }

func (ld Loader) LoadTemplates(dir string) (Templates, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	out := Templates{}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		if !namePattern.MatchString(name) {
			return nil, fmt.Errorf("%s: a template is named by its file: lowercase letters, digits, '-' or '_'", f)
		}
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		t, err := ld.ParseTemplate(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		out[name] = t
	}
	return out, nil
}

// resolveHome is side-effect free. Keep older profiles with an explicit
// transcript and no workdir unchanged. Use a single alphanumeric path
// component so backends that fold punctuation keep distinct transcripts.
func (ld Loader) resolveHome(o Orchestrator, p *core.Profile) error {
	tr, ok := ld.Drivers()[p.Backend].(backend.Transcripter)
	if !ok || tr.TranscriptFormat() != p.Transcript.Format {
		return nil
	}
	if p.Transcript.Path != "" {
		// A stored path under the user's shared Claude Code home is where the
		// harness no longer writes: derive the agent's own path in its place when
		// it has a clean absolute workdir. Otherwise keep it, so the backend's
		// check refuses it rather than pao reading the shared home.
		if p.Workdir == "" || !filepath.IsAbs(p.Workdir) || filepath.Clean(p.Workdir) != p.Workdir {
			return nil
		}
		home, err := os.UserHomeDir()
		if err != nil || !underSharedHome(home, p.Transcript.Path) {
			return nil
		}
		p.Transcript.Path = tr.TranscriptDir(home, *p)
		return nil
	}
	if p.Workdir == "" {
		if !filepath.IsAbs(o.StateDir) {
			return errors.New("assigning an agent home requires an absolute state_dir")
		}
		id := sha256.Sum256([]byte(p.User + "\x00" + p.Name))
		p.Workdir = filepath.Join(o.StateDir, "homes", fmt.Sprintf("%x", id))
		p.AssignedHome = true
	}
	if !filepath.IsAbs(p.Workdir) || filepath.Clean(p.Workdir) != p.Workdir {
		return errors.New("deriving transcript.path requires a clean absolute workdir")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	p.Transcript.Path = tr.TranscriptDir(home, *p)
	return nil
}

// underSharedHome reports whether path is inside the user's own Claude Code
// projects directory.
func underSharedHome(home, path string) bool {
	rel, err := filepath.Rel(filepath.Join(home, ".claude", "projects"), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ParseAgent reads an agent's file and resolves it over its template, checked
// as the node checks an agent it is about to run.
func ParseAgent(b []byte, templates Templates, o Orchestrator) (core.Profile, error) {
	return Loader{}.ParseAgent(b, templates, o)
}

func (ld Loader) ParseAgent(b []byte, templates Templates, o Orchestrator) (core.Profile, error) {
	in, err := ParseInstance(b)
	if err != nil {
		return core.Profile{}, err
	}
	t, ok := templates[in.Profile]
	if !ok {
		return core.Profile{}, fmt.Errorf("profile %q is no template in the profiles directory", in.Profile)
	}
	p := o.withWorkspace(in.Resolve(t))
	p.TemplateName = in.Profile
	if in.ShareLogin {
		account, ok := o.Account(p.Account)
		if !ok || account.LoginOwner == "" || account.LoginOwner != p.User {
			return core.Profile{}, errors.New("share_login requires an account with login_owner matching the agent user")
		}
		p.LoginOwner = account.LoginOwner
	}
	if err := ld.resolveHome(o, &p); err != nil {
		return core.Profile{}, err
	}
	if err := ld.checkProfile(p, o); err != nil {
		return core.Profile{}, err
	}
	if err := ld.checkUnconfined(p); err != nil {
		return core.Profile{}, err
	}
	if p.User == "" {
		// Every agent belongs to a person (ADR-0078).
		return core.Profile{}, errors.New("user is required: every agent belongs to a person; add user: with the person it belongs to, and their name as its owner tag")
	}
	return p, nil
}

// CheckOwnerTag checks an agent's owner tag against its user: (ADR-0065 point
// 6). A tag equal to its user: or to any human subject's name is an owner tag;
// an agent carries at most one, exactly one when it has a user:, that one equal
// to its user:, and none when it has no user:.
func CheckOwnerTag(p core.Profile, human func(string) bool) error {
	var owners []string
	for _, t := range p.Tags {
		if t == p.User || human(t) {
			owners = append(owners, t)
		}
	}
	switch {
	case len(owners) > 1:
		return fmt.Errorf("agent %q carries %d owner tags (%s): an agent belongs to at most one person", p.Name, len(owners), strings.Join(owners, ", "))
	case p.User == "" && len(owners) == 1:
		return fmt.Errorf("agent %q carries the owner tag %q but has no user:; set user: %s, or drop the tag", p.Name, owners[0], owners[0])
	case p.User != "" && len(owners) == 0:
		return fmt.Errorf("agent %q has user: %s but no owner tag; add the tag %q", p.Name, p.User, p.User)
	case p.User != "" && owners[0] != p.User:
		return fmt.Errorf("agent %q carries the owner tag %q but has user: %s; the two must name the same person", p.Name, owners[0], p.User)
	}
	return nil
}

// CheckUnconfined refuses an agent whose file sets unconfined, whose backend
// shuts a category it does not inherit out only in a sandboxed agent's
// namespace (ADR-0117 point 3). Every other agent is sandboxed, whatever its
// mode, and is not started where the node cannot sandbox it.
func (o Orchestrator) CheckUnconfined(p core.Profile) error { return Loader{}.checkUnconfined(p) }

func (ld Loader) checkUnconfined(p core.Profile) error {
	if !p.Unconfined {
		return nil
	}
	if err := ld.Drivers().CheckUnconfined(p); err != nil {
		return fmt.Errorf("it is set unconfined, and %w", err)
	}
	return nil
}
