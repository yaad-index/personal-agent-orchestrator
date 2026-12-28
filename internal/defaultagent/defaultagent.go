// Package defaultagent holds each channel's default agent (ADR-0023 points 3 and
// 5): the agent that answers a chat inbound naming no agent. It is node state the
// operator changes while the node runs, kept in one versioned document so it survives a restart.
//
// The binding is one fact seen from both ends: a channel has at most one default
// agent, and an agent is the default of at most one channel (ADR-0023 point 3).
// Making an agent the default of a channel therefore moves it off any channel it was
// the default of.
package defaultagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
)

// Document is the stored form: the bindings and a version that increases with each
// change.
type Document struct {
	Version  uint64            `json:"version"`
	Defaults map[string]string `json:"defaults"` // channel to agent
	// Displaced holds, by channel, each hold a launched agent has: the agent
	// it took the channel from, to be put back when the launched agent ends,
	// or empty when there is none to put back, so the channel is left with no
	// agent (ADR-0079 point 3).
	Displaced map[string]string `json:"displaced,omitempty" yaml:"displaced,omitempty"`
	// Mirrors pairs an explicit assignment with its output. A temporary
	// takeover suspends it until the original agent returns.
	Mirrors map[string]string `json:"mirrors,omitempty" yaml:"mirrors,omitempty"`
}

// Change is what a Set or Clear did.
type Change struct {
	// Previous is the agent the channel had before, empty if it had none.
	Previous string
	// Left is the channel the agent stopped being the default of, empty if none.
	Left string
}

// Store is safe for concurrent use.
type Store struct {
	path string
	save func(Document) error

	mu  sync.RWMutex
	doc Document
}

