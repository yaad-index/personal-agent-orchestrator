package comm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// The kinds of rejection a Recorder is told, matching the record's own.
const (
	RecordMessage      = "message"
	RecordRegistration = "registration"
	RecordClaim        = "claim"
)

// The only words an unbound or unprivileged sender is ever sent. They are fixed:
// they say nothing of who exists, what is bound, or why (ADR-0019 point 5,
// ADR-0020 point 3).
const (
	ReplyRegistered = "registered."
	ReplyRefused    = "not accepted."
	ReplyNoAccess   = "no access."
	// ReplyNoPreprocessor refuses an admitted inbound of a kind pao cannot yet
	// turn into something an agent reads; %s is the kind.
	ReplyNoPreprocessor = "pao cannot take a %s here yet, so it was not passed on; send it as text."
)

// ReplyNotACommand answers an operator's press whose payload is not a pao command.
const ReplyNotACommand = "that button is not a pao command."

// ReplyNoFiles answers a command that sends a file, on a channel that carries
// text alone (ADR-0052 point 5).
const ReplyNoFiles = "this channel can't carry files."

// ErrRecord wraps a failure to keep the record of a rejected inbound. It is for the
// adapter to log; the sender, who may be a stranger, is told nothing of it.
var ErrRecord = errors.New("could not record a rejected inbound")

// ErrNoIdentity means the layer was not given an identity store, so a channel
// inbound has no way to be attributed and none is accepted.
var ErrNoIdentity = errors.New("no identity store: channel inbound is not accepted")

// Identity is what the layer asks about a channel sender (ADR-0019 points 3 to 5,
// ADR-0020, ADR-0022).
type Identity interface {
	// Resolve returns the subject a (channel, sender) pair is bound to.
	Resolve(channel, sender string) (subject string, ok bool)
	// Register completes a registration if secret is a valid invitation for a free
	// pair.
	Register(channel, sender, secret string) (subject string, ok bool)
	// IsOperator reports whether the subject is flagged operator, read afresh.
	IsOperator(subject string) bool
	// Operators returns the sender ids on the channel that resolve to an
	// operator-flagged subject, read afresh.
	Operators(channel string) []string
	// OperatorSubjects returns every subject flagged operator, by name, read
	// afresh, whether or not they own a channel.
	OperatorSubjects() []string
	// Senders returns the sender ids on the channel bound to the subject, read
	// afresh.
	Senders(subject, channel string) []string
	// Channels reads current preferences. Empty overrides follow the base.
	Channels(subject string) (base, notification, ask string)
}

// Recorder keeps what the layer did not act on (ADR-0019 point 7). It is write-only
// from here: nothing the layer holds reads the record back.
type Recorder interface {
	Record(channel, sender, name, kind, reason, payload string) error
}

