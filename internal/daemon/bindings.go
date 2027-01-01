package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/binds"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
)

// bindingFromRuntime is where every standing binding is set (binds.FromRuntime).
const bindingFromRuntime = binds.FromRuntime

// listedBinding is a standing binding and where it was set.
type listedBinding = binds.Listed

// bindingSet is the node's standing bindings (ADR-0029 points 3 and 8), set
// while the node runs, from chat or the operator surface: configuration names
// no agent (ADR-0146). They are kept with the managed routes or in a state
// file, so they outlive a restart.
type bindingSet struct {
	path  string
	save  func([]config.Binding) error
	layer *comm.Layer
	known config.BindingKnown
	// subject reports whether a subject exists, for a private destination.
	subject func(name string) bool
	// userOf is the user an agent belongs to, and owners whose each destination
	// is: a destination follows only its owner's own agents (ADR-0128 point 3).
	userOf func(agent string) string
	owners owners

	mu      sync.Mutex
	runtime []config.Binding
}

func (s *bindingSet) persist(next []config.Binding) error {
	if s.save != nil {
		return s.save(next)
	}
	return statefile.Write(s.path, next)
}

// loadBindingSet reads the bindings set at runtime from path, a missing file being
// none, and gives the layer every binding. A saved binding that no longer checks,
// such as one whose agent or group the config dropped, is dropped and said so in
// the log.
func (f routeFiles) loadBindingSet(path string, cfg *config.Config, layer *comm.Layer, subject func(string) bool, configured func(string) bool, userOf func(string) string) (*bindingSet, error) {
	s := &bindingSet{path: path, layer: layer, subject: subject, known: knownFor(cfg, configured), userOf: userOf, owners: ownersOf(cfg)}
	if f.edit != nil {
		s.save = saveSection(f.edit, "bindings", f.snapshot.Bindings, func(m *config.Managed) **[]config.Binding { return &m.Routes.Bindings })
	}
	var saved []config.Binding
	if f.snapshot.Bindings != nil {
		saved = *f.snapshot.Bindings
	} else {
		b, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("standing bindings: %w", err)
		}
		if err == nil {
			if err := json.Unmarshal(b, &saved); err != nil {
				return nil, fmt.Errorf("standing bindings: %s: %w", path, err)
			}
		}
	}
	for _, sb := range saved {
		if err := s.check(&sb); err != nil {
			slog.Info("standing binding dropped", "agent", sb.Agent, "stream", sb.Stream, "destination", sb.To, "why", err.Error())
			continue
		}
		s.runtime = append(s.runtime, sb)
	}
	if len(s.runtime) != len(saved) {
		if err := s.persist(s.runtime); err != nil {
			slog.Warn("standing bindings could not be rewritten", "error", err)
		}
	}
	s.apply()
	return s, nil
}

// knownFor is what a binding set at runtime is checked against: the configured
// agents, channels and admitted groups, as the config's own bindings are.
func knownFor(cfg *config.Config, configured func(string) bool) config.BindingKnown {
	k := config.BindingKnown{
		// an agent added from the management UI after start is known too
		Agent:    configured,
		Groups:   map[string]bool{},
		Channels: map[string]bool{},
		Level:    cfg.Orchestrator.Level,
	}
	for _, c := range cfg.Orchestrator.Channels {
		k.Channels[c.Name] = true
		for _, g := range c.Groups {
			for _, n := range g.Names() {
				k.Groups[n] = true
			}
		}
	}
	return k
}

// check validates a binding set at runtime: as the config checks one, its agent
// its destination owner's, and its private destination's subject must exist.
func (s *bindingSet) check(b *config.Binding) error {
	if err := config.CheckBinding(b, s.known); err != nil {
		return err
	}
	if err := config.CheckBindingOwner(*b, s.userOf(b.Agent), s.owners.Channels, s.owners.Node); err != nil {
		return err
	}
	if d, _ := config.ParseDestination(b.To); d.Kind == config.DestPrivate && !s.subject(d.Name) {
		return fmt.Errorf("no subject is named %q", d.Name)
	}
	return nil
}

