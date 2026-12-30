package daemon

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// CheckConfig loads the configuration at path and checks it whole, as `pao
// config check` does: its channels, the skills its agents' tags carry, its
// profiles and the secrets its agents would be given. It returns the notes the
// check makes beside it.
func CheckConfig(path string) (*config.Config, []string, error) {
	return compiledBackends().CheckConfig(path)
}
func (nb nodeBackends) CheckConfig(path string) (*config.Config, []string, error) {
	cfg, err := nb.Load(path)
	if err != nil {
		return nil, nil, err
	}
	return nb.checkLoaded(path, cfg)
}

// checkLoaded also checks proposed edits, using the candidate loader for
// launch profiles so the running files need not be changed for validation.
func (nb nodeBackends) checkLoaded(path string, cfg *config.Config) (*config.Config, []string, error) {
	if err := nb.checkTriggers(cfg); err != nil {
		return nil, nil, err
	}
	if err := builtin.CheckChannels(path, cfg.Orchestrator); err != nil {
		return nil, nil, err
	}
	notes, err := nb.CheckLaunchProfiles(cfg.Orchestrator)
	if err != nil {
		return nil, nil, err
	}
	if err := nb.CheckInjected(cfg); err != nil {
		return nil, nil, err
	}
	notes = append(notes, cfg.Orchestrator.Priorities.Notes()...)
	notes = append(notes, cfg.Orchestrator.UntaggedSecretNotes()...)
	templates, err := nb.LoadTemplates(cfg.Orchestrator.ProfilesDir)
	if err != nil {
		return nil, nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(templates)) {
		if err := nb.checkProfile(templates[name]); err != nil {
			return nil, nil, fmt.Errorf("%s: template %q: %w", path, name, err)
		}
		if n := nb.ToolsNote(fmt.Sprintf("template %q", name), templates[name], cfg.Orchestrator); n != "" {
			notes = append(notes, n)
		}
	}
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

func (f reloadAPI) Reload(context.Context) (local.ReloadJSON, error) {
	r, err := f()
	return local.ReloadJSON{Applied: r.Applied, Notes: r.Notes, Mounts: r.Mounts}, err
}

// CheckInjected reports an agent a profile starts whose tags give it two
// secrets for one variable: an agent its launch would refuse.
// Tags given at a spawn or granted later are checked when they are used.
func CheckInjected(cfg *config.Config) error { return compiledBackends().CheckInjected(cfg) }
func (nb nodeBackends) CheckInjected(cfg *config.Config) error {
	o := cfg.Orchestrator
	check := egress.InjectionCheck(nb.Loader, o)
	set, err := nb.loadLaunchProfiles(o)
	if err != nil {
		return err
	}
	for _, n := range set.Names() {
		r, _ := set.Get(n)
		if err := r.CheckWith(check); err != nil {
			return fmt.Errorf("%s: %w", set.Path(n), err)
		}
	}
	return nil
}

func (nb nodeBackends) checkTriggers(cfg *config.Config) error {
	if len(cfg.TriggerFiles) == 0 {
		return nil
	}
	set, err := nb.loadLaunchProfiles(cfg.Orchestrator)
	if err != nil {
		return err
	}
	return trigger.CheckTemplates(cfg, func(name string) bool { _, ok := set.Get(name); return ok })
}
