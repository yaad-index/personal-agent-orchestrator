package comm

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

type deliveryPurpose int

const (
	baseChannel deliveryPurpose = iota
	notificationChannel
	permissionAskChannel
)

// AskAgent sends a gate question using each recipient's permission-ask channel.
func (l *Layer) AskAgent(ctx context.Context, agent string, m core.Message) (core.Message, error) {
	return l.sendAgentNotice(ctx, agent, m, permissionAskChannel)
}

// NotifyAgent sends a notice using each recipient's notification channel.
// Explicit stderr bindings take precedence for both notices and questions.
//
// A stderr destination is shown the message only if every one of its readers may
// see it (point 6). One that may not is held back and logged once, never
// replaced by another. Where the agent's stderr bindings leave no conversation at
// all, nothing is sent and an error says so: a question nobody is shown cannot
// be answered.
func (l *Layer) NotifyAgent(ctx context.Context, agent string, m core.Message) (core.Message, error) {
	return l.sendAgentNotice(ctx, agent, m, notificationChannel)
}

func (l *Layer) sendAgentNotice(ctx context.Context, agent string, m core.Message, purpose deliveryPurpose) (core.Message, error) {
	m.Kind = core.MessageSystemEvent
	defer l.sent(ctx, agent, m)
	targets, err := l.stderrTargets(agent, m, purpose)
	if err != nil {
		return core.Message{}, err
	}
	if len(targets) == 0 && m.Notice != nil {
		return m, nil
	}
	stored, err := l.store.Add(m)
	if err != nil {
		return core.Message{}, err
	}
	return stored, l.sendRouted(ctx, stored, outRoute{targets: targets})
}

