// Package route resolves an addressed input to its agents and delivers it
// (ADR-0003). An input names an agent or a tag; a tag fans out to every agent
// carrying it. A resolved agent that is running receives the input; one that is
// not is launched first.
package route

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// Result is the outcome for one resolved agent.
type Result struct {
	Agent    string
	Launched bool
	Err      error
}

// Router routes inputs against a registry. Launching and delivering are
// collaborators so the terminal driver stays swappable (ADR-0002).
type Router struct {
	reg       *registry.Registry
	launcher  core.Launcher
	deliverer core.Deliverer

	now func() time.Time

	mu         sync.Mutex
	locks      map[string]*sync.Mutex
	deliveries sync.Map // agent name to delivery barrier
}

// Option tunes a Router.
type Option func(*Router)

// WithClock replaces the clock used to stamp agent activity.
func WithClock(now func() time.Time) Option { return func(r *Router) { r.now = now } }

// New returns a Router.
func New(reg *registry.Registry, l core.Launcher, d core.Deliverer, opts ...Option) *Router {
	r := &Router{reg: reg, launcher: l, deliverer: d, now: time.Now, locks: make(map[string]*sync.Mutex)}
	for _, o := range opts {
		o(r)
	}
	return r
}

// Route delivers m to every agent the target resolves to and returns one
// Result per agent. A failure for one agent does not stop the others; the
// returned error is non-nil only when the target itself cannot be resolved.
func (r *Router) Route(ctx context.Context, t core.Target, m core.Message) ([]Result, error) {
	profiles, err := r.Resolve(t)
	if err != nil {
		return nil, err
	}
	return r.Deliver(ctx, profiles, m), nil
}

// Deliver delivers m to exactly the given agents, launching any that are not
// running, and returns one Result per agent. A failure for one does not stop
// the others.
func (r *Router) Deliver(ctx context.Context, profiles []core.Profile, m core.Message) []Result {
	out := make([]Result, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, r.deliver(ctx, p, m))
	}
	return out
}

// NoMatch is the error for a target that addresses no agent. Whoever filters
// the agents a target resolves to uses it when nothing is left, so that an
// agent the caller may not address and one that does not exist are reported
// in exactly the same words.
func NoMatch(t core.Target) error {
	if t.Kind == core.ByTag {
		return fmt.Errorf("%w: tag %q", core.ErrNoMatch, t.Value)
	}
	return fmt.Errorf("%w: agent %q", core.ErrNoMatch, t.Value)
}

// Resolve returns the agents a target addresses, without delivering anything.
func (r *Router) Resolve(t core.Target) ([]core.Profile, error) {
	if t.Value == "" {
		return nil, core.ErrNoTarget
	}
	switch t.Kind {
	case core.ByName:
		if p, _, ok := r.reg.Lookup(t.Value); ok {
			return []core.Profile{p}, nil
		}
		return nil, NoMatch(t)
	case core.ByTag:
		ps := r.reg.ByTag(t.Value)
		if len(ps) == 0 {
			return nil, NoMatch(t)
		}
		return ps, nil
	default:
		return nil, core.ErrNoTarget
	}
}

func (r *Router) deliver(ctx context.Context, p core.Profile, m core.Message) Result {
	res := Result{Agent: p.Name}

	lock := r.deliveryLock(p.Name)
	lock.RLock()
	defer lock.RUnlock()
	launched, err := r.ensureRunning(ctx, p)
	if err != nil {
		res.Err = err
		return res
	}
	res.Launched = launched

	res.Err = r.send(ctx, p, m)
	return res
}

// DeliverIfRunning shares the delivery barrier with ordinary inputs but
// skips a restart or changed registration without launching an agent.
func (r *Router) DeliverIfRunning(ctx context.Context, a registry.AgentView, m core.Message) (bool, error) {
	lock := r.deliveryLock(a.Profile.Name)
	if !lock.TryRLock() {
		return false, nil
	}
	defer lock.RUnlock()
	p, id, ok := r.reg.Registration(a.Profile.Name)
	if !ok || id != a.Instance || p.User != a.Profile.User {
		return false, nil
	}
	if _, state, ok := r.reg.Lookup(p.Name); !ok || state != core.Running {
		return false, nil
	}
	return true, r.send(ctx, p, m)
}

func (r *Router) send(ctx context.Context, p core.Profile, m core.Message) error {
	if err := r.deliverer.Deliver(ctx, p, m); err != nil {
		return fmt.Errorf("deliver to %q: %w", p.Name, err)
	}
	r.reg.Touch(p.Name, r.now(), true)
	return nil
}

// Ensure launches the agent if it is not running and reports whether it did. It
// is the router's launch path without a message, for a caller that brings an
// agent up on its own (spawning an agent).
func (r *Router) Ensure(ctx context.Context, p core.Profile) (bool, error) {
	return r.ensureRunning(ctx, p)
}

// WithLaunchLock serializes a change of login authority with starts for this agent.
func (r *Router) WithLaunchLock(name string, change func() error) error {
	lock := r.lockFor(name)
	lock.Lock()
	defer lock.Unlock()
	return change()
}

// ensureRunning launches the agent if it is not running. It serializes per
// agent, so two inputs racing for a stopped agent start it once.
func (r *Router) ensureRunning(ctx context.Context, p core.Profile) (bool, error) {
	lock := r.lockFor(p.Name)
	lock.Lock()
	defer lock.Unlock()

	return r.launchLocked(ctx, p)
}

// Relaunch serializes session selection and replacement with all other starts.
func (r *Router) Relaunch(ctx context.Context, name string, prepare func() (core.Profile, error)) error {
	return r.WithLaunchLock(name, func() error {
		p, err := prepare()
		if err != nil {
			return err
		}
		_, err = r.launchLocked(ctx, p)
		return err
	})
}

func (r *Router) launchLocked(ctx context.Context, p core.Profile) (bool, error) {
	current, state, ok := r.reg.Lookup(p.Name)
	if p.LoginOwner != "" && (!ok || current.LoginOwner != p.LoginOwner || current.User != p.User || current.Backend != p.Backend || current.Account != p.Account || current.WorkspaceID != p.WorkspaceID || current.Workdir != p.Workdir) {
		return false, fmt.Errorf("agent %q no longer has this shared login", p.Name)
	}
	if state == core.Running {
		return false, nil
	}
	if err := r.launcher.Launch(ctx, p); err != nil {
		return false, fmt.Errorf("launch %q: %w", p.Name, err)
	}
	if err := r.reg.SetState(p.Name, core.Running); err != nil {
		return false, err
	}
	return true, nil
}

func (r *Router) lockFor(name string) *sync.Mutex {
	r.mu.Lock()
	defer r.mu.Unlock()
	l, ok := r.locks[name]
	if !ok {
		l = &sync.Mutex{}
		r.locks[name] = l
	}
	return l
}

func (r *Router) deliveryLock(name string) *sync.RWMutex {
	v, _ := r.deliveries.LoadOrStore(name, new(sync.RWMutex))
	return v.(*sync.RWMutex)
}

// TryHoldDelivery refuses a restart while input is being delivered. On
// success new inputs wait before session lookup until release is called.
func (r *Router) TryHoldDelivery(name string) (release func(), ok bool) {
	lock := r.deliveryLock(name)
	if !lock.TryLock() {
		return nil, false
	}
	return lock.Unlock, true
}
