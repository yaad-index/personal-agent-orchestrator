// Package local connects operator chat to the communication layer (ADR-0009).
package local

import (
	"context"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const (
	// Source is the source kind the channel stamps on inbound messages.
	Source = "local"

	subscriberBuf = 64
)

// Layer is the part of the communication layer the channel uses.
type Layer interface {
	// ReceiveAsOperator routes a message from the operator, bounded by what the
	// operator may reach.
	ReceiveAsOperator(ctx context.Context, in comm.Inbound) (comm.Delivery, error)
	// CommandAsOperator runs a /pao command (ADR-0026); ok is false for text that
	// is not one.
	CommandAsOperator(ctx context.Context, in comm.Inbound) (reply string, d *comm.Delivery, ok bool, err error)
	React(id, by, emoji string) error
}

// Channel delivers messages to connected operator streams.
type Channel struct {
	layer Layer
	mu    sync.Mutex
	subs  map[chan core.Message]struct{}
}

var _ comm.Broadcaster = (*Channel)(nil)

func New(layer Layer) *Channel {
	return &Channel{layer: layer, subs: make(map[chan core.Message]struct{})}
}

// Name implements comm.Channel.
func (s *Channel) Name() string { return Source }

// Broadcasts marks the channel as one that shows every message to every
// stream: it has no private conversation (comm.Broadcaster).
func (s *Channel) Broadcasts() {}

// Send implements comm.Channel: it hands m to every connected stream. A stream
// that has fallen too far behind is dropped rather than allowed to block the
// conduit; its client reconnects.
func (s *Channel) Send(_ context.Context, m core.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- m:
		default:
			delete(s.subs, ch)
			close(ch)
		}
	}
	return nil
}

// Subscribe returns the stream and a function to detach it.
func (s *Channel) Subscribe() (<-chan core.Message, func()) {
	ch := make(chan core.Message, subscriberBuf)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		if _, still := s.subs[ch]; still {
			delete(s.subs, ch)
			close(ch)
		}
		s.mu.Unlock()
	}
}

// Subscribers is a test hook that returns the current number of connected streams.
func (s *Channel) Subscribers() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.subs) }

// Post handles operator commands before routing ordinary messages.
func (s *Channel) Post(ctx context.Context, in comm.Inbound) (*comm.Delivery, string, error) {
	in.Source = Source
	reply, d, command, err := s.layer.CommandAsOperator(ctx, in)
	if command || err != nil {
		return d, reply, err
	}
	delivery, err := s.layer.ReceiveAsOperator(ctx, in)
	return &delivery, "", err
}

// React forwards an operator reaction to the communication layer.
func (s *Channel) React(id, by, emoji string) error {
	return s.layer.React(id, by, emoji)
}