// ChannelInbound is what a channel adapter hands the layer for one incoming
// message (ADR-0020 point 5).
type ChannelInbound struct {
	Reaction       string
	RemoveReaction bool
	// Channel is the configured channel's name, the namespace of its bindings.
	// An adapter that carries several channels leaves it empty and names its
	// Provider; the layer places the inbound in one of the provider's channels.
	Channel string
	// Provider is the provider the inbound came through, when Channel is empty.
	Provider string
	// Sender is the platform's authenticated per-sender id (ADR-0019 point 2),
	// never a value read from the message text.
	Sender string
	// SenderName is the name the platform shows for the sender, kept only in
	// the record of a rejection. It is the sender's own choosing and decides
	// nothing.
	SenderName string
	// Text is the message text, or, for a registration, the secret presented.
	Text string
	// Registration marks the registration entry point: Text is a secret and not
	// a message.
	Registration bool
	// Claim marks a claim of the conversation as a channel (ADR-0083): Text is
	// the token and not a message.
	Claim bool
	// Native is the platform's own id for this message. The layer forms the
	// composite from it and the channel's id (ADR-0021 point 5).
	Native string
	// ReplyNative is the platform's own id for the message this one answers, when
	// the platform says so. It is resolved through the composite map; one that
	// does not resolve falls back to ReplyQuote.
	ReplyNative string
	// Target says which agents the message is for.
	Target core.Target
	// Reply and ReplyQuote reference the message this one answers, as for Inbound.
	Reply      string
	ReplyQuote string
	// Raw is the platform payload, kept only in the record of a rejection.
	Raw string
	// Media is the kind of a non-text inbound, such as a voice note or a photo,
	// as the adapter names it; empty for text. Text is then its caption, if it
	// has one. Such an inbound is preprocessed by its kind before an agent sees
	// it, and one of a kind pao has no preprocessor for is refused, never
	// delivered (ADR-0045 point 5); none is preprocessed for a sender who is not
	// admitted.
	Media string
	// Attachment is what a non-text inbound carries, when it carries content
	// pao can take: its name, MIME type and the adapter's reference to fetch it
	// by, never the content. Size is its size as the platform says, 0 when it
	// does not.
	Attachment *core.Attachment
	Size       int64
	// Seconds is a recording's length as the platform says, 0 when it does
	// not or the attachment is no recording.
	Seconds int
	// Press marks a button press (ADR-0027 point 4): Text is the command the
	// button carries, and Sender the platform's authenticated sender of the press.
	// A press is only ever a command; one that is not is refused and never routed.
	Press bool
	// Pressed is the platform's own id for the message whose button was pressed,
	// when the platform says so.
	Pressed string
	// Group marks a message from a group conversation, and Conversation is the
	// platform's id for that conversation. A group the channel does not admit is
	// denied whoever the sender is (ADR-0019 point 6, ADR-0028 point 1): the layer
	// records it and routes nothing, replies with nothing, and never reads it as a
	// registration. In an admitted group, a sender the group's member policy admits
	// is served as in a private conversation; anyone else is recorded and nothing
	// is said in the group (ADR-0028 point 2).
	Group        bool
	Conversation string
	// Join marks the platform's report that Sender joined the group conversation.
	// A join the group's member policy does not admit is recorded (ADR-0028
	// point 5); nothing is routed or answered either way.
	Join bool
	// MovedTo marks the platform's report that the group conversation moved to a
	// new id: Conversation is the old id and MovedTo the new one. It is recorded so
	// the operator can list the new id; the new id is not admitted by it.
	MovedTo string
}

// PolicyOperators is the member policy of a group that admits only subjects
// routed as the operator (ADR-0028 point 2).
const PolicyOperators = "operators"

// Group is one admitted group conversation (ADR-0028 points 1 and 2): the name
// the operator knows it by, and its member policy. The platform's id for the
// conversation is what it is admitted and delivered to.
type Group struct {
	Name   string
	Policy string
	// Topic marks a named topic of a group (ADR-0038 point 10): a conversation of
	// its own for replies and destinations, never one of the channel's
	// conversations as a whole. Its policy is its group's.
	Topic bool
}

// TopicConversation is the conversation of a topic of a group, named by the
// group's id and the topic's id together (ADR-0038 point 9). An adapter names a
// message's conversation this way only where the platform marks the message as
// written in a topic.
func TopicConversation(group, topic string) string { return group + "/" + topic }

// SplitTopic returns the group and the topic of a topic's conversation, and false
// for any other conversation: a group's own or a private one.
func SplitTopic(conversation string) (group, topic string, ok bool) {
	group, topic, ok = strings.Cut(conversation, "/")
	return group, topic, ok && group != "" && topic != ""
}

// SetGroups gives the layer the group conversations each channel admits, by
// channel name and then the platform's conversation id. A group not given is
// refused. Call it before the layer starts receiving.
func (l *Layer) SetGroups(groups map[string]map[string]Group) { l.groups = groups }

