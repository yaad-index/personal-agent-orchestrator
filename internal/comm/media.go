package comm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Media turns an admitted inbound's attachment into what its agent reads
// (ADR-0045 point 5): it fetches the content through the adapter that
// received it, keeps it where the agent can open it, and says what the agent
// is given in its place.
type Media interface {
	Take(ctx context.Context, in MediaInbound) (MediaTaken, error)
}

// MediaInbound is one admitted inbound's attachment, for one agent.
type MediaInbound struct {
	Channel  string
	Provider string
	// Agent is the agent it goes to.
	Agent string
	// Kind is what the adapter called it, such as "photo" or "voice note".
	Kind       string
	Attachment core.Attachment
	Size       int64
	// Seconds is a recording's length, 0 when unknown.
	Seconds int
	// Caption is the text sent with it, if any.
	Caption string
}

// MediaTaken is an attachment as kept: the text the agent reads in its place,
// and the attachment as stored.
type MediaTaken struct {
	Text       string
	Attachment core.Attachment
}

// ErrNoPreprocessor is a kind of media pao cannot take yet: it is refused with
// the reason, as before there was any preprocessing (ADR-0045 point 5).
var ErrNoPreprocessor = errors.New("no preprocessor for this kind")

// Media replies, each with the kind of media it is about.
const (
	// ReplyMediaNoAgent refuses media sent where there is no agent to take it.
	ReplyMediaNoAgent = "a %s goes to this channel's agent, and this channel has none, so it was not passed on."
	// ReplyMediaFailed refuses media pao could not take, with why.
	ReplyMediaFailed = "pao could not take the %s, so it was not passed on: %v"
)

// SetMedia gives the layer what takes media. Unset, every kind of media is
// refused with the reason. Call it before the layer starts receiving.
func (l *Layer) SetMedia(m Media) { l.media = m }

// receiveMedia acts on an admitted inbound that carries an attachment. Media
// goes to one agent: the one the message answers, or the channel's own. Its
// caption is never read as a command, an address or a registration.
func (l *Layer) receiveMedia(ctx context.Context, in ChannelInbound, subject string) (ChannelResult, error) {
	refuse := func(reply, why string) (ChannelResult, error) {
		return ChannelResult{Reply: reply}, l.reject(in, RecordMessage, why, in.Raw)
	}
	if l.media == nil || in.Attachment == nil {
		return refuse(fmt.Sprintf(ReplyNoPreprocessor, in.Media), "no preprocessor for a "+in.Media)
	}
	reply, conversation := l.replyOf(in), in.Sender
	if in.Group {
		conversation = in.Conversation
	}
	target := l.repliedTo(reply)
	if target.Kind == 0 {
		if agent, ok := l.DefaultAgentIn(in.Channel, conversation); ok {
			target = core.Target{Kind: core.ByName, Value: agent}
		}
	}
	if target.Kind != core.ByName {
		return refuse(fmt.Sprintf(ReplyMediaNoAgent, in.Media), "no agent for a "+in.Media)
	}
	if r := l.onlyItsAgent(in.Channel, target); r != "" {
		return ChannelResult{Reply: r}, nil
	}
	taken, err := l.media.Take(ctx, MediaInbound{
		Channel: in.Channel, Provider: in.Provider, Agent: target.Value, Kind: in.Media,
		Attachment: *in.Attachment, Size: in.Size, Seconds: in.Seconds, Caption: in.Text,
	})
	switch {
	case errors.Is(err, ErrNoPreprocessor):
		return refuse(fmt.Sprintf(ReplyNoPreprocessor, in.Media), "no preprocessor for a "+in.Media)
	case err != nil:
		slog.Warn("media could not be taken", "channel", in.Channel, "kind", in.Media, "agent", target.Value, "error", err)
		return refuse(fmt.Sprintf(ReplyMediaFailed, in.Media, err), in.Media+" not taken: "+err.Error())
	}
	d, err := l.ReceiveAsOperator(ctx, Inbound{
		Source:       in.Channel,
		Sender:       subject,
		Text:         taken.Text,
		Target:       target,
		Reply:        reply,
		ReplyQuote:   in.ReplyQuote,
		Conversation: conversation,
		Attachments:  []core.Attachment{taken.Attachment},
	})
	if err != nil {
		return ChannelResult{}, err
	}
	l.noteComposite(in.Channel, in.Native, d.Message.ID)
	return ChannelResult{Delivery: &d}, nil
}

// replyOf is the pao message an inbound answers, if any.
func (l *Layer) replyOf(in ChannelInbound) string {
	reply := in.Reply
	if reply == "" && in.ReplyNative != "" {
		if n, ok := l.channelIDs[in.Channel]; ok {
			reply, _ = l.composites.id(FormatComposite(n, in.ReplyNative))
		}
	}
	return reply
}

// repliedTo is the agent whose message reply is, as a target; none where reply
// is no agent's message.
func (l *Layer) repliedTo(reply string) core.Target {
	if reply == "" {
		return core.Target{}
	}
	if m, err := l.store.Get(reply); err == nil {
		if _, err := l.router.Resolve(core.Target{Kind: core.ByName, Value: m.Sender}); err == nil {
			return core.Target{Kind: core.ByName, Value: m.Sender}
		}
	}
	return core.Target{}
}