// stderrTargets returns where pao's message m about agent goes.
func (l *Layer) stderrTargets(agent string, m core.Message, purpose deliveryPurpose) ([]target, error) {
	bs := l.bindingsOf(agent, StreamStderr)
	if len(bs) == 0 {
		if user := l.userOf(agent); user != "" && l.identity != nil {
			return l.permissionTargets(agent, user, m, purpose)
		}
		return l.operatorsPrivately(agent, m, purpose), nil
	}
	var out []target
	first := map[origin]string{}
	for _, b := range bs {
		for _, at := range l.resolve(b.To) {
			if d, seen := first[at]; seen {
				l.warnSameConversation(agent, StreamStderr, d, b.To.String())
				continue
			}
			first[at] = b.To.String()
			if !l.noticeMay(at, m) {
				if _, warned := l.unshown.LoadOrStore("stderr\x00"+agent+"\x00"+b.To.String(), true); !warned {
					slog.Warn("stderr destination held back: a reader of it may not see pao's messages about the agent", "agent", agent, "destination", b.To.String())
				}
				continue
			}
			out = append(out, target{kind: toStderr, at: at, dest: b.To.String(), agent: agent})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("agent %q: no stderr destination shows pao's message", agent)
	}
	return out, nil
}

// operatorsPrivately is where pao's message m, about agent or about the node,
// goes to the operators: each operator once, on the one channel pao reaches
// them on (ADR-0081), and every channel no one owns, such as the local channel.
func (l *Layer) operatorsPrivately(agent string, m core.Message, purpose deliveryPurpose) []target {
	if l.unscoped {
		var out []target
		for _, ch := range l.Channels() {
			out = append(out, target{kind: toPrivate, at: origin{channel: ch}, agent: agent})
		}
		return out
	}
	// A channel no one owns, the local channel, shows the node's messages as
	// it always has, by the node owner's chat level (ADR-0148).
	var out []target
	if l.unownedWants(m, purpose) {
		out = l.unowned(agent)
	}
	// Each operator is reached once, on their one channel (ADR-0081). Every
	// operator is asked, not only those who own a channel: deciding a notice
	// for one writes it to their operational folder, which they have whether
	// or not pao can reach them in chat (ADR-0148 point 2).
	if l.identity == nil {
		return out
	}
	for _, op := range l.identity.OperatorSubjects() {
		if t, ok := l.reachTarget(op, agent, m, purpose); ok {
			out = append(out, t)
		}
	}
	return out
}

// unowned is every channel no one owns, such as the local channel, as a
// target for pao's message about agent.
func (l *Layer) unowned(agent string) []target {
	var out []target
	for _, ch := range l.Channels() {
		if _, scoped := l.scopes[ch]; !scoped {
			out = append(out, target{kind: toPrivate, at: origin{channel: ch}, agent: agent})
		}
	}
	return out
}

// operatorOwners is every operator who owns a channel, by name.
func (l *Layer) operatorOwners() []string {
	var out []string
	for _, s := range l.scopes {
		if l.identity.IsOperator(s.Owner) && !slices.Contains(out, s.Owner) {
			out = append(out, s.Owner)
		}
	}
	slices.Sort(out)
	return out
}

// Reaches is the one channel pao reaches a person on with what it says to them
// (ADR-0081), and whether they set it. It is the channel they set (their
// permission channel, ADR-0058 point 6) while it is still one of theirs.
// Otherwise it is the first of their channels in the configuration's order, a
// private one before a group's; pao's message goes there
// to them privately, never into a group they did not choose. It is false for a
// person with no channel pao can show a message in.
func (l *Layer) Reaches(person string) (channel string, set, ok bool) {
	return l.deliveryChannel(person, baseChannel)
}

func (l *Layer) deliveryChannel(person string, purpose deliveryPurpose) (channel string, set, ok bool) {
	ch, notification, ask := l.identity.Channels(person)
	// A removed, reassigned or log-only override falls back to the current base.
	if purpose == notificationChannel && notification != "" && l.ownChannel(person, notification) {
		return notification, true, true
	}
	if purpose == permissionAskChannel && ask != "" && l.ownChannel(person, ask) {
		return ask, true, true
	}
	if ch != "" {
		if l.ownChannel(person, ch) {
			return ch, true, true
		}
		if _, seen := l.unshown.LoadOrStore("permission\x00"+person+"\x00"+ch, true); !seen {
			slog.Warn("a person's channel is not a channel of theirs; the first of theirs is used", "user", person, "channel", ch)
		}
	}
	first := ""
	for _, ch := range l.Channels() {
		if !l.ownChannel(person, ch) {
			continue
		}
		if l.scopes[ch].Conversation == "" {
			return ch, false, true
		}
		if first == "" {
			first = ch
		}
	}
	return first, false, first != ""
}

// ownChannel reports whether ch is a channel of person's that can show pao's
// message: registered and theirs.
func (l *Layer) ownChannel(person, ch string) bool {
	s, ok := l.scopes[ch]
	return ok && s.Owner == person && l.HasChannel(ch)
}

// reachTarget is where pao's message m about agent goes for person: their one
// channel, privately, or in the group that channel is when they chose it.
func (l *Layer) reachTarget(person, agent string, m core.Message, purpose deliveryPurpose) (target, bool) {
	if purpose == notificationChannel && !l.chatWants(person, m) {
		return target{}, false
	}
	ch, set, ok := l.deliveryChannel(person, purpose)
	if !ok {
		return target{}, false
	}
	s := l.scopes[ch]
	if s.Conversation == "" || !set {
		return target{kind: toPrivate, at: origin{channel: ch}, agent: agent}, true
	}
	at := origin{channel: ch, conversation: s.Conversation}
	if !l.noticeMay(at, m) {
		return target{}, false
	}
	return target{kind: toStderr, at: at, dest: ch, agent: agent}, true
}

// userOf is the user agent belongs to, by its profile; "" for none.
func (l *Layer) userOf(agent string) string {
	ps, err := l.router.Resolve(core.Target{Kind: core.ByName, Value: agent})
	if err != nil || len(ps) != 1 || ps[0].Name != agent {
		return ""
	}
	return ps[0].User
}

// permissionTargets is where pao's message m about agent, of user, goes: the one
// channel pao reaches the user on (Reaches, ADR-0081). Operators also receive notices
// for non-operators, including questions about node administration.
func (l *Layer) permissionTargets(agent, user string, m core.Message, purpose deliveryPurpose) ([]target, error) {
	var out []target
	if t, ok := l.reachTarget(user, agent, m, purpose); ok {
		out = append(out, t)
	}
	operator := l.identity.IsOperator(user)
	if !operator {
		out = append(out, l.operatorsPrivately(agent, m, purpose)...)
	}
	// An operator pao reaches on no channel of theirs, as the node's owner is
	// before they have one, is told where the node's operator reads: on the
	// channels no one owns (ADR-0082 point 3). Those are the node owner's, so
	// a notice below the owner's chat level is not shown there; it is filed in
	// both folders, and that is its delivery (ADR-0148).
	if len(out) == 0 && operator && !l.heldBack(user, m, purpose) {
		if !l.unownedWants(m, purpose) {
			return nil, nil
		}
		out = l.unowned(agent)
	}
	// A notice that reaches no chat because the chat level of someone it was
	// decided for held it back, the user's, an operator's or the node owner's,
	// was filed in their folder: that is its delivery (ADR-0148). A permission
	// ask is never held back, so one that reaches no one stays an error.
	if len(out) == 0 && purpose == notificationChannel && m.Notice != nil && l.shown.heldFromAnyone(m.Notice) {
		return nil, nil
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("agent %q: its user %s has no permission channel pao can show a message in", agent, user)
	}
	return out, nil
}

// noticeMay reports whether every reader of a conversation may see pao's message
// m. A channel's one conversation, as on the local channel, is the node
// operator's own.
func (l *Layer) noticeMay(at origin, m core.Message) bool {
	return at.conversation == "" || l.originMay(at, m)
}

// NotifyOperators sends pao's own message about the node, not about one agent,
// such as an account whose budget cannot be read or a task's result, to each
// operator once, on the one channel pao reaches them on (ADR-0081), and to
// every channel no one owns, as an agent's notice goes where it has no stderr
// binding. Never to every conversation as Notify does. Like Notify, it is
// stored in no agent's scope.
func (l *Layer) NotifyOperators(ctx context.Context, m core.Message) (core.Message, error) {
	return l.sendOperators(ctx, m, notificationChannel)
}

// NotifyPerson sends a notice only to the named user's notification channel.
func (l *Layer) NotifyPerson(ctx context.Context, person string, m core.Message) (core.Message, error) {
	if l.identity == nil {
		return core.Message{}, fmt.Errorf("cannot route notice without identities")
	}
	m.Kind = core.MessageSystemEvent
	defer l.sent(ctx, "", m)
	t, ok := l.reachTarget(person, "", m, notificationChannel)
	if !ok {
		if l.shown.heldFromAnyone(m.Notice) {
			return m, nil
		}
		return core.Message{}, fmt.Errorf("no notification channel for %q", person)
	}
	stored, err := l.store.Add(m)
	if err != nil {
		return core.Message{}, err
	}
	return stored, l.sendRouted(ctx, stored, outRoute{targets: []target{t}})
}

func (l *Layer) sendOperators(ctx context.Context, m core.Message, purpose deliveryPurpose) (core.Message, error) {
	m.Kind = core.MessageSystemEvent
	defer l.sent(ctx, "", m)
	targets := l.operatorsPrivately("", m, purpose)
	if len(targets) == 0 && m.Notice != nil {
		return m, nil
	}
	stored, err := l.store.Add(m)
	if err != nil {
		return core.Message{}, err
	}
	return stored, l.sendRouted(ctx, stored, outRoute{targets: targets})
}

// NotifyOperatorsOn is NotifyOperators on the one channel named: each operator's
// private conversation there, never a group on it. A channel that is not
// registered is an error, never a fall back to every channel.
func (l *Layer) NotifyOperatorsOn(ctx context.Context, channel string, m core.Message) (core.Message, error) {
	if !l.HasChannel(channel) {
		return core.Message{}, fmt.Errorf("no channel %q", channel)
	}
	return l.notifyOperators(ctx, m, []string{channel})
}

func (l *Layer) notifyOperators(ctx context.Context, m core.Message, channels []string) (core.Message, error) {
	m.Kind = core.MessageSystemEvent
	var targets []target
	for _, ch := range channels {
		targets = append(targets, target{kind: toPrivate, at: origin{channel: ch}})
	}
	stored, err := l.store.Add(m)
	if err != nil {
		return core.Message{}, err
	}
	return stored, l.sendRouted(ctx, stored, outRoute{targets: targets})
}

// AgentRestarted posts only to attached chats. Unlike normal output it
// never falls back to a turn's origin or a broadcast.
func (l *Layer) AgentRestarted(ctx context.Context, agent, text string) error {
	r := outRoute{about: agent}
	bound, _ := l.Bound(agent)
	for _, ch := range l.Channels() {
		own, ok := l.channelAgent(ch)
		if !ok {
			own, _ = l.DefaultAgent(ch)
		}
		if own != agent && ch != bound {
			continue
		}
		if scope, scoped := l.scopes[ch]; scoped {
			dest := Dest{Kind: DestChannel, Name: ch}
			if scope.Conversation == "" {
				dest = Dest{Kind: DestPrivate, Name: scope.Owner, Channel: ch}
			}
			for _, at := range l.resolve(dest) {
				r.targets = append(r.targets, target{kind: toBinding, at: at, dest: dest.String()})
			}
		} else {
			r.targets = append(r.targets, target{kind: toWide, at: origin{channel: ch}})
		}
	}
	for _, b := range l.bindingsOf(agent, StreamStdout) {
		for _, at := range l.resolve(b.To) {
			r.targets = append(r.targets, target{kind: toBinding, at: at, dest: b.To.String()})
		}
	}
	if len(r.targets) == 0 {
		return nil
	}
	m, err := l.store.Add(core.Message{Sender: core.Pao, Kind: core.MessageSystemEvent, Text: text})
	if err != nil {
		return err
	}
	return l.sendRouted(ctx, m, r)
}

// AskOperators sends an operator decision on each operator's permission channel.
func (l *Layer) AskOperators(ctx context.Context, m core.Message) (core.Message, error) {
	return l.sendOperators(ctx, m, permissionAskChannel)
}

// RecordOperators files an event whose chat delivery is handled by an ask.
func (l *Layer) RecordOperators(ctx context.Context, m core.Message) {
	defer l.sent(ctx, "", m)
	l.operatorsPrivately("", m, notificationChannel)
}

// AskPerson delivers a gate question only on its owner's permission channel.
// A private channel addresses the owner's verified handles directly, without
// the operator recipients of a general system notice.
func (l *Layer) AskPerson(ctx context.Context, person, agent string, m core.Message) (core.Message, error) {
	if person == "" || l.identity == nil || l.userOf(agent) != person {
		return core.Message{}, fmt.Errorf("no approval recipient for %q", agent)
	}
	m.Kind = core.MessageSystemEvent
	t, ok := l.reachTarget(person, agent, m, permissionAskChannel)
	if !ok {
		return core.Message{}, fmt.Errorf("no permission channel for %q", person)
	}
	targets := []target{t}
	if t.kind == toPrivate {
		targets = nil
		for _, sender := range l.identity.Senders(person, l.providerOf(t.at.channel)) {
			if sender != "" {
				targets = append(targets, target{kind: toPersonal, agent: agent, at: origin{channel: t.at.channel, conversation: sender}})
			}
		}
		if len(targets) == 0 {
			return core.Message{}, fmt.Errorf("no registered handle for %q", person)
		}
	}
	stored, err := l.store.Add(m)
	if err != nil {
		return core.Message{}, err
	}
	return stored, l.sendRouted(ctx, stored, outRoute{targets: targets})
}