// group returns an admitted group, or a named topic of one. A topic that is not
// named is its group's: it is served as its group is, and read by its group's
// readers (ADR-0038 point 10).
func (l *Layer) group(channel, conversation string) (Group, bool) {
	if conversation == "" {
		return Group{}, false
	}
	if g, ok := l.groups[channel][conversation]; ok {
		return g, true
	}
	if parent, _, ok := SplitTopic(conversation); ok {
		g, ok := l.groups[channel][parent]
		return g, ok && !g.Topic
	}
	return Group{}, false
}

// admits reports whether a group's member policy lets subject act in it. A policy
// it does not know admits no one.
func (l *Layer) admits(policy, subject string) bool {
	switch policy {
	case PolicyOperators:
		return l.identity.IsOperator(subject)
	}
	return false
}

// ChannelResult is what the adapter does next. Reply is the text to send the
// sender, empty to send nothing; Delivery is set when the message was routed.
// Addressed is set when the message was a command naming an agent or a tag: it is
// the sender's explicit address, which an adapter may keep as the sticky one.
type ChannelResult struct {
	Reply     string
	Delivery  *Delivery
	Addressed *core.Target
	// File is a file a command sends to its caller alone (ADR-0052): the
	// adapter sends it to the sender's own conversation, or answers that the
	// channel can't carry files.
	File *chatapi.File
	// Private is a reply for the sender alone (ADR-0101): the adapter sends it
	// to the sender's own conversation, also from a group, and says in a group
	// at most that it could not.
	Private bool
}

// Defaults is each channel's default agent (ADR-0023 point 5).
type Defaults interface {
	Get(channel string) (agent string, ok bool)
}

// SetDefaults gives the layer the channels' default agents. Call it before the
// layer starts receiving.
func (l *Layer) SetDefaults(d Defaults) { l.defaults = d }

// DefaultAgent returns the channel's default agent: the one that answers an inbound
// naming no agent, and whose output on that channel carries no name prefix
// (ADR-0023 point 5).
func (l *Layer) DefaultAgent(channel string) (string, bool) {
	if l.defaults == nil {
		return "", false
	}
	return l.defaults.Get(channel)
}

// DefaultAgentIn returns the default agent of a conversation on a channel: the
// conversation's own, if it has one, and otherwise the channel's (ADR-0038 point
// 5). An admitted group and a named topic may have one of their own, stored under
// their destination name; a topic that is not named has its group's.
func (l *Layer) DefaultAgentIn(channel, conversation string) (string, bool) {
	if l.defaults == nil {
		return "", false
	}
	if g, ok := l.group(channel, conversation); ok {
		if agent, ok := l.defaults.Get(DefaultKey(g.Name)); ok {
			return agent, true
		}
	}
	return l.defaults.Get(channel)
}

// DefaultKey is where an admitted group's or a named topic's own default agent is
// stored among the channels' defaults: under its destination name, which no
// channel's name can be.
func DefaultKey(group string) string { return "group:" + group }

// SetOperatorAccess bounds what the operator's own messages may reach: an agent
// allow returns false for is left out of the operator's routing as if it did not
// exist (ADR-0012 points 2 and 4). Unset, the operator's routing is not narrowed.
// Call it before the layer starts receiving.
func (l *Layer) SetOperatorAccess(allow func(core.Profile) bool) { l.operatorAllow = allow }

// ReceiveAsOperator is Receive for a message from the operator, at the local
// channel or from an operator-flagged subject on a chat channel, bounded by what
// the operator may reach.
func (l *Layer) ReceiveAsOperator(ctx context.Context, in Inbound) (Delivery, error) {
	in.Allow = l.operatorAllow
	return l.Receive(ctx, in)
}

// SetPersonAccess bounds what a person's own messages may reach where they do
// not act as the operator: an agent allow returns false for is left out of their
// routing as if it did not exist (ADR-0012 points 1 and 4). Unset, such a
// person reaches nothing. Call it before the layer starts receiving.
func (l *Layer) SetPersonAccess(allow func(person string, p core.Profile) bool) {
	l.personAllow = allow
}

