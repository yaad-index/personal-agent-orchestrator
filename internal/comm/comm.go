// Package comm is the communication layer (ADR-0009): the one component that
// handles every source. Inbound, it preprocesses a source's input, normalizes
// it to pao's message, stores it and routes it to the agents it addresses.
// Outbound, it is the single conduit by which anything pao says reaches the
// human. A channel is the human-facing subset of sources (ADR-0009 point 1); a
// source kind never reaches an agent (ADR-0001, ADR-0009 point 3).
package comm

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/msgstore"
	"github.com/yaad-index/personal-agent-orchestrator/internal/outfile"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
)

// Inbound is what a source hands the layer, before normalization.
type Inbound struct {
	// Source is the source kind (a chat front, a reminder, a system
	// event). It selects the preprocessor and is otherwise orchestrator-side
	// only: it never reaches the agent.
	Source string
	Sender string
	Text   string
	Kind   core.MessageKind
	// Format is how Text is written: Markdown for an agent's own words, plain
	// otherwise (ADR-0050).
	Format core.Format
	// Reply is the pao id of the message this one answers, when the source can
	// say so by id (ADR-0010 point 3: id-first from the human).
	Reply string
	// ReplyQuote is the fallback: a snippet of the message being answered.
	ReplyQuote  string
	Attachments []core.Attachment
	Target      core.Target
	// Conversation is the conversation on the source channel the message came
	// from: the platform's id for it, which for a private conversation is the
	// sender's id. It is empty where the channel has one conversation. The agent's
	// output in the turn this message starts goes back to it (ADR-0029 point 2).
	Conversation string
	// Allow, when set, narrows the agents Target resolves to: an agent it
	// returns false for is left out, and if none is left the target matches
	// no agent, in the same words as one that does not exist. It is how access
	// bounds routing (ADR-0012 point 4); orchestrator-side only.
	Allow func(core.Profile) bool
}

// Preprocessor does the source-specific work that must happen before routing,
// such as turning a voice note into text or expanding a reminder into a message
// (ADR-0009 point 4).
type Preprocessor interface {
	Preprocess(ctx context.Context, in Inbound) (Inbound, error)
}

// Router is the routing the layer hands normalized messages to.
type Router interface {
	Resolve(t core.Target) ([]core.Profile, error)
	Deliver(ctx context.Context, profiles []core.Profile, m core.Message) []route.Result
}

// Channel is a human front: the human to pao line (ADR-0001, ADR-0009).
type Channel interface {
	Name() string
	// Send hands a message to the human. Whether the platform then delivers it
	// is the platform's affair (ADR-0009 point 6).
	Send(ctx context.Context, m core.Message) error
}

// PrivateChannel is a channel that delivers each message only to the
// conversations the layer picks for it (Handler.Destinations), so a message
// routed to one person's private conversation reaches that person alone.
// SendPrivate sends only through such a channel: a channel that shows every
// message to all who follow it, as the local channel's streams do, or a
// wrapper that does not say it delivers privately, is never handed text meant
// for one person alone (ADR-0162).
type PrivateChannel interface {
	Channel
	DeliversPrivately()
}

// ActionChannel is a channel that shows a message's actions as buttons (ADR-0027
// point 2). Send draws them; a press comes back as a ChannelInbound marked Press.
// CloseActions removes the buttons from what the channel showed for the message
// with pao id id, and shows the outcome there; for a message whose actions it
// did not show, it does nothing. A channel that is not an ActionChannel shows the
// text alone, and every action stays a typed command.
type ActionChannel interface {
	Channel
	CloseActions(ctx context.Context, id, outcome string) error
}

// FileChannel is a channel that can carry a file (ADR-0118 point 8). A channel
// that is not one is passed over when pao sends a file.
type FileChannel interface {
	Channel
	// FileLimit is the largest file of kind, in bytes, the channel carries:
	// the platform's limit, or the adapter's where it is lower.
	FileLimit(kind string) int64
	// SendFiles sends files to one conversation, by the id the layer knows it
	// by, each shown as its kind where the platform has one, else as a
	// document. m is the agent's text with them, rendered as its output is on
	// the channel: the first file's caption, or a message of its own before
	// the files when it is longer than a caption holds. Empty text sends no
	// caption. It stops at the first file that fails.
	SendFiles(ctx context.Context, conversation string, m core.Message, files []outfile.File) error
}

