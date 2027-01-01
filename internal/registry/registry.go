// Package registry holds the set of agents a node knows about: their profiles
// and their lifecycle state. It is the lookup the router resolves targets
// against.
package registry

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
)

// ErrDuplicate is returned when a name is already registered.
var ErrDuplicate = errors.New("agent already registered")

// ErrNotFound is returned when no agent has the name.
var ErrNotFound = errors.New("agent not registered")

// ErrRunning is returned when a change needs a stopped agent.
var ErrRunning = errors.New("agent is running")

// TempInfo is what pao tracks about an agent beyond its profile (ADR-0006
// point 3): every agent is started from a profile (ADR-0146).
type TempInfo struct {
	// Created is when the agent was spawned.
	Created time.Time
	// Channel names the channel the agent's stream is bound to at launch.
	Channel string
	// Profile names the profile the agent was spawned from, if any.
	Profile string
	// Seed names the harvest the agent's workdir was made from (ADR-0089),
	// and Fresh says it was made from its profile's source, so its own harvest
	// records what it was made on top of. A record from before either was
	// kept has neither.
	Seed  string
	Fresh bool
	// Checkout is the ref its fresh workdir checked out in place of its
	// profile's (a pull request's head, a commit); empty for the profile's own.
	Checkout string
	// OneOff says the task dispatcher spawned the agent for a task: what it
	// carries is its task's tags, not its profile's (ADR-0065 point 8).
	OneOff bool
	// Launcher is the subject that launched the agent, as access names it
	// ("operator" or "agent:<name>"). It reaches the agent while the agent
	// exists (ADR-0078).
	Launcher string
	// Answers names the channel the agent is the default agent of because it
	// was launched onto it, empty if none (ADR-0079).
	Answers string
}

type entry struct {
	profile core.Profile
	state   core.State

	info TempInfo
	// lastActive is the latest time a message reached the agent or the agent
	// produced output.
	lastActive time.Time
	lastInput  time.Time
	received   bool
	// calls are the agent's tool calls whose results have not come back,
	// by id.
	calls map[string]bool
	// known is set once the agent's transcript has been read up to when its
	// follower began, so its calls and last activity are not only what was
	// seen since.
	known bool
	// stale is set on an agent taken back after a restart, whose link to
	// pao's tools may be one the old process held (ADR-0051 point 4).
	stale bool
	// instance tells this registration apart from any other under the same
	// name: an agent registered again once removed gets a new one.
	instance uint64
}

// Registry is safe for concurrent use.
type Registry struct {
	mu     sync.RWMutex
	agents map[string]*entry
	// last is the latest instance given out; the first is 1, so 0 is none.
	last uint64
}

// New returns an empty registry.
func New() *Registry {
	return &Registry{agents: make(map[string]*entry)}
}

// SetTags changes the tags the named agent carries, running or not, and returns the tags it carried before. What it carries is
// read afresh at each call, so the change applies from the agent's next call
// on (ADR-0068 point 7).
func (r *Registry) SetTags(name string, tags []string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.agents[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	before := e.profile.Tags
	e.profile.Tags = slices.Clone(tags)
	return slices.Clone(before), nil
}

// SetMode sets the named agent's own permission mode (ADR-0094 point 6),
// read afresh at its next call.
func (r *Registry) SetMode(name string, mode core.Mode) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.agents[name]
	if !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	e.profile.Mode = mode
	return nil
}

// Lookup returns the profile and state of the named agent.
func (r *Registry) Lookup(name string) (core.Profile, core.State, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.agents[name]
	if !ok {
		return core.Profile{}, core.Stopped, false
	}
	return e.profile, e.state, true
}

// Instance tells the agent registered as name now apart from any earlier or
// later one under the same name: it changes only when the agent is removed
// and the name registered again. It is never 0.
func (r *Registry) Instance(name string) (uint64, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.agents[name]
	if !ok {
		return 0, false
	}
	return e.instance, true
}

// Registration returns the profile of the named agent with its instance, read
// together, so what is known of it is of the one registration.
func (r *Registry) Registration(name string) (core.Profile, uint64, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.agents[name]
	if !ok {
		return core.Profile{}, 0, false
	}
	p := e.profile
	p.Tags = slices.Clone(p.Tags)
	return p, e.instance, true
}