// add sets a binding. It is refused if it does not check, or if the agent is
// already bound to the destination on that stream, by the config or at runtime.
// On an error nothing is changed, on disk or in the layer.
func (s *bindingSet) add(b config.Binding) (config.Binding, error) {
	if err := s.check(&b); err != nil {
		return config.Binding{}, translated{apitypes.ErrBadRequest, err}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(s.runtime, func(r config.Binding) bool { return r.Key() == b.Key() }) {
		return config.Binding{}, translated{apitypes.ErrConflict, fmt.Errorf("agent %q is already bound to %s", b.Agent, b.To)}
	}
	next := append(slices.Clone(s.runtime), b)
	if err := s.persist(next); err != nil {
		return config.Binding{}, fmt.Errorf("keep the standing binding: %w", err)
	}
	s.runtime = next
	s.applyLocked()
	return b, nil
}

// remove drops a binding set at runtime. On an error nothing is changed.
func (s *bindingSet) remove(agent, stream, to string) (config.Binding, error) {
	if stream == "" {
		stream = config.StreamStdout
	}
	d, err := config.ParseDestination(to)
	if err != nil {
		return config.Binding{}, translated{apitypes.ErrBadRequest, err}
	}
	key := config.Binding{Agent: agent, Stream: stream, To: d.String()}.Key()
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.runtime, func(r config.Binding) bool { return r.Key() == key })
	if i < 0 {
		return config.Binding{}, translated{apitypes.ErrNotFound, fmt.Errorf("agent %q has no %s binding to %s", agent, stream, d)}
	}
	gone := s.runtime[i]
	next := slices.Delete(slices.Clone(s.runtime), i, i+1)
	if err := s.persist(next); err != nil {
		return config.Binding{}, fmt.Errorf("drop the standing binding: %w", err)
	}
	s.runtime = next
	s.applyLocked()
	return gone, nil
}

// list returns the standing bindings, of one agent when agent is not empty,
// each in the order it was set.
func (s *bindingSet) list(agent string) []listedBinding {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []listedBinding
	for _, b := range s.runtime {
		if agent == "" || b.Agent == agent {
			out = append(out, listedBinding{Binding: b, From: bindingFromRuntime})
		}
	}
	return out
}

// reaches names the channels a stdout binding's output reaches now: none for a
// stderr binding, which carries no answer.
func (s *bindingSet) reaches(b config.Binding) []string {
	if b.Stream != "" && b.Stream != config.StreamStdout {
		return nil
	}
	d, err := config.ParseDestination(b.To)
	if err != nil {
		return nil
	}
	return s.layer.ChannelsOf(comm.Dest{Kind: d.Kind, Name: d.Name, Channel: d.Channel})
}

func (s *bindingSet) apply() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyLocked()
}

func (s *bindingSet) applyLocked() {
	s.layer.SetBindings(standingBindings(s.runtime))
}

// subjectExists reports whether the identity store has a subject of that name.
func subjectExists(ids *identity.Store) func(string) bool {
	return func(name string) bool {
		subjects, err := ids.Subjects()
		if err != nil {
			return false
		}
		return slices.ContainsFunc(subjects, func(s identity.Subject) bool { return s.Name == name })
	}
}

// clearChannel drops every binding set at runtime that the channel's change
// of owner breaks: its destination is the channel's, and the agent is not of
// the new owner's user (ADR-0128 point 3). A binding in the config is the
// config's: a config that would break it does not load, so the owner of a
// channel the config binds to cannot change before the config does.
func (s *bindingSet) clearChannel(was config.Channel, owner string) error {
	chs := slices.Clone(s.owners.Channels)
	for i := range chs {
		if chs[i].Name == was.Name {
			chs[i].Owner = owner
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(s.runtime), func(b config.Binding) bool {
		return config.CheckBindingOwner(b, s.userOf(b.Agent), chs, s.owners.Node) != nil
	})
	if len(next) == len(s.runtime) {
		return nil
	}
	if err := s.persist(next); err != nil {
		return fmt.Errorf("drop the standing bindings to channel %q: %w", was.Name, err)
	}
	s.runtime = next
	s.applyLocked()
	return nil
}