// CloseActions asks every channel that shows buttons to close the ones it showed
// for message id, with the outcome. It is best effort: what fails is returned
// for the caller to log, and a button left showing decides nothing.
func (l *Layer) CloseActions(ctx context.Context, id, outcome string) error {
	var errs []error
	for _, c := range l.channels {
		if ac, ok := c.(ActionChannel); ok {
			if err := ac.CloseActions(ctx, id, outcome); err != nil {
				errs = append(errs, fmt.Errorf("channel %q: %w", c.Name(), err))
			}
		}
	}
	return errors.Join(errs...)
}

// Layer is safe for concurrent use once configured.
type Layer struct {
	store    *msgstore.Store
	router   Router
	pre      map[string]Preprocessor
	media    Media
	channels []Channel

	mu    sync.RWMutex
	bound map[string]string // agent name to the channel its output goes to
	// origins is the origin of each agent's current turn, by agent name
	// (ADR-0029 point 2).
	origins map[string]turn
	// tasked is the turn pao started for a task, by agent name, where the
	// agent's current turn is one (ADR-0088); turnSeq numbers them.
	tasked  map[string]taskTurn
	turnSeq uint64
	// routes holds the route of each agent message while channels are handed it,
	// by message id.
	routes sync.Map
	// bindings are the node's standing bindings (ADR-0029 point 3).
	bindings []Binding

	// identity and recorder serve channel inbound (ReceiveFromChannel).
	identity Identity
	recorder Recorder
	defaults Defaults
	// claimer completes a claim of a conversation as a channel (ADR-0083).
	claimer  Claimer
	commands chatapi.Ops
	// groups are the admitted group conversations: channel, then conversation id,
	// to the group's name and member policy.
	groups map[string]map[string]Group
	// scopes are each channel's owner and one conversation, by channel name.
	scopes map[string]Scope
	// providers are each chat channel's provider, by channel name: identity is
	// the provider's, since a sender's id is the platform connection's.
	providers map[string]string
	// unscoped lifts the scopes, for this package's tests of the routing under
	// them alone. Nothing outside the package can set it.
	unscoped bool
	// unshown is the (channel, sender) pairs already logged as shown nowhere.
	unshown sync.Map

	// operatorAllow bounds the operator's routing; nil narrows nothing.
	operatorAllow func(core.Profile) bool
	// personAllow bounds a person's routing where they do not act as the
	// operator; nil reaches nothing.
	personAllow func(person string, p core.Profile) bool
	// localPerson is the person a command at the node's own channel is made
	// by: the node's owner, whom the operator acts for (ADR-0078).
	localPerson string

	// files is what an agent may send its user and how large (ADR-0118
	// point 7); the sizes are also a command's file's.
	files config.OutboundFiles

	// channelIDs and composites are the composite message id (ADR-0021).
	channelIDs map[string]int
	composites *compositeMap

	// notices keeps each person's notices in their operational folder and
	// says which reach their chat (ADR-0148); nil files none and holds none
	// back. folders are the people whose folder is failing.
	notices NoticeLog
	policy  *noticePolicy
	folders folderFailures
	shown   shownFor
}

// New returns a Layer.
func New(store *msgstore.Store, router Router) *Layer {
	return &Layer{store: store, router: router, pre: make(map[string]Preprocessor), bound: make(map[string]string), origins: map[string]turn{}, tasked: map[string]taskTurn{},
		channelIDs: map[string]int{}, composites: newCompositeMap(DefaultCompositeWindow)}
}

// Preprocess registers the preprocessor for a source kind. Call it before the
// layer starts receiving.
func (l *Layer) Preprocess(source string, p Preprocessor) { l.pre[source] = p }

// AddChannel registers a human front. Call it before the layer starts sending.
func (l *Layer) AddChannel(c Channel) { l.channels = append(l.channels, c) }

// HasChannel reports whether a channel of that name is registered.
func (l *Layer) HasChannel(name string) bool {
	for _, c := range l.channels {
		if c.Name() == name {
			return true
		}
	}
	return false
}

