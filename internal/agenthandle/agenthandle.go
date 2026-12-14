// Package agenthandle is the handle pao names an agent by to a per-agent
// upstream server (ADR-0100 point 4), and the retirement of what such a server
// keeps for an agent that is gone (point 5).
//
// A handle is the agent's name, cut to fit, and a random part: stable for the
// agent while it exists, since it is kept in pao's state, and never given to
// another agent, since an agent made again under a name that was used before is
// given a new random part. So a server that keys an agent's state by its handle
// never shows one agent what another left there.
package agenthandle

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
)

// Pattern is every handle: what a per-agent server may take as a name on disk
// and in a URL. A server checks it again on its side.
var Pattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// prefixLen is how much of the agent's name a handle keeps, so the handle,
// with "-" and 16 hex digits, fits Pattern.
const prefixLen = 46

// state is what the ledger keeps: each agent's handle, and the handles of
// agents that are gone whose servers have not yet confirmed dropping them,
// with the name each was for, for the log.
type state struct {
	Agents   map[string]string `json:"agents"`
	Retiring map[string]string `json:"retiring"`
}

// Ledger keeps the handles in one file in pao's state, readable by the node
// user alone. It is safe for concurrent use.
type Ledger struct {
	path string
	mu   sync.Mutex
	st   state
}

// Load reads the ledger kept at path. A missing file is an empty ledger.
func Load(path string) (*Ledger, error) {
	l := &Ledger{path: path}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("agent handles: %w", err)
	default:
		if err := json.Unmarshal(data, &l.st); err != nil {
			return nil, fmt.Errorf("agent handles: %s: %w", path, err)
		}
	}
	if l.st.Agents == nil {
		l.st.Agents = map[string]string{}
	}
	if l.st.Retiring == nil {
		l.st.Retiring = map[string]string{}
	}
	return l, nil
}

// Handle is agent's handle, made and kept on its first use.
func (l *Ledger) Handle(agent string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if h, ok := l.st.Agents[agent]; ok {
		return h, nil
	}
	h, err := mint(agent)
	if err != nil {
		return "", err
	}
	next := l.copy()
	next.Agents[agent] = h
	if err := l.save(next); err != nil {
		return "", err
	}
	return h, nil
}

// Kept is agent's handle if it has one, never making one: an agent with none
// has used no per-agent server.
func (l *Ledger) Kept(agent string) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	h, ok := l.st.Agents[agent]
	return h, ok
}

// Retire marks agent gone: its handle is no longer its, and waits for its
// servers to drop it. An agent with no handle has nothing to retire.
func (l *Ledger) Retire(agent string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	h, ok := l.st.Agents[agent]
	if !ok {
		return nil
	}
	next := l.copy()
	delete(next.Agents, agent)
	next.Retiring[h] = agent
	return l.save(next)
}

// Retired forgets a handle every server has dropped.
func (l *Ledger) Retired(handle string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.st.Retiring[handle]; !ok {
		return nil
	}
	next := l.copy()
	delete(next.Retiring, handle)
	return l.save(next)
}

// Agents are the agents that have a handle, in name order.
func (l *Ledger) Agents() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Sorted(maps.Keys(l.st.Agents))
}

// Retiring is each handle waiting to be dropped, with the agent it was for.
func (l *Ledger) Retiring() map[string]string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return maps.Clone(l.st.Retiring)
}

func (l *Ledger) copy() state {
	return state{Agents: maps.Clone(l.st.Agents), Retiring: maps.Clone(l.st.Retiring)}
}

// save writes next and takes it as the ledger. On an error nothing is changed,
// on disk or here.
func (l *Ledger) save(next state) error {
	if err := statefile.Write(l.path, next); err != nil {
		return fmt.Errorf("keep the agent handles: %w", err)
	}
	l.st = next
	return nil
}

// mint is a new handle for agent. A name that cannot make a handle Pattern
// allows is refused, never bent into one.
func mint(agent string) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	prefix := agent
	if len(prefix) > prefixLen {
		prefix = prefix[:prefixLen]
	}
	h := prefix + "-" + hex.EncodeToString(b[:])
	if !Pattern.MatchString(h) {
		return "", fmt.Errorf("agent %q has no name a per-agent server can take", agent)
	}
	return h, nil
}

// Upstreams are the per-agent servers a handle is retired from.
type Upstreams interface {
	// Forget ends the handle's sessions, keeping what the servers hold.
	Forget(handle string)
	// Retire asks every per-agent server to drop the handle's state; it fails
	// if any did not confirm.
	Retire(ctx context.Context, handle string) error
}

// Retirer drops what the per-agent servers keep for agents that are gone, and
// tries again, at every Interval, those a server did not confirm. A handle
// waiting is safe meanwhile: no agent is given it again.
type Retirer struct {
	Ledger    *Ledger
	Upstreams Upstreams
	// Interval is how often handles still waiting are tried again; zero is
	// DefaultInterval.
	Interval time.Duration

	kick chan struct{}
	once sync.Once
}

// DefaultInterval is how often a Retirer tries again.
const DefaultInterval = 10 * time.Minute

func (r *Retirer) init() { r.once.Do(func() { r.kick = make(chan struct{}, 1) }) }

// Gone retires agent: its handle is taken from it at once, and its servers are
// asked to drop its state in the background.
func (r *Retirer) Gone(agent string) {
	if err := r.Ledger.Retire(agent); err != nil {
		slog.Warn("a gone agent's handle could not be retired; it is tried again at the next start", "agent", agent, "error", err)
		return
	}
	r.init()
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

// Sweep retires every agent with a handle that is not one of known, the agents
// the node has: those removed while pao was not running.
func (r *Retirer) Sweep(known func(agent string) bool) {
	for _, a := range r.Ledger.Agents() {
		if !known(a) {
			r.Gone(a)
		}
	}
}

// Stopped ends agent's sessions on the per-agent servers. What they keep for it
// is kept: a stopped agent is not a removed one.
func (r *Retirer) Stopped(agent string) {
	r.Ledger.mu.Lock()
	h, ok := r.Ledger.st.Agents[agent]
	r.Ledger.mu.Unlock()
	if ok {
		r.Upstreams.Forget(h)
	}
}

// Run tries the waiting handles now, after each Gone, and at every Interval,
// until ctx ends.
func (r *Retirer) Run(ctx context.Context) {
	r.init()
	every := r.Interval
	if every == 0 {
		every = DefaultInterval
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		r.Once(ctx)
		select {
		case <-ctx.Done():
			return
		case <-r.kick:
		case <-t.C:
		}
	}
}

// Once tries every waiting handle one time.
func (r *Retirer) Once(ctx context.Context) {
	for h, agent := range r.Ledger.Retiring() {
		if ctx.Err() != nil {
			return
		}
		if err := r.Upstreams.Retire(ctx, h); err != nil {
			slog.Warn("a per-agent server did not drop a gone agent's state; it is tried again later", "agent", agent, "error", err)
			continue
		}
		if err := r.Ledger.Retired(h); err != nil {
			slog.Warn("a retired agent handle could not be forgotten", "agent", agent, "error", err)
			continue
		}
		slog.Info("a gone agent's state on the per-agent servers was dropped", "agent", agent)
	}
}
