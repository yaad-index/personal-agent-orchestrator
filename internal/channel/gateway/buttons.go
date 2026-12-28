package gateway

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	model "github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const (
	// maxPayload is the most a button can carry, in characters. An action whose
	// command is longer gets no button; it stays a typed command.
	maxPayload = 100
	// maxLabel is the longest label a button shows, in characters.
	maxLabel = 80
	// perRow and maxRows are how many buttons a row holds and how many rows a
	// message holds. An action past them gets no button.
	perRow, maxRows = 5, 5
	// maxShown is how many messages' buttons are kept for closing. Past it, the
	// oldest are forgotten, and a press on one decides nothing anyway.
	maxShown = 256
)

// shown is one copy of a message that carries buttons: where it is, and its
// text, to show again with the outcome when it is closed.
type shown struct {
	channel, id snowflake.ID
	piece       piece
}

// buttons draws actions as rows of buttons, each carrying its command. An action
// without a label, or whose command does not fit in a button, gets none. It is
// nil when no action gets a button.
func buttons(actions []core.Action) []model.LayoutComponent {
	var all []model.ActionRowSubComponent
	for _, a := range actions {
		if a.Label == "" || a.Command == "" || len([]rune(a.Command)) > maxPayload || len(all) == perRow*maxRows {
			continue
		}
		all = append(all, model.ButtonComponent{Style: model.ButtonStyleSecondary, Label: truncate(a.Label, maxLabel), CustomID: a.Command})
	}
	var rows []model.LayoutComponent
	for len(all) > 0 {
		n := min(perRow, len(all))
		rows = append(rows, model.ActionRowComponent{Components: all[:n]})
		all = all[n:]
	}
	return rows
}

// remember keeps a copy with buttons for closing, dropping the oldest message
// past maxShown.
func (a *Adapter) remember(id string, c shown) {
	if id == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.shown[id]; !ok {
		a.order = append(a.order, id)
		if len(a.order) > maxShown {
			delete(a.shown, a.order[0])
			a.order = a.order[1:]
		}
	}
	a.shown[id] = append(a.shown[id], c)
}

// CloseActions removes the buttons from every copy of message id and shows the
// outcome under its text (ADR-0027 point 6). A message whose buttons were not
// shown here, or were already closed, is left alone.
func (a *Adapter) CloseActions(ctx context.Context, id, outcome string) error {
	a.mu.Lock()
	copies := a.shown[id]
	delete(a.shown, id)
	for i, k := range a.order {
		if k == id {
			a.order = append(a.order[:i:i], a.order[i+1:]...)
			break
		}
	}
	a.mu.Unlock()
	var errs []error
	for _, c := range copies {
		text := closed(c.piece, outcome, a.limit)
		none := []model.LayoutComponent{}
		if _, err := a.api.UpdateMessage(c.channel, c.id, model.MessageUpdate{
			Content: &text, Components: &none, AllowedMentions: noMentions,
		}, rest.WithCtx(ctx)); err != nil {
			errs = append(errs, a.describe(err))
		}
	}
	return errors.Join(errs...)
}

// closed is a copy's text with its outcome under it, kept within limit. A text
// too long for the outcome to fit is cut, as plain words, so no markup is left
// open by the cut.
func closed(p piece, outcome string, limit int) string {
	tail := "\n\n— " + escape([]rune(outcome))
	if units(p.text)+units(tail) <= limit {
		return p.text + tail
	}
	r := []rune(p.plain)
	for len(r) > 0 && units(string(r))+units(tail)+1 > limit {
		r = r[:len(r)-1]
	}
	kept := strings.TrimRight(string(r), "\\")
	return kept + "…" + tail
}

// press hands a button press to the layer as the command the button carries,
// from the service's authenticated presser, and answers it with the layer's
// reply, which only the presser sees (ADR-0027 points 4 and 5).
//
// The service wants a press acknowledged within seconds, so it is acknowledged
// first, as an answer still to come that only the presser sees, and the answer
// is then written into it. An answer longer than one message goes on in more
// such messages.
func (a *Adapter) press(ctx context.Context, ci model.ComponentInteraction) {
	if err := a.api.CreateInteractionResponse(ci.ID(), ci.Token(), model.InteractionResponse{
		Type: model.InteractionResponseTypeDeferredCreateMessage,
		Data: model.MessageCreate{Flags: model.MessageFlagEphemeral},
	}, rest.WithCtx(ctx)); err != nil {
		slog.Warn("channel could not acknowledge a press", "provider", a.name, "error", a.describe(err))
	}
	answer, answered := "", false
	defer func() {
		if !answered {
			a.answer(ctx, ci, answer)
		}
	}()

	who := ci.User()
	command := ci.Data.CustomID()
	if who.ID == 0 || who.Bot || command == "" {
		return
	}
	in := comm.ChannelInbound{
		Provider: a.name, Sender: who.ID.String(), SenderName: nameOf(who),
		Text: command, Raw: truncate(command, 4096), Press: true,
	}
	if ci.Message.ID != 0 {
		in.Pressed = native(ci.Message.ChannelID, ci.Message.ID)
	}
	switch {
	case ci.GuildID() != nil:
		in.Group, in.Conversation = true, ci.Message.ChannelID.String()
	case ci.Message.ID == 0:
		// A press on no message the service names cannot be placed; it is
		// treated as a group's, which is recorded and decides nothing.
		in.Group = true
	}
	res, err := a.h.ReceiveFromChannel(ctx, in)
	switch {
	case errors.Is(err, comm.ErrRecord):
		slog.Error("channel could not record a rejected inbound", "provider", a.name, "error", err)
	case err != nil:
		answer = err.Error()
	case res.File != nil:
		// A file goes to the presser alone, whoever else saw the button
		// (ADR-0052 point 4), in the answer only they see.
		if err := a.answerFile(ctx, ci, res.File, res.Reply); err != nil {
			slog.Warn("channel could not send a file", "provider", a.name, "error", err)
			answer = "the file could not be sent: " + err.Error()
		} else {
			answered = true
		}
	default:
		answer = res.Reply
	}
}

// answer writes the answer to a press into the acknowledgement only the presser
// sees, and the rest of a long one after it. With no answer, the
// acknowledgement is taken away. The answer is marked as pao's.
func (a *Adapter) answer(ctx context.Context, ci model.ComponentInteraction, text string) {
	ps := pieces(markdownless(core.FromPao(text)), a.limit)
	if len(ps) == 0 {
		if err := a.api.DeleteInteractionResponse(ci.ApplicationID(), ci.Token(), rest.WithCtx(ctx)); err != nil {
			slog.Warn("channel could not take back a press's acknowledgement", "provider", a.name, "error", a.describe(err))
		}
		return
	}
	first := ps[0].text
	if _, err := a.api.UpdateInteractionResponse(ci.ApplicationID(), ci.Token(), model.MessageUpdate{
		Content: &first, AllowedMentions: noMentions,
	}, rest.WithCtx(ctx)); err != nil {
		slog.Warn("channel could not answer a press", "provider", a.name, "error", a.describe(err))
		return
	}
	for _, p := range ps[1:] {
		if _, err := a.api.CreateFollowupMessage(ci.ApplicationID(), ci.Token(), model.MessageCreate{
			Content: p.text, AllowedMentions: noMentions, Flags: model.MessageFlagEphemeral,
		}, rest.WithCtx(ctx)); err != nil {
			slog.Warn("channel could not answer a press", "provider", a.name, "error", a.describe(err))
			return
		}
	}
}
