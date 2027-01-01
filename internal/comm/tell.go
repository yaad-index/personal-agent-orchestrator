package comm

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// toSubject is where a message for subject alone goes on channel: the subject's
// private conversations there that pass the reader rule, or, on a channel of one
// conversation such as the local channel, that conversation.
func (l *Layer) toSubject(channel string, one bool, subject, agent string, m core.Message) []target {
	var out []target
	for _, t := range l.subjectTargets(channel, one, subject, agent) {
		if l.noticeMay(t.at, m) {
			out = append(out, t)
		}
	}
	return out
}

// subjectTargets is every conversation of subject alone on channel, before the
// reader rule, which routing applies again to each message.
func (l *Layer) subjectTargets(channel string, one bool, subject, agent string) []target {
	if one {
		return []target{{kind: toSubject, at: origin{channel: channel}, agent: agent}}
	}
	if l.identity == nil {
		return nil
	}
	var out []target
	for _, s := range l.identity.Senders(subject, l.providerOf(channel)) {
		out = append(out, target{kind: toSubject, at: origin{channel: channel, conversation: s}, agent: agent})
	}
	return out
}

// Tell sends pao's message m to subject alone, on channel: the later answer to a
// command the subject sent there (ADR-0026 point 5), such as the outcome of a
// spawn. It goes to the subject's private conversations on the channel, never to
// a group, even when the command was sent in one. On a channel of one
// conversation, such as the local channel, subject is empty and m goes to that
// conversation. Like Notify, m is stored in no agent's scope.
func (l *Layer) Tell(ctx context.Context, channel, subject string, m core.Message) (core.Message, error) {
	m.Kind = core.MessageSystemEvent
	targets := l.toSubject(channel, subject == "", subject, "", m)
	if len(targets) == 0 {
		return core.Message{}, fmt.Errorf("%s has no private conversation an operator reads on %s", subject, channel)
	}
	stored, err := l.store.Add(m)
	if err != nil {
		return core.Message{}, err
	}
	return stored, l.sendRouted(ctx, stored, outRoute{targets: targets})
}

// SendPrivate sends sensitive text to the person's own handle on their base
// channel. It bypasses storage, notice policy, observers and delivery logs.
// A group base channel or multiple handles on its provider are refused without fallback.
// A channel that broadcasts, such as the local one, is refused before it is sent anything.
// Plain Send avoids recording composite IDs even for a NativeSender. Success means
// the adapter selected the destination and returned no error, without a delivery receipt.
func (l *Layer) SendPrivate(ctx context.Context, person, text string) error {
	unreachable := errors.New("no private conversation")
	if person == "" || l.identity == nil {
		return unreachable
	}
	ch, _, ok := l.Reaches(person)
	if !ok || l.scopes[ch].Conversation != "" {
		return unreachable
	}
	provider := l.providerOf(ch)
	senders := l.identity.Senders(person, provider)
	if len(senders) != 1 {
		return unreachable
	}
	to := senders[0]
	if to == "" || strings.HasPrefix(to, "-") || strings.Contains(to, "/") {
		return unreachable
	}
	for name := range l.groups {
		if _, group := l.group(name, to); group && l.providerOf(name) == provider {
			return unreachable
		}
	}

	// Adapters look up destinations synchronously by ID. Keep only the
	// address in the route table and discard errors that may echo the text.
	m := core.Message{ID: "private-" + rand.Text(), Kind: core.MessageSystemEvent, Sender: core.Pao, Text: text}
	at := origin{channel: ch, conversation: to}
	var selected atomic.Bool
	l.routes.Store(m.ID, outRoute{privateSelected: &selected, targets: []target{{kind: toPersonal, at: at}}})
	defer l.routes.Delete(m.ID)
	for _, c := range l.channels {
		if c.Name() == ch {
			// Only a channel that says it delivers where the route says is
			// handed the text: any other might show it to all who follow it
			// before the route is looked at (ADR-0162).
			if _, private := c.(PrivateChannel); !private {
				return unreachable
			}
			if err := c.Send(ctx, m); err != nil {
				return errors.New("private send failed")
			}
			if !selected.Load() {
				return unreachable
			}
			return nil
		}
	}
	return unreachable
}
