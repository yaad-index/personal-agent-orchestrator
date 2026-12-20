package bot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	api "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// attachmentOf is what a message carries that pao can take, by the service's
// file id, its name and type, and its size; nil for one that carries nothing
// pao can fetch, such as a sticker or a location.
func attachmentOf(m *models.Message) (*core.Attachment, int64) {
	a, size, _ := attachmentAndLength(m)
	return a, size
}

// attachmentAndLength is attachmentOf with a recording's length in seconds,
// 0 for anything that is no recording.
func attachmentAndLength(m *models.Message) (*core.Attachment, int64, int) {
	a, size := attachmentOnly(m)
	switch {
	case m.Voice != nil:
		return a, size, m.Voice.Duration
	case m.Audio != nil:
		return a, size, m.Audio.Duration
	}
	return a, size, 0
}

func attachmentOnly(m *models.Message) (*core.Attachment, int64) {
	at := func(id, name, mime, def, defMIME string, size int64) (*core.Attachment, int64) {
		if name == "" {
			name = def
		}
		if mime == "" {
			mime = defMIME
		}
		return &core.Attachment{Name: name, MIME: mime, Ref: id}, size
	}
	switch {
	case m.Voice != nil:
		return at(m.Voice.FileID, "", m.Voice.MimeType, "voice.ogg", "audio/ogg", m.Voice.FileSize)
	case m.Audio != nil:
		return at(m.Audio.FileID, m.Audio.FileName, m.Audio.MimeType, "audio", "application/octet-stream", m.Audio.FileSize)
	case len(m.Photo) > 0:
		// the sizes come smallest first: the last is the photo as sent
		p := m.Photo[len(m.Photo)-1]
		return at(p.FileID, "", "", "photo.jpg", "image/jpeg", int64(p.FileSize))
	case m.Video != nil:
		return at(m.Video.FileID, m.Video.FileName, m.Video.MimeType, "video.mp4", "video/mp4", m.Video.FileSize)
	case m.VideoNote != nil:
		return at(m.VideoNote.FileID, "", "", "video-note.mp4", "video/mp4", int64(m.VideoNote.FileSize))
	case m.Animation != nil:
		return at(m.Animation.FileID, m.Animation.FileName, m.Animation.MimeType, "animation.mp4", "video/mp4", m.Animation.FileSize)
	case m.Document != nil:
		return at(m.Document.FileID, m.Document.FileName, m.Document.MimeType, "file", "application/octet-stream", m.Document.FileSize)
	}
	return nil, 0
}

// publicFetchLimit is the largest file the public Bot API hands a bot: its
// getFile refuses a larger one. A Bot API server of the operator's own, run in
// its local mode, hands over more, so behind any other endpoint the limit is
// left to that server, and its refusal is told as it gives it.
const (
	publicHost       = "api.telegram.org"
	publicFetchLimit = 20 << 20
)

func fetchLimitOf(server string) int64 {
	if u, err := url.Parse(server); err == nil && strings.EqualFold(u.Hostname(), publicHost) {
		return publicFetchLimit
	}
	return 0
}

// FetchLimit implements adapter.FetchLimiter.
func (b *Bot) FetchLimit() int64 { return b.fetchLimit }

// errNoFile is a file the service would not hand over.
var errNoFile = errors.New("the channel did not hand the file over")

// Fetch reads a file a message carried, by the file id its attachment holds,
// at most max bytes. The service's download address carries the bot's
// credential, so no error here ever includes it: only what went wrong.
func (b *Bot) Fetch(ctx context.Context, ref string, max int64) ([]byte, error) {
	if ref == "" {
		return nil, errNoFile
	}
	f, err := b.api.GetFile(ctx, &api.GetFileParams{FileID: ref})
	if err != nil {
		return nil, fmt.Errorf("%w: %s", errNoFile, b.describe(err))
	}
	if f.FilePath == "" {
		return nil, errNoFile
	}
	if f.FileSize > max {
		return nil, adapter.TooLarge(f.FileSize, max, "taken")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.api.FileDownloadLink(f), nil)
	if err != nil {
		// the request's address holds the credential: say only that it failed
		return nil, errNoFile
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: the download failed", errNoFile)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: the download answered %d", errNoFile, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, fmt.Errorf("%w: the download broke off", errNoFile)
	}
	if int64(len(data)) > max {
		return nil, adapter.TooLarge(0, max, "taken")
	}
	return data, nil
}