// Open reads the document at path; a missing file is an empty store.
func Open(path string) (*Store, error) {
	s := &Store{path: path, doc: Document{Defaults: map[string]string{}}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var d Document
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return New(path, d, nil)
}

// New opens an assignment snapshot. Save commits a whole change before it
// becomes visible to either direction of routing.
func New(path string, d Document, save func(Document) error) (*Store, error) {
	s := &Store{path: path, save: save}
	seen := map[string]string{}
	for ch, agent := range d.Defaults {
		if ch == "" || agent == "" {
			return nil, fmt.Errorf("%s: an entry has an empty channel or agent", path)
		}
		if other, dup := seen[agent]; dup {
			return nil, fmt.Errorf("%s: agent %q is the default of both %q and %q", path, agent, other, ch)
		}
		seen[agent] = ch
	}
	for ch := range d.Displaced {
		if ch == "" {
			return nil, fmt.Errorf("%s: a displaced entry has an empty channel", path)
		}
	}
	if d.Defaults == nil {
		d.Defaults = map[string]string{}
	}
	s.doc = d
	return s, nil
}

// Get returns the channel's default agent.
func (s *Store) Get(channel string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.doc.Defaults[channel]
	return a, ok
}

// Document returns a copy of the stored document.
func (s *Store) Document() Document {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := Document{Version: s.doc.Version, Defaults: maps.Clone(s.doc.Defaults), Displaced: maps.Clone(s.doc.Displaced), Mirrors: maps.Clone(s.doc.Mirrors)}
	if out.Defaults == nil {
		out.Defaults = map[string]string{}
	}
	return out
}

// Set makes agent the channel's default, moving it off any other channel. The file
// is written before the change takes effect, so a change that cannot be kept is
// not made.
func (s *Store) Set(channel, agent string) (Change, error) {
	return s.Assign(channel, agent, false)
}

// Mirror returns the active output destination of an assigned agent.
func (s *Store) Mirror(agent string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for ch, a := range s.doc.Mirrors {
		if a == agent && s.doc.Defaults[ch] == agent {
			return ch, true
		}
	}
	return "", false
}

// Assign changes the default and its optional mirror together.
func (s *Store) Assign(channel, agent string, mirror bool) (Change, error) {
	if channel == "" || agent == "" {
		return Change{}, errors.New("a default names a channel and an agent")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyLocked()
	var c Change
	c.Previous = next.Defaults[channel]
	if c.Previous == agent && (!mirror || next.Mirrors[channel] == agent) {
		return c, nil
	}
	for ch, a := range next.Defaults {
		if a == agent && ch != channel {
			c.Left = ch
			delete(next.Defaults, ch)
			// a hold on the channel it leaves ends with it
			delete(next.Displaced, ch)
		}
	}
	delete(next.Mirrors, channel)
	if mirror {
		if next.Mirrors == nil {
			next.Mirrors = map[string]string{}
		}
		next.Mirrors[channel] = agent
	}
	next.Defaults[channel] = agent
	// The operator's own choice is the channel's agent from now on: nothing is
	// put back over it.
	delete(next.Displaced, channel)
	return c, s.commitLocked(next)
}

// Take makes agent the channel's default for as long as it lives, as Set does,
// and records the hold, so Release finds it. With keep, the hold keeps the
// agent it took the channel from, which Release puts back (ADR-0079); without,
// as for a free channel or one whose default had no effect, it keeps none, and
// Release leaves the channel with no agent. A channel taken again keeps the
// agent first taken from: that is the one that answered before any launch.
func (s *Store) Take(channel, agent string, keep bool) (Change, error) {
	if channel == "" || agent == "" {
		return Change{}, errors.New("a default names a channel and an agent")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyLocked()
	var c Change
	c.Previous = next.Defaults[channel]
	if c.Previous == agent {
		return c, nil
	}
	for ch, a := range next.Defaults {
		if a == agent {
			c.Left = ch
			delete(next.Defaults, ch)
			// a hold on the channel it leaves ends with it
			delete(next.Displaced, ch)
		}
	}
	next.Defaults[channel] = agent
	// The hold is recorded even with nothing to put back, so that a launched
	// agent gone without its kill, across a restart, is found and its channel
	// left with no agent.
	if _, kept := next.Displaced[channel]; !kept {
		if next.Displaced == nil {
			next.Displaced = map[string]string{}
		}
		next.Displaced[channel] = ""
		if keep {
			next.Displaced[channel] = c.Previous
		}
	}
	return c, s.commitLocked(next)
}

// Release ends agent's hold of the channel: if it is still the channel's
// default, the agent it was taken from is put back, unless that agent is the
// default of another channel by now. It returns the agent put back, if any. A
// channel whose default has changed since keeps it.
func (s *Store) Release(channel, agent string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.doc.Defaults[channel] != agent {
		return "", nil
	}
	next := s.copyLocked()
	delete(next.Defaults, channel)
	back := next.Displaced[channel]
	delete(next.Displaced, channel)
	for _, a := range next.Defaults {
		if a == back {
			back = ""
		}
	}
	if back != "" {
		next.Defaults[channel] = back
	}
	return back, s.commitLocked(next)
}

// Clear removes the channel's default.
func (s *Store) Clear(channel string) (Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, ok := s.doc.Defaults[channel]
	if !ok {
		return Change{}, nil
	}
	next := s.copyLocked()
	delete(next.Defaults, channel)
	delete(next.Displaced, channel)
	return Change{Previous: prev}, s.commitLocked(next)
}

func (s *Store) copyLocked() Document {
	next := Document{Version: s.doc.Version + 1, Defaults: maps.Clone(s.doc.Defaults), Displaced: maps.Clone(s.doc.Displaced), Mirrors: maps.Clone(s.doc.Mirrors)}
	if next.Defaults == nil {
		next.Defaults = map[string]string{}
	}
	return next
}

func (s *Store) commitLocked(next Document) error {
	for ch, agent := range next.Mirrors {
		if next.Defaults[ch] != agent && next.Displaced[ch] != agent {
			delete(next.Mirrors, ch)
		}
	}
	var err error
	if s.save != nil {
		err = s.save(next)
	} else {
		err = statefile.Write(s.path, next)
	}
	if err != nil {
		return err
	}
	s.doc = next
	return nil
}