// SetLocalPerson names the person a command at the node's own channel is made
// by: the node's owner (ADR-0078). Empty, such a command is made by no one known,
// and what needs a person is refused.
func (l *Layer) SetLocalPerson(person string) { l.localPerson = person }

// receiveAs is Receive for a message from person, bounded by what they reach:
// the operator's reach for one flagged operator, their own otherwise.
func (l *Layer) receiveAs(ctx context.Context, person string, in Inbound) (Delivery, error) {
	if l.identity.IsOperator(person) {
		return l.ReceiveAsOperator(ctx, in)
	}
	in.Allow = func(p core.Profile) bool { return l.personAllow != nil && l.personAllow(person, p) }
	return l.Receive(ctx, in)
}

// ownsAChannel reports whether person owns any of the node's chat channels.
func (l *Layer) ownsAChannel(person string) bool {
	for _, s := range l.scopes {
		if s.Owner == person {
			return true
		}
	}
	return false
}

// caller is who a command from person on channel is made by.
func (l *Layer) caller(channel, person string, operator bool) chatapi.Caller {
	permission := false
	if person != "" && !operator {
		ask, _, ok := l.deliveryChannel(person, permissionAskChannel)
		permission = ok && ask == channel
	}
	return chatapi.Caller{Channel: channel, PermissionChannel: permission, By: chatapi.By{Person: person, Operator: operator}, OwnsAChannel: person != "" && l.ownsAChannel(person), Later: l.later(channel, person)}
}

// SetIdentity gives the layer the identity store and the record of rejections that
// channel inbound needs. Call it before the layer starts receiving.
func (l *Layer) SetIdentity(id Identity, rec Recorder) { l.identity, l.recorder = id, rec }

func (l *Layer) reject(in ChannelInbound, kind, reason, payload string) error {
	if l.recorder == nil {
		return nil
	}
	if err := l.recorder.Record(in.Channel, in.Sender, in.SenderName, kind, reason, payload); err != nil {
		return fmt.Errorf("%w: %w", ErrRecord, err)
	}
	return nil
}

// ReceiveFromChannel attributes one inbound message from a channel adapter and
// acts on it.
//
// A registration attempt gets one of two fixed replies, and no other reply says
// whether a sender is bound. A message from a sender with no binding is recorded
// and answered with nothing. A message from a bound subject that is not flagged
// operator is recorded as outside access and answered with a fixed refusal; it is
// never routed. A message from a subject flagged operator is routed as the
// operator, attributed under the subject's own name (ADR-0022 points 3 and 4). The
// flag is read here, per message (ADR-0022 point 5).
//
// The message goes to the agent the adapter's target names (an explicit address,
// or the sender's sticky one); failing that, to the author of the message it
// replies to; failing that, to the channel's default agent (ADR-0023 point 4).
//
// An error from recording is returned for the adapter to log; it is never text to
// send the sender.
func (l *Layer) ReceiveFromChannel(ctx context.Context, in ChannelInbound) (ChannelResult, error) {
	if l.identity == nil {
		return ChannelResult{}, ErrNoIdentity
	}

	// An inbound a provider hands over is placed in one of its channels. One
	// that is none of them is the provider's own, recorded under its name; only
	// a registration goes on from there, as it binds a sender on the provider.
	if in.Channel == "" && in.Provider != "" {
		ch, ok := l.place(in)
		if !ok {
			ch = in.Provider
		}
		in.Channel = ch
		if !ok && !in.Registration && !in.Claim && !in.Join && in.MovedTo == "" {
			return ChannelResult{}, l.reject(in, RecordMessage, "no channel is this conversation: "+conversationOf(in), in.Raw)
		}
	}

	// A claim is made in the conversation it claims, which is no channel yet
	// or another's, so it is taken before anything a channel decides.
	if in.Claim {
		return l.receiveClaim(ctx, in)
	}

	// Nothing from outside the channel's one conversation, or from anyone but
	// its owner, is acted on or answered: it is recorded, whoever sent it.
	if reason := l.outOfScope(in); reason != "" {
		return ChannelResult{}, l.reject(in, RecordMessage, reason, in.Raw)
	}

	if in.Group {
		return l.receiveFromGroup(ctx, in)
	}

	if in.Registration {
		if _, ok := l.identity.Register(l.providerOf(in.Channel), in.Sender, in.Text); ok {
			return ChannelResult{Reply: ReplyRegistered}, l.reject(in, RecordRegistration, "registered", "")
		}
		return ChannelResult{Reply: ReplyRefused}, l.reject(in, RecordRegistration, "not accepted", "")
	}

	subject, ok := l.identity.Resolve(l.providerOf(in.Channel), in.Sender)
	if !ok {
		return ChannelResult{}, l.reject(in, RecordMessage, "no subject", in.Raw)
	}
	// A channel's owner steers it whether or not they are flagged operator
	// (ADR-0128 point 1); anyone else is acted on only as the operator.
	if s, owned := l.scopes[in.Channel]; !l.identity.IsOperator(subject) && (!owned || s.Owner != subject) {
		return ChannelResult{Reply: ReplyNoAccess}, l.reject(in, RecordMessage, "outside access", in.Raw)
	}
	return l.receiveFromPerson(ctx, in, subject)
}

