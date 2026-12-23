package gateway

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"

	model "github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"

	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/outfile"
)

var _ comm.FileChannel = (*Face)(nil)

// FileLimit implements comm.FileChannel: every kind up to maxDocument. The
// service shows an image or a video it carries in place, so each kind goes as
// an attachment.
func (f *Face) FileLimit(string) int64 { return maxDocument }

// SendFiles implements comm.FileChannel: one message per file, the first
// carrying m's text where it fits in one message, and the text before them
// where it does not (ADR-0118 point 5). A voice note goes as an attachment:
// the service's own voice message needs what pao does not make.
func (f *Face) SendFiles(ctx context.Context, conversation string, m core.Message, files []outfile.File) error {
	return f.a.sendFiles(ctx, f.name, conversation, m, files)
}

func (a *Adapter) sendFiles(ctx context.Context, channel, conversation string, m core.Message, files []outfile.File) error {
	for _, f := range files {
		if len(f.Data) > maxDocument {
			return errFileTooLarge
		}
	}
	var caption piece
	if m.Text != "" {
		ps := pieces(a.compose(channel, m, conversation), a.limit)
		if len(ps) == 1 {
			caption = ps[0]
		} else {
			for _, p := range ps {
				if _, _, err := a.send(ctx, conversation, p, nil); err != nil {
					return err
				}
			}
		}
	}
	ch, err := a.resolve(ctx, conversation)
	if err != nil {
		return err
	}
	for i, f := range files {
		c := piece{}
		if i == 0 {
			c = caption
		}
		post := func(text string) error {
			_, err := a.api.CreateMessage(ch, model.MessageCreate{
				Content: text, Files: []*model.File{{Name: f.Name, Reader: bytes.NewReader(f.Data)}},
				AllowedMentions: noMentions, Flags: model.MessageFlagSuppressEmbeds,
			}, rest.WithCtx(ctx))
			return err
		}
		err := post(c.text)
		if err != nil && c.text != c.plain && status(err) == http.StatusBadRequest {
			slog.Warn("channel's formatting was refused, sending the caption as plain text", "provider", a.name, "error", a.describe(err))
			err = post(c.plain)
		}
		if err != nil {
			return a.describe(err)
		}
	}
	return nil
}