// Channels returns the names of the registered channels, in the order added.
func (l *Layer) Channels() []string {
	out := make([]string, 0, len(l.channels))
	for _, c := range l.channels {
		out = append(out, c.Name())
	}
	return out
}

// Bind sends what the agent says to the named channel only, instead of to every
// channel (ADR-0006 point 1: an agent has its own stream on a channel
// named at launch). Binding an agent again replaces its binding.
func (l *Layer) Bind(agent, channel string) error {
	if !l.HasChannel(channel) {
		return fmt.Errorf("no channel %q", channel)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.bound[agent] = channel
	return nil
}

// Bound returns the channel an agent's output is bound to, if it is bound.
func (l *Layer) Bound(agent string) (string, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	ch, ok := l.bound[agent]
	return ch, ok
}

// Unbind returns the agent's output to every channel.
func (l *Layer) Unbind(agent string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.bound, agent)
}

// Delivery is the outcome of one inbound message.
type Delivery struct {
	Message core.Message
	Results []route.Result
}

// Receive normalizes in, stores it for the agents it addresses and routes it.
// The message is stored before it is delivered, so a quick reply that quotes it
// already finds it. A target that matches no agent is an error and nothing is
// stored.
func (l *Layer) Receive(ctx context.Context, in Inbound) (Delivery, error) {
	if p, ok := l.pre[in.Source]; ok {
		source := in.Source
		var err error
		if in, err = p.Preprocess(ctx, in); err != nil {
			return Delivery{}, fmt.Errorf("preprocess %q: %w", source, err)
		}
	}

	targets, err := l.router.Resolve(in.Target)
	if err != nil {
		return Delivery{}, err
	}
	if in.Allow != nil {
		kept := make([]core.Profile, 0, len(targets))
		for _, t := range targets {
			if in.Allow(t) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			return Delivery{}, route.NoMatch(in.Target)
		}
		targets = kept
	}
	scopes := make([]string, len(targets))
	for i, t := range targets {
		scopes[i] = t.Name
	}

	reply, err := l.resolveReply(in, targets)
	if err != nil {
		return Delivery{}, err
	}

	// Only a channel the layer has is a channel a prefix may name; a source
	// such as an agent's MCP call is none.
	var channel string
	if l.HasChannel(in.Source) {
		channel = in.Source
	}
	msg, err := l.store.Add(core.Message{
		Sender:      in.Sender,
		Kind:        in.Kind,
		Text:        in.Text,
		Channel:     channel,
		Format:      in.Format,
		Reply:       reply,
		Attachments: in.Attachments,
	}, scopes...)
	if err != nil {
		return Delivery{}, err
	}

	claims := l.claimOrigin(in, targets)
	l.mirrorInput(ctx, in, msg, targets)
	results := l.router.Deliver(ctx, targets, msg)
	l.settleOrigin(claims, results)
	return Delivery{Message: msg, Results: results}, nil
}

func (l *Layer) resolveReply(in Inbound, targets []core.Profile) (string, error) {
	switch {
	case in.Reply != "":
		for _, t := range targets {
			if _, err := l.store.GetScoped(t.Name, in.Reply); err != nil {
				return "", fmt.Errorf("reply %q: %w", in.Reply, err)
			}
		}
		return in.Reply, nil
	case in.ReplyQuote != "":
		if len(targets) != 1 {
			return "", errors.New("a quoted reply needs exactly one addressed agent")
		}
		m, err := l.store.Resolve(targets[0].Name, in.ReplyQuote)
		if err != nil {
			return "", err
		}
		return m.ID, nil
	}
	return "", nil
}

// Send is the single conduit to the human for a message an agent's output was
// already rendered into: it stores m in from's scope (so the agent can quote or
// fetch its own output) and hands it to the default stream's targets (planFor),
// not to standing bindings. A channel that fails does not stop the others; the
// errors are joined.
func (l *Layer) Send(ctx context.Context, from string, m core.Message) (core.Message, error) {
	p := l.planFor(from, 0)
	base := p.byRendering[0]
	return l.sendRendered(ctx, from, m, "", base.targets[:base.base], p.covered)
}