// receiveFromGroup is ReceiveFromChannel for a message from a group conversation.
// Nothing refused here is answered in the group, where everyone in it would read
// the answer (ADR-0028 point 2).
func (l *Layer) receiveFromGroup(ctx context.Context, in ChannelInbound) (ChannelResult, error) {
	if in.MovedTo != "" {
		moved := "from " + in.Conversation + " to " + in.MovedTo
		if g, ok := l.group(in.Channel, in.Conversation); ok {
			moved = "group " + g.Name + ": " + moved
		}
		return ChannelResult{}, l.reject(in, RecordMessage, "conversation moved", moved)
	}
	// A secret said in a group is read by everyone in it: it is refused and not
	// kept, whether or not the group is admitted (ADR-0028 point 3).
	if in.Registration {
		return ChannelResult{}, l.reject(in, RecordRegistration, "from a group", "")
	}
	g, ok := l.group(in.Channel, in.Conversation)
	if !ok {
		if in.Join {
			return ChannelResult{}, nil
		}
		// The record names the conversation, so the operator can admit it by
		// the id the platform gives it (ADR-0028 point 1).
		reason := "group"
		if in.Conversation != "" {
			reason += " " + in.Conversation
		}
		return ChannelResult{}, l.reject(in, RecordMessage, reason, in.Raw)
	}
	subject, bound := l.identity.Resolve(l.providerOf(in.Channel), in.Sender)
	admitted := bound && l.admits(g.Policy, subject)
	// A refusal in an admitted group is recorded under the group's name, the
	// handle the operator gave it.
	where := " in group " + g.Name
	switch {
	case in.Join && admitted:
		return ChannelResult{}, nil
	case in.Join:
		return ChannelResult{}, l.reject(in, RecordMessage, "joined outside policy"+where, "")
	case !bound:
		return ChannelResult{}, l.reject(in, RecordMessage, "no subject"+where, in.Raw)
	case !admitted:
		return ChannelResult{}, l.reject(in, RecordMessage, "outside access"+where, in.Raw)
	}
	return l.receiveFromPerson(ctx, in, subject)
}

