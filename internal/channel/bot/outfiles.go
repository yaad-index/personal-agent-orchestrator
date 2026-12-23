package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"

	api "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/outfile"
)

var _ comm.FileChannel = (*Face)(nil)

// captionLimit is the longest caption the service takes, in UTF-16 code units.
const captionLimit = 1024

// maxPhoto is the largest photo the service takes as a photo.
const maxPhoto = 10 << 20

// FileLimit implements comm.FileChannel: a photo up to the service's limit for
// one, anything else up to maxDocument.
func (f *Face) FileLimit(kind string) int64 { return fileLimit(kind) }

func fileLimit(kind string) int64 {
	if kind == config.FileKindPhoto {
		return maxPhoto
	}
	return maxDocument
}

// SendFiles implements comm.FileChannel.
func (f *Face) SendFiles(ctx context.Context, conversation string, m core.Message, files []outfile.File) error {
	at, err := parseAddr(conversation)
	if err != nil {
		return err
	}
	return f.b.sendFiles(ctx, f.name, at, conversation, m, files)
}

// sendFiles sends files to a conversation, each as its kind, with m's text as
// the first one's caption where it fits in one, and before them where it does
// not (ADR-0118 point 5).
func (b *Bot) sendFiles(ctx context.Context, channel string, at addr, conversation string, m core.Message, files []outfile.File) error {
	var caption piece
	if m.Text != "" {
		doc := b.compose(channel, m, conversation)
		if fit := pieces(doc, captionLimit); len(fit) == 1 {
			caption = fit[0]
		} else {
			for _, p := range pieces(doc, b.limit) {
				if _, err := b.send(ctx, at, p, nil); err != nil {
					return err
				}
			}
		}
	}
	for i, f := range files {
		c := piece{}
		if i == 0 {
			c = caption
		}
		if err := b.sendOne(ctx, at, f, c); err != nil {
			return err
		}
	}
	return nil
}

// sendOne sends one file as its kind, or as a document where it is larger
// than the kind's limit. A caption whose formatting the service refuses goes
// again as plain text, and a file it will not take as its kind, such as a
// voice note it cannot play, goes again as a document. A file goes as a
// document in its kind's place only within its DocumentLimit.
func (b *Bot) sendOne(ctx context.Context, at addr, f outfile.File, c piece) error {
	size := int64(len(f.Data))
	asDocument := size <= min(f.DocumentLimit, maxDocument)
	if size > fileLimit(f.Kind) {
		if !asDocument {
			return errFileTooLarge
		}
		f.Kind = config.FileKindDocument
	}
	if size > maxDocument {
		return errFileTooLarge
	}
	err := b.sendAs(ctx, at, f, c)
	if err != nil && c.ents != nil && errors.Is(err, api.ErrorBadRequest) {
		slog.Warn("channel's formatting was refused, sending the caption as plain text", "provider", b.name, "error", b.describe(err))
		c.ents = nil
		err = b.sendAs(ctx, at, f, c)
	}
	if err != nil && f.Kind != config.FileKindDocument && errors.Is(err, api.ErrorBadRequest) {
		if !asDocument {
			return fmt.Errorf("%w; it is too large to go as a document instead", b.describe(err))
		}
		slog.Warn("channel would not take a file as its kind, sending it as a document", "provider", b.name, "kind", f.Kind, "error", b.describe(err))
		f.Kind = config.FileKindDocument
		err = b.sendAs(ctx, at, f, c)
	}
	if err != nil {
		return b.describe(err)
	}
	return nil
}

// sendAs sends one file the way its kind is sent.
func (b *Bot) sendAs(ctx context.Context, at addr, f outfile.File, c piece) error {
	in := &models.InputFileUpload{Filename: f.Name, Data: bytes.NewReader(f.Data)}
	var err error
	switch f.Kind {
	case config.FileKindPhoto:
		_, err = b.api.SendPhoto(ctx, &api.SendPhotoParams{ChatID: at.chat, MessageThreadID: at.topic, Photo: in, Caption: c.text, CaptionEntities: c.ents})
	case config.FileKindVoice:
		_, err = b.api.SendVoice(ctx, &api.SendVoiceParams{ChatID: at.chat, MessageThreadID: at.topic, Voice: in, Caption: c.text, CaptionEntities: c.ents})
	case config.FileKindVideo:
		_, err = b.api.SendVideo(ctx, &api.SendVideoParams{ChatID: at.chat, MessageThreadID: at.topic, Video: in, Caption: c.text, CaptionEntities: c.ents})
	default:
		_, err = b.api.SendDocument(ctx, &api.SendDocumentParams{ChatID: at.chat, MessageThreadID: at.topic, Document: in, Caption: c.text, CaptionEntities: c.ents})
	}
	return err
}
