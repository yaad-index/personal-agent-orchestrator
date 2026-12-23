package comm

import (
	"context"
	"fmt"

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