// receiveFromPerson acts on an inbound from a person: one routed as the
// operator, in a private conversation or an admitted group alike (ADR-0028 point
// 4), or a channel's owner in their own channel (ADR-0128 point 2). What it
// reaches is what the person reaches.
func (l *Layer) receiveFromPerson(ctx context.Context, in ChannelInbound, subject string) (ChannelResult, error) {
	if in.Reaction != "" {
		id, ok := l.ResolveComposite(FormatComposite(l.channelIDs[in.Channel], in.Native))
		if !ok {
			return ChannelResult{}, nil
		}
		if in.RemoveReaction {
			return ChannelResult{}, l.store.Unreact(id, subject, in.Reaction)
		}
		return ChannelResult{}, l.React(id, subject, in.Reaction)
	}
	// Media is taken for its agent, or refused with the reason, never delivered
	// raw and never dropped unseen (ADR-0045 point 5).
	if in.Media != "" {
		return l.receiveMedia(ctx, in, subject)
	}
	if in.Press && !chatapi.Is(in.Text) {
		return ChannelResult{Reply: ReplyNotACommand}, l.reject(in, RecordMessage, "press not a command", in.Raw)
	}

	// A /pao command is pao's, whatever the target the adapter brings (ADR-0026
	// point 1). One that addresses an agent or a tag routes its message there.
	var addressed *core.Target
	if chatapi.Is(in.Text) {
		res := chatapi.Run(ctx, l.commandOps(), l.caller(in.Channel, subject, l.identity.IsOperator(subject)), in.Text)
		if res.Address == nil {
			if res.File != nil {
				if err := l.fileFits(in.Channel, config.FileKindDocument, len(res.File.Data)); err != nil {
					// It names the file, so it goes where the file would have.
					return ChannelResult{Reply: fmt.Sprintf("%s: %v", res.File.Name, err), Private: true}, nil
				}
			}
			return ChannelResult{Reply: res.Reply, File: res.File, Private: res.Private}, nil
		}
		addressed = res.Address
		in.Target, in.Text = *res.Address, res.Text
	}

	reply := l.replyOf(in)
	target := in.Target
	if target.Kind == 0 {
		// A reply to an agent's message with no address goes to that agent.
		target = l.repliedTo(reply)
	}
	conversation := in.Sender
	if in.Group {
		conversation = in.Conversation
	}
	if target.Kind == 0 {
		if agent, ok := l.DefaultAgentIn(in.Channel, conversation); ok {
			target = core.Target{Kind: core.ByName, Value: agent}
		}
	}
	// A channel reaches its own agent and no other (ADR-0058 point 4).
	if reply := l.onlyItsAgent(in.Channel, target); reply != "" {
		return ChannelResult{Reply: reply}, nil
	}
	d, err := l.receiveAs(ctx, subject, Inbound{
		Source:       in.Channel,
		Sender:       subject,
		Text:         in.Text,
		Target:       target,
		Reply:        reply,
		ReplyQuote:   in.ReplyQuote,
		Conversation: conversation,
	})
	if err != nil {
		return ChannelResult{}, err
	}
	l.noteComposite(in.Channel, in.Native, d.Message.ID)
	return ChannelResult{Delivery: &d, Addressed: addressed}, nil
}

// SetCommands gives the layer the operations pao's chat commands run (ADR-0026
// point 2). Unset, a steering command is answered that it is not available. Call
// it before the layer starts receiving.
func (l *Layer) SetCommands(ops chatapi.Ops) { l.commands = ops }

func (l *Layer) commandOps() chatapi.Ops {
	if l.commands == nil {
		return noCommands{}
	}
	return l.commands
}

// errNoCommands is the answer to a steering command on a layer given no
// operations. It is a refusal of pao's own, so chat answers it in its words.
var errNoCommands = apitypes.Wrap(apitypes.ErrConflict, errors.New("this command is not available on this node"))

type noCommands struct{}

func (noCommands) SetStream(context.Context, chatapi.By, string, string, int) error {
	return errNoCommands
}
func (noCommands) View(context.Context, chatapi.By, string, string) error { return errNoCommands }
func (noCommands) BrowserLink(context.Context, chatapi.By, string) (chatapi.BrowserLink, error) {
	return chatapi.BrowserLink{}, errNoCommands
}
func (noCommands) Log(context.Context, chatapi.By, string, string) error { return errNoCommands }
func (noCommands) Decide(context.Context, chatapi.By, string, string, string) error {
	return errNoCommands
}

