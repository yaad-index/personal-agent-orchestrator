package daemon

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// CheckConfig loads the configuration at path and checks it whole, as `pao
// config check` does: its channels, the skills its agents' tags carry, its
// profiles and the secrets its agents would be given. It returns the notes the
// check makes beside it.
func CheckConfig(path string) (*config.Config, []string, error) {
	nb := compiledBackends()
	schema := nb.schema()
	schema.PersonalSkills = true
	return nb.checkSchema(path, schema)
}
func (nb nodeBackends) CheckConfig(path string) (*config.Config, []string, error) {
	return nb.checkSchema(path, nb.schema())
}
func (nb nodeBackends) checkSchema(path string, schema config.Schema) (*config.Config, []string, error) {
	cfg, err := schema.Check(path)
	if err != nil {
		return nil, nil, err
	}
	return nb.configNotes(cfg)
}

func (nb nodeBackends) schema() config.Schema {
	return config.Schema{
		Loader:    nb.Loader,
		Providers: builtin.CheckChannels,
		Trigger:   nb.checkTriggers,
		Injection: nb.CheckInjected,
	}
}

// checkLoaded checks a proposed edit against the same adapter schema.
func (nb nodeBackends) checkLoaded(path string, cfg *config.Config) (*config.Config, []string, error) {
	if err := nb.schema().CheckAdapters(path, cfg); err != nil {
		return nil, nil, err
	}
	return nb.configNotes(cfg)
}

func (nb nodeBackends) configNotes(cfg *config.Config) (*config.Config, []string, error) {
	notes, err := nb.profileNotes(cfg.Orchestrator, cfg.Profiles)
	if err != nil {
		return nil, nil, err
	}

	notes = append(notes, cfg.Orchestrator.Priorities.Notes()...)
	notes = append(notes, cfg.Orchestrator.UntaggedSecretNotes()...)
	notes = append(notes, trigger.TemplateNotes(cfg)...)
	return cfg, notes, nil
}

// ErrRestartOnly is why a reload is refused when what it changes includes a
// setting only a restart takes.
var ErrRestartOnly = errors.New("only a restart takes")

// RestartOnlyError is a reload refused because what it changes includes
// settings only a restart takes. It is ErrRestartOnly, and names them.
type RestartOnlyError struct {
	// Settings are the changed settings a reload cannot take.
	Settings []string
	// pre and post frame ErrRestartOnly's words: a setting only a restart
	// of pao takes, or one this node does not yet apply while it runs.
	pre, post string
}

func (e *RestartOnlyError) Error() string {
	return fmt.Sprintf("the configuration was not reloaded: it changes %s, which %s%s%s", strings.Join(e.Settings, ", "), e.pre, ErrRestartOnly, e.post)
}

// Unwrap makes the refusal ErrRestartOnly.
func (e *RestartOnlyError) Unwrap() error { return ErrRestartOnly }

// Reloaded is what a reload did.
type Reloaded struct {
	// Applied are the settings it changed; none when the file changed nothing.
	Applied []string
	// Notes are what the configuration's check says beside it.
	Notes []string
	// Mounts are the changes to running agents' mounts it made that wait
	// for each agent's next restart, a line each (ADR-0144).
	Mounts []string
}

// Reloader reads the configuration again and puts it in place of the one in
// effect, whole or not at all (ADR-0120 points 2 to 4).
type Reloader struct {
	nb nodeBackends
	// Path is the configuration file.
	Path string
	// Live holds the configuration in effect.
	Live *config.Live
	// Check is what the running node checks beyond the file, such as the
	// owner tags against the people it knows; nil checks nothing more.
	Check func(*config.Config) error
	// Applied is told of each configuration a reload put in effect, after it
	// is in effect, for what is made from the configuration once rather than
	// read at each use; nil tells nothing.
	Applied func(next *config.Config)
	// Unapplied are settings a reload may change that this node does not yet
	// put in effect while it runs: a reload that changes one is refused, as
	// one changing a restart-only setting is.
	Unapplied []string

	mu sync.Mutex
}

// Reload reads and checks the configuration, and puts it in effect. When it
// does not load, or changes a restart-only setting, nothing changes and the
// error says why.
func (r *Reloader) Reload() (Reloaded, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur := r.Live.Current()
	next, notes, err := r.nb.CheckConfig(r.Path)
	if err != nil {
		return Reloaded{}, fmt.Errorf("the configuration was not reloaded: %w", err)
	}
	if r.Check != nil {
		if err := r.Check(next); err != nil {
			return Reloaded{}, fmt.Errorf("the configuration was not reloaded: %w", err)
		}
	}
	d := config.Diff(cur, next)
	if len(d.RestartOnly) > 0 {
		return Reloaded{}, &RestartOnlyError{Settings: d.RestartOnly, post: " of pao"}
	}
	var unapplied []string
	for _, s := range d.Reloadable {
		if slices.Contains(r.Unapplied, s) {
			unapplied = append(unapplied, s)
		}
	}
	if len(unapplied) > 0 {
		return Reloaded{}, &RestartOnlyError{Settings: unapplied, pre: "on this node ", post: " for now"}
	}
	if d.Empty() {
		return Reloaded{Notes: notes}, nil
	}
	if !r.Live.Replace(cur, next) {
		return Reloaded{}, errors.New("the configuration was not reloaded: it changed while it was read; reload again")
	}
	if r.Applied != nil {
		r.Applied(next)
	}
	return Reloaded{Applied: d.Reloadable, Notes: notes}, nil
}

// reloadReport is what the operator is told of a reload that changed
// something (ADR-0120 point 6): what applies now, and that what an agent is
// started with waits for its next start.
func reloadReport(r Reloaded) string {
	out := "the configuration was reloaded: " + strings.Join(r.Applied, ", ") + " changed. " +
		"What is read at each call applies now; what an agent is started with applies at its next start."
	for _, m := range r.Mounts {
		out += "\n" + m
	}
	return out
}

// reloadAPI serves a reload to the management surface.
type reloadAPI func() (Reloaded, error)

func (f reloadAPI) Reload(context.Context) (apitypes.ReloadJSON, error) {
	r, err := f()
	return apitypes.ReloadJSON{Applied: r.Applied, Notes: r.Notes, Mounts: r.Mounts}, err
}

// CheckInjected reports an agent a profile starts whose tags give it two
// secrets for one variable: an agent its launch would refuse.
// Tags given at a spawn or granted later are checked when they are used.
func CheckInjected(cfg *config.Config) error { return compiledBackends().CheckInjected(cfg) }
func (nb nodeBackends) CheckInjected(cfg *config.Config) error {
	o := cfg.Orchestrator
	check := egress.InjectionCheck(nb.Loader, o)
	set, err := nb.profilesFor(cfg)
	if err != nil {
		return err
	}
	return set.CheckWith(check)
}

func (nb nodeBackends) profilesFor(cfg *config.Config) (*config.ProfileSet, error) {
	if cfg.Profiles != nil {
		return cfg.Profiles, nil
	}
	return nb.loadLaunchProfiles(cfg.Orchestrator)
}

func (nb nodeBackends) checkTriggers(cfg *config.Config) error {
	if len(cfg.TriggerFiles) == 0 {
		return nil
	}
	set, err := nb.profilesFor(cfg)
	if err != nil {
		return err
	}
	return trigger.CheckTemplates(cfg, func(name string) bool { _, ok := set.Get(name); return ok })
}
