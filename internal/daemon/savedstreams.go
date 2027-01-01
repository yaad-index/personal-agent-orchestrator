package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
)

// savedStream is one agent's stream binding as the node keeps it across a restart.
type savedStream = config.StreamRoute

// savedStreams keeps the stream bindings set through the stream control, so they
// outlive a restart of the node, wherever they were set from (ADR-0026 point 8).
// A pause is not kept: it is a viewer's moment, not a binding.
type savedStreams struct {
	path string
	save func(map[string]savedStream) error
	mu   sync.Mutex
	m    map[string]savedStream
}

// loadSavedStreams reads the saved bindings at path. A missing file is none.
func loadSavedStreams(path string) (*savedStreams, error) {
	s := &savedStreams{path: path, m: map[string]savedStream{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("stream bindings: %w", err)
	}
	if err := json.Unmarshal(b, &s.m); err != nil {
		return nil, fmt.Errorf("stream bindings: %s: %w", path, err)
	}
	if s.m == nil {
		s.m = map[string]savedStream{}
	}
	return s, nil
}

func (s *savedStreams) persist(next map[string]savedStream) error {
	if s.save != nil {
		return s.save(next)
	}
	return statefile.Write(s.path, next)
}

// set keeps the agent's binding. On an error nothing is changed, on disk or here.
func (s *savedStreams) set(agent string, b savedStream) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := maps.Clone(s.m)
	next[agent] = b
	if err := s.persist(next); err != nil {
		return fmt.Errorf("keep the stream binding: %w", err)
	}
	s.m = next
	return nil
}

// forget drops the agent's binding. On an error nothing is changed.
func (s *savedStreams) forget(agent string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[agent]; !ok {
		return nil
	}
	next := maps.Clone(s.m)
	delete(next, agent)
	if err := s.persist(next); err != nil {
		return fmt.Errorf("drop the stream binding: %w", err)
	}
	s.m = next
	return nil
}

func (s *savedStreams) all() map[string]savedStream {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.m)
}

// notOwners says why the agent's output may not follow channel, or nil if it
// may: the agent is of the channel's owner's user.
func (c *streamControl) notOwners(agent, channel string) error {
	if v, ok := c.reg.TempOf(agent); ok && v.Info.OneOff {
		return c.taskOutput(v.Profile.User, channel)
	}
	if c.owners == nil {
		return nil
	}
	owner, ok := c.owners.Channel(channel)
	if !ok {
		return fmt.Errorf("channel %q belongs to no one", channel)
	}
	p, _ := c.profile(agent)
	return reach.OwnAgent(agent, p.User, "channel "+channel, owner)
}

// clearChannel drops each stream to channel, kept or not, of an agent not of
// owner's user, its new owner (ADR-0128 point 3). Only the former owner's are
// dropped, so one the new owner made since, before a clearing tried again at
// a later start, is kept.
func (c *streamControl) clearChannel(channel, owner string) error {
	for _, a := range c.reg.All() {
		agent := a.Profile.Name
		if cur, ok := c.layer.Bound(agent); !ok || cur != channel || a.Profile.User == owner {
			continue
		}
		if err := c.saved.forget(agent); err != nil {
			return err
		}
		c.layer.Unbind(agent)
		c.views.mu.Lock()
		delete(c.views.m, agent)
		c.views.mu.Unlock()
	}
	return nil
}

// restore applies the saved bindings at start. One whose agent or channel this node
// no longer has is dropped, and said so in the log.
func (c *streamControl) restore() {
	for agent, b := range c.saved.all() {
		_, err := c.profile(agent)
		switch {
		case err != nil:
			slog.Info("stream binding dropped: no such agent on this node", "agent", agent, "channel", b.Channel)
		case !c.layer.HasChannel(b.Channel):
			slog.Info("stream binding dropped: no such channel", "agent", agent, "channel", b.Channel)
		case c.notOwners(agent, b.Channel) != nil:
			slog.Warn("stream binding dropped: a channel follows only its owner's own agents", "agent", agent, "channel", b.Channel, "reason", c.notOwners(agent, b.Channel))
		default:
			c.apply(agent, b)
			continue
		}
		if err := c.saved.forget(agent); err != nil {
			slog.Warn("stream binding could not be dropped", "agent", agent, "error", err)
		}
	}
}