// sendTo hands m to the one channel named. A channel that has gone is an error,
// never a silent fall back to every channel: the binding said where it goes.
func (l *Layer) sendTo(ctx context.Context, name string, m core.Message) error {
	for _, c := range l.channels {
		if c.Name() == name {
			if err := l.deliver(ctx, c, m); err != nil {
				return fmt.Errorf("channel %q: %w", name, err)
			}
			return nil
		}
	}
	return fmt.Errorf("channel %q is not registered", name)
}

// notify sends pao's own message to every conversation of every channel, groups
// among them. It is unexported so that nothing outside this package can reach a
// group with a message meant for the operator: that is NotifyOperators, or
// NotifyAgent for a message about one agent. Unlike
// Send it is stored in no agent's scope, so an agent can neither quote nor fetch
// it: what is for the operator alone (ADR-0007 point 2) never reaches an agent
// through the message map.
func (l *Layer) notify(ctx context.Context, m core.Message) (core.Message, error) {
	m.Kind = core.MessageSystemEvent
	stored, err := l.store.Add(m)
	if err != nil {
		return core.Message{}, err
	}
	return stored, l.fanOut(ctx, stored)
}

// notifyOn is notify to the one channel named, every conversation on it, groups
// among them. A channel that is not registered is an error, never a fall back to
// every channel.
func (l *Layer) notifyOn(ctx context.Context, channel string, m core.Message) (core.Message, error) {
	if !l.HasChannel(channel) {
		return core.Message{}, fmt.Errorf("no channel %q", channel)
	}
	m.Kind = core.MessageSystemEvent
	stored, err := l.store.Add(m)
	if err != nil {
		return core.Message{}, err
	}
	return stored, l.sendTo(ctx, channel, stored)
}

func (l *Layer) fanOut(ctx context.Context, m core.Message) error {
	var errs []error
	for _, c := range l.channels {
		if err := l.deliver(ctx, c, m); err != nil {
			errs = append(errs, fmt.Errorf("channel %q: %w", c.Name(), err))
		}
	}
	return errors.Join(errs...)
}

// ResolveQuote resolves a quote the agent used to reference a message. An
// unresolved or ambiguous quote is reported to the agent, never guessed.
func (l *Layer) ResolveQuote(agent, quote string) (core.Message, error) {
	return l.store.Resolve(agent, quote)
}

// Fetch returns a message by id, only if it is in the agent's scope.
func (l *Layer) Fetch(agent, id string) (core.Message, error) {
	return l.store.GetScoped(agent, id)
}

// React records the human's reaction on a message id. The human sees every
// message, so it is not limited to an agent's scope; an agent reacts through
// ReactAs.
func (l *Layer) React(id, by, emoji string) error {
	return l.store.React(id, by, emoji)
}

// ReactAs records an agent's reaction, only on a message in the agent's scope.
// A message outside it is reported as not found.
func (l *Layer) ReactAs(agent, id, emoji string) error { return l.store.ReactAs(agent, id, emoji) }

// ReactNative targets only the original inbound copy. Mirrors may have
// different readers and must never be selected as a fallback.
func (l *Layer) ReactNative(ctx context.Context, agent, id, emoji string) error {
	m, err := l.Fetch(agent, id)
	if err != nil {
		return err
	}
	composite, _ := l.CompositeOf(id)
	native, ok := l.NativeOf(m.Channel, composite)
	if ok && m.Channel != "" {
		for _, c := range l.channels {
			r, supported := c.(interface {
				ReactNative(context.Context, string, string) error
			})
			if supported && c.Name() == m.Channel {
				if err := r.ReactNative(ctx, native, emoji); err != nil {
					return err
				}
				return l.ReactAs(agent, id, emoji)
			}
		}
	}
	return errors.New("original platform message unavailable")
}

// Reference restricts both lookup forms to this lifetime of the agent.
func (l *Layer) Reference(agent, id, quote string, since time.Time) (core.Message, error) {
	if id == "" {
		return l.store.ResolveSince(agent, quote, since)
	}
	m, err := l.Fetch(agent, id)
	if err == nil && m.Time.Before(since) {
		return core.Message{}, msgstore.ErrNotFound
	}
	return m, err
}
