package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	model "github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const (
	// maxRefs is how many attachments' addresses are kept for fetching. Past
	// it, the oldest are dropped; an attachment is fetched as it arrives, so
	// only one handed over long ago is lost.
	maxRefs = 256
	// fetchTimeout bounds reading one attachment.
	fetchTimeout = 2 * time.Minute
	// maxDocument is the largest file the adapter sends: the most the service
	// takes from a bot without a paid upgrade.
	maxDocument = 10 << 20
)

// errFileTooLarge is a file past maxDocument.
var errFileTooLarge = fmt.Errorf("it is larger than this channel carries (%d MB)", maxDocument>>20)

// errNoFile is an attachment the adapter no longer knows, or one the service
// would not hand over.
var errNoFile = errors.New("the channel did not hand the file over")

// fileNotSentPrivately is said in a group channel when a file asked for there
// could not reach the sender's private conversation: it names no file.
const fileNotSentPrivately = "the file could not be sent to you privately; write to the bot privately and ask again."

// kindOf names what an attachment is, by the names pao's media handling knows
// (ADR-0045 point 5). A message the service marks as a voice message is a
// voice note.
func kindOf(m model.Message, at model.Attachment) string {
	if m.Flags.Has(model.MessageFlagIsVoiceMessage) {
		return "voice note"
	}
	ct := ""
	if at.ContentType != nil {
		ct = *at.ContentType
	}
	switch {
	case strings.HasPrefix(ct, "image/"):
		return "photo"
	case strings.HasPrefix(ct, "video/"):
		return "video"
	case strings.HasPrefix(ct, "audio/"):
		return "audio file"
	}
	return "file"
}

// attachmentOf is what an attachment is to pao: its name, its type and the
// adapter's reference to fetch it by, with its size and, for a recording, its
// length. The service's address for it is kept inside the adapter, never in
// the reference, so it reaches nothing else in pao. Nil for one with no
// address.
func (a *Adapter) attachmentOf(at model.Attachment) (*core.Attachment, int64, int) {
	u, err := url.Parse(at.URL)
	if at.URL == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, 0, 0
	}
	name := at.Filename
	if name == "" {
		name = "file"
	}
	mime := ""
	if at.ContentType != nil {
		mime, _, _ = strings.Cut(*at.ContentType, ";")
	}
	seconds := 0
	if at.DurationSecs != nil && *at.DurationSecs > 0 {
		seconds = int(math.Ceil(*at.DurationSecs))
	}
	return &core.Attachment{Name: name, MIME: mime, Ref: a.keepRef(at.URL)}, int64(at.Size), seconds
}

// keepRef keeps an attachment's address and returns the reference it is
// fetched by, dropping the oldest past maxRefs.
func (a *Adapter) keepRef(address string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.nextRef++
	ref := "a" + strconv.FormatUint(a.nextRef, 10)
	a.refs[ref] = address
	a.refOrder = append(a.refOrder, ref)
	if len(a.refOrder) > maxRefs {
		delete(a.refs, a.refOrder[0])
		a.refOrder = a.refOrder[1:]
	}
	return ref
}

// Fetch reads an attachment by the reference the adapter gave it, at most max
// bytes. The service's address for it is signed for whoever holds it, so no
// error here ever includes it: only what went wrong.
func (a *Adapter) Fetch(ctx context.Context, ref string, max int64) ([]byte, error) {
	a.mu.Lock()
	address, ok := a.refs[ref]
	a.mu.Unlock()
	if !ok {
		return nil, errNoFile
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errNoFile
	}
	resp, err := a.files.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, errors.New("the file could not be read in time")
		}
		return nil, fmt.Errorf("the file could not be read: %s", a.mask(err.Error()))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the file could not be read: the service answered %d", resp.StatusCode)
	}
	if resp.ContentLength > max {
		return nil, adapter.TooLarge(resp.ContentLength, max, "taken")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, errors.New("the file could not be read in full")
	}
	if int64(len(data)) > max {
		return nil, adapter.TooLarge(0, max, "taken")
	}
	return data, nil
}

// mask hides the credential in text, should it ever be there.
func (a *Adapter) mask(s string) string {
	if a.token == "" {
		return s
	}
	return strings.ReplaceAll(s, a.token, "***")
}

// upload is a file as the service takes it, with the first piece of its
// caption, marked as pao's, and the rest of the caption to send after it.
func (a *Adapter) upload(f *command.File, caption string) (*model.File, string, []piece, error) {
	if len(f.Data) > maxDocument {
		return nil, "", nil, errFileTooLarge
	}
	ps := pieces(markdownless(core.FromPao(caption)), a.limit)
	first := ""
	if len(ps) > 0 {
		first, ps = ps[0].text, ps[1:]
	}
	return &model.File{Name: f.Name, Reader: bytes.NewReader(f.Data)}, first, ps, nil
}

// sendFile posts f to a conversation, with caption over it (ADR-0052 point 1).
func (a *Adapter) sendFile(ctx context.Context, conversation string, f *command.File, caption string) error {
	file, first, more, err := a.upload(f, caption)
	if err != nil {
		return err
	}
	ch, err := a.resolve(ctx, conversation)
	if err != nil {
		return err
	}
	if _, err := a.api.CreateMessage(ch, model.MessageCreate{
		Content: first, Files: []*model.File{file}, AllowedMentions: noMentions, Flags: model.MessageFlagSuppressEmbeds,
	}, rest.WithCtx(ctx)); err != nil {
		return a.describe(err)
	}
	for _, p := range more {
		if _, _, err := a.send(ctx, conversation, p, nil); err != nil {
			return err
		}
	}
	return nil
}

// answerFile writes a file into the acknowledgement of a press, which only the
// presser sees, with caption over it.
func (a *Adapter) answerFile(ctx context.Context, ci model.ComponentInteraction, f *command.File, caption string) error {
	file, first, more, err := a.upload(f, caption)
	if err != nil {
		return err
	}
	if _, err := a.api.UpdateInteractionResponse(ci.ApplicationID(), ci.Token(), model.MessageUpdate{
		Content: &first, Files: []*model.File{file}, AllowedMentions: noMentions,
	}, rest.WithCtx(ctx)); err != nil {
		return a.describe(err)
	}
	for _, p := range more {
		if _, err := a.api.CreateFollowupMessage(ci.ApplicationID(), ci.Token(), model.MessageCreate{
			Content: p.text, AllowedMentions: noMentions, Flags: model.MessageFlagEphemeral,
		}, rest.WithCtx(ctx)); err != nil {
			return a.describe(err)
		}
	}
	return nil
}