func (noCommands) Choose(context.Context, chatapi.By, string, string) error { return errNoCommands }
func (noCommands) Agents(context.Context, chatapi.By) ([]chatapi.Agent, error) {
	return nil, errNoCommands
}
func (noCommands) Bind(context.Context, chatapi.By, chatapi.Binding) (chatapi.Binding, error) {
	return chatapi.Binding{}, errNoCommands
}
func (noCommands) Unbind(context.Context, chatapi.By, chatapi.Binding) (chatapi.Binding, error) {
	return chatapi.Binding{}, errNoCommands
}
func (noCommands) Bindings(context.Context, chatapi.By, string) ([]chatapi.Binding, error) {
	return nil, errNoCommands
}
func (noCommands) Spawn(context.Context, chatapi.By, string, string, string, bool, string, ...string) (string, error) {
	return "", errNoCommands
}
func (noCommands) Kill(context.Context, chatapi.By, string, bool) (chatapi.Killed, error) {
	return chatapi.Killed{}, errNoCommands
}
func (noCommands) File(context.Context, chatapi.By, string, string) (chatapi.File, error) {
	return chatapi.File{}, errNoCommands
}

func (noCommands) Mode(context.Context, chatapi.By, string, string) (chatapi.AgentMode, error) {
	return chatapi.AgentMode{}, errNoCommands
}
func (noCommands) Tags(context.Context, chatapi.By) ([]chatapi.Tag, error) {
	return nil, errNoCommands
}
func (noCommands) Profiles(context.Context, chatapi.By) ([]chatapi.Profile, error) {
	return nil, errNoCommands
}
func (noCommands) Channels(context.Context, chatapi.By) ([]chatapi.Channel, error) {
	return nil, errNoCommands
}
func (noCommands) ClaimChannel(context.Context, chatapi.By, chatapi.Channel) (chatapi.Claim, error) {
	return chatapi.Claim{}, errNoCommands
}
func (noCommands) RemoveChannel(context.Context, chatapi.By, string) error { return errNoCommands }
func (noCommands) Control(context.Context, chatapi.By, string, string, string) (chatapi.Result, error) {
	return chatapi.Result{}, errNoCommands
}

// later is how a command's later answer reaches its sender: told to subject alone
// on channel, or to the channel's one conversation when subject is empty.
func (l *Layer) later(channel, subject string) func(context.Context, string) {
	return func(ctx context.Context, text string) {
		if _, err := l.Tell(ctx, channel, subject, core.Message{Sender: "pao", Text: text}); err != nil {
			slog.Warn("a command's later answer could not be sent", "channel", channel, "subject", subject, "error", err)
		}
	}
}

// CommandAsOperator runs a /pao command from the operator at a channel that
// routes as the operator without an identity binding, such as the node's local
// channel. A command that addresses an agent or a tag is routed as the operator's
// message; any other command's answer is returned as reply, for the sender alone.
// ok is false when in.Text is not a command.
func (l *Layer) CommandAsOperator(ctx context.Context, in Inbound) (reply string, d *Delivery, ok bool, err error) {
	if !chatapi.Is(in.Text) {
		return "", nil, false, nil
	}
	c := l.caller(in.Source, l.localPerson, true)
	c.Later = l.later(in.Source, "")
	res := chatapi.Run(ctx, l.commandOps(), c, in.Text)
	if res.File != nil {
		// The local channel carries text alone (ADR-0052 point 5).
		return ReplyNoFiles, nil, true, nil
	}
	if res.Address == nil {
		return res.Reply, nil, true, nil
	}
	in.Target, in.Text = *res.Address, res.Text
	got, err := l.ReceiveAsOperator(ctx, in)
	if err != nil {
		return "", nil, true, err
	}
	return "", &got, true, nil
}