// ByTag returns every profile carrying tag, ordered by name.
func (r *Registry) ByTag(tag string) []core.Profile {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []core.Profile
	for _, e := range r.agents {
		if e.profile.HasTag(tag) {
			out = append(out, e.profile)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// SetState records the lifecycle state of the named agent. An agent pao starts
// or stops has no link left from an earlier run of pao, so its stale mark is
// cleared.
func (r *Registry) SetState(name string, s core.State) error {
	return r.setState(name, s, false)
}

// Adopt takes back an existing session. The agent keeps its own activity
// record.
func (r *Registry) Adopt(name string) error {
	return r.setState(name, core.Running, true)
}

func (r *Registry) setState(name string, s core.State, adopted bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.agents[name]
	if !ok {
		return fmt.Errorf("agent %q not registered", name)
	}
	switch {
	case adopted:
		e.count(EventAdopted)
	case s == core.Running && e.state != core.Running:
		e.count(EventStarted)
	case s != core.Running && e.state == core.Running:
		e.count(EventStopped)
	}
	e.state = s
	e.stale = false
	return nil
}

// MarkStale marks the named agent as taken back after a restart: its link to
// pao's tools may be one only the old process knew. Marking an agent that is
// not registered is a no-op.
func (r *Registry) MarkStale(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.agents[name]; ok {
		e.stale = true
	}
}

// Stale reports whether the named agent carries the stale mark.
func (r *Registry) Stale(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.agents[name]
	return ok && e.stale
}

// ClearStale clears the named agent's stale mark, as its link to pao's tools
// is known to be new, and reports whether it was set.
func (r *Registry) ClearStale(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.agents[name]
	if !ok || !e.stale {
		return false
	}
	e.stale = false
	return true
}

// AddTemp registers an agent started from a profile, in the Stopped state. Its name must not
// collide with any registered agent.
func (r *Registry) AddTemp(p core.Profile, info TempInfo) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.agents[p.Name]; ok {
		return fmt.Errorf("%w: %q", ErrDuplicate, p.Name)
	}
	p.Tags = slices.Clone(p.Tags)
	r.last++
	e := &entry{profile: p, info: info, lastActive: info.Created, instance: r.last}
	r.agents[p.Name] = e
	e.count(EventSpawned)
	return nil
}

// Remove unregisters an agent. It is the registry's half of an explicit kill
// (ADR-0006 point 3): nothing calls it on a timer.
func (r *Registry) Remove(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.agents[name]
	if !ok {
		return fmt.Errorf("agent %q not registered", name)
	}
	if e.state == core.Running {
		e.count(EventStopped)
	}
	e.count(EventRemoved)
	delete(r.agents, name)
	return nil
}

// The agent lifecycle events the metrics count (ADR-0156).
const (
	// EventSpawned is an agent registered from a profile.
	EventSpawned = "spawned"
	// EventStarted is an agent's session started.
	EventStarted = "started"
	// EventAdopted is a running session taken back after a restart of pao.
	EventAdopted = "adopted"
	// EventStopped is an agent's session stopped.
	EventStopped = "stopped"
	// EventRemoved is an agent torn down and unregistered.
	EventRemoved = "removed"
)

// count counts a lifecycle event of e's agent, by its profile, account and
// backend: never by its name, which a one-off makes new each time.
func (e *entry) count(event string) {
	metrics.AgentLifecycle.Inc(event, e.info.Profile, e.profile.Account, e.profile.Backend)
}

// LastActive is the latest activity on the named agent: a message delivered to
// it or output it produced.
func (r *Registry) LastActive(name string) (time.Time, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.agents[name]
	if !ok {
		return time.Time{}, false
	}
	return e.lastActive, true
}

// Touch records activity on the named agent at time at: a message delivered to
// it (inbound) or output it produced. Touching an agent that is not
// registered, such as one just removed, is a no-op.
func (r *Registry) Touch(name string, at time.Time, inbound bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.agents[name]
	if !ok {
		return
	}
	if at.After(e.lastActive) {
		e.lastActive = at
	}
	if inbound {
		e.lastInput = at
		e.received = true
	}
}

// CallStarted records that agent made the tool call id, which runs until
// CallEnded.
func (r *Registry) CallStarted(name, id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.agents[name]
	if !ok || id == "" {
		return
	}
	if e.calls == nil {
		e.calls = map[string]bool{}
	}
	e.calls[id] = true
}

// CallEnded records that the result of agent's tool call id came back.
func (r *Registry) CallEnded(name, id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.agents[name]; ok {
		delete(e.calls, id)
	}
}

// Recovered records what the named agent's transcript held when its
// follower began: the tool calls still running, by id, and when it was last
// written, zero when there is no transcript. From then on its activity is
// known.
func (r *Registry) Recovered(name string, calls []string, written time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.agents[name]
	if !ok {
		return
	}
	e.calls = nil
	for _, id := range calls {
		if id == "" {
			continue
		}
		if e.calls == nil {
			e.calls = map[string]bool{}
		}
		e.calls[id] = true
	}
	if written.After(e.lastActive) {
		e.lastActive = written
	}
	e.known = true
}

// ActivityKnown says the named agent's calls and last activity have been
// recovered from its transcript (Recovered).
func (r *Registry) ActivityKnown(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.agents[name]
	return ok && e.known
}

// Calling says a tool call of the named agent is still running: its result
// has not come back.
func (r *Registry) Calling(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.agents[name]
	return ok && len(e.calls) > 0
}

// Thresholds say how long an agent may go without activity before it is
// flagged. They only flag; nothing is ever killed on them (ADR-0006 point 3).
type Thresholds struct {
	// UnusedAfter is how long after spawning an agent that never received a
	// message is flagged unused.
	UnusedAfter time.Duration
	// IdleAfter is how long an agent that has been used may be quiet before it
	// is flagged idle.
	IdleAfter time.Duration
}

// DefaultThresholds are the flag thresholds when none are configured.
var DefaultThresholds = Thresholds{UnusedAfter: 10 * time.Minute, IdleAfter: 30 * time.Minute}

// Flag is the visible activity status of an agent.
type Flag string

const (
	// FlagStopped means there is no running agent.
	FlagStopped Flag = "stopped"
	// FlagActive means the agent is within its thresholds.
	FlagActive Flag = "active"
	// FlagIdle means a used agent has been quiet for IdleAfter.
	FlagIdle Flag = "idle"
	// FlagUnused means an agent never given a message has existed UnusedAfter.
	FlagUnused Flag = "unused"
)

// TempView is a snapshot of one agent with its launch record.
type TempView struct {
	Profile      core.Profile
	State        core.State
	Info         TempInfo
	LastActivity time.Time
	// Received is whether any message has ever been delivered to the agent.
	Received bool
	// Stale is the agent's stale mark (see AgentView.Stale), of the same
	// registration as the rest.
	Stale bool
}

// Flag computes the agent's status flag at now.
func (v TempView) Flag(now time.Time, th Thresholds) Flag {
	return activityFlag(now, th, v.Info.Created, v.LastActivity, v.Received)
}

func activityFlag(now time.Time, th Thresholds, started, last time.Time, received bool) Flag {
	if !received {
		if th.UnusedAfter > 0 && now.Sub(started) >= th.UnusedAfter {
			return FlagUnused
		}
		return FlagActive
	}
	if th.IdleAfter > 0 && now.Sub(last) >= th.IdleAfter {
		return FlagIdle
	}
	return FlagActive
}

// AgentView is a snapshot of one registered agent.
type AgentView struct {
	Profile      core.Profile
	State        core.State
	LastActivity time.Time
	// Info is the agent's launch record.
	Info TempInfo
	// Received is whether any message has ever been delivered to the agent.
	Received bool
	// Stale says the agent was taken back after a restart and has not been
	// seen on a link to this run of pao since: what pao offers it may be out
	// of its reach until it is restarted. It is independent of the
	// activity flag. An agent can be both idle and stale.
	Stale bool
	// Instance is the registration the view was taken of (see Instance).
	Instance uint64
}

// Flag reports activity for the current run. Stopped agents retain their
// last recorded time but cannot be idle or unused.
func (v AgentView) Flag(now time.Time, th Thresholds) Flag {
	if v.State != core.Running {
		return FlagStopped
	}
	return activityFlag(now, th, v.Info.Created, v.LastActivity, v.Received)
}

// All returns a snapshot of every registered agent, ordered by name.
func (r *Registry) All() []AgentView {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]AgentView, 0, len(r.agents))
	for _, e := range r.agents {
		p := e.profile
		p.Tags = slices.Clone(p.Tags)
		out = append(out, AgentView{Profile: p, State: e.state, Stale: e.stale,
			LastActivity: e.lastActive, Info: e.info, Received: e.received, Instance: e.instance})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Profile.Name < out[j].Profile.Name })
	return out
}

// TempOf returns a snapshot of the named agent with its launch record. ok is
// false for an unknown agent.
func (r *Registry) TempOf(name string) (TempView, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.agents[name]
	if !ok {
		return TempView{}, false
	}
	p := e.profile
	p.Tags = slices.Clone(p.Tags)
	return TempView{Profile: p, State: e.state, Info: e.info, LastActivity: e.lastActive, Received: e.received, Stale: e.stale}, true
}

// Temps returns a snapshot of every agent with its launch record, ordered by
// name.
func (r *Registry) Temps() []TempView {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []TempView
	for _, e := range r.agents {
		p := e.profile
		p.Tags = slices.Clone(p.Tags)
		out = append(out, TempView{Profile: p, State: e.state, Info: e.info, LastActivity: e.lastActive, Received: e.received, Stale: e.stale})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Profile.Name < out[j].Profile.Name })
	return out
}

// LastInput records the latest delivery that must be followed by a turn end.
func (r *Registry) LastInput(name string) time.Time {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if e := r.agents[name]; e != nil {
		return e.lastInput
	}
	return time.Time{}
}
