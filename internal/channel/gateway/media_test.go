package gateway

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	model "github.com/disgoorg/disgo/discord"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
)

// attached is an attachment as the gateway describes it, served by the fake's
// file host at path.
func attached(s *service, id, name, ct, path, content string, extra map[string]any) map[string]any {
	s.mu.Lock()
	s.content[strings.SplitN(path, "?", 2)[0]] = content
	s.mu.Unlock()
	a := map[string]any{"id": id, "filename": name, "size": len(content), "url": s.ts.URL + path, "proxy_url": s.ts.URL + path}
	if ct != "" {
		a["content_type"] = ct
	}
	for k, v := range extra {
		a[k] = v
	}
	return a
}

func TestEachAttachmentIsItsOwnInboundWithTheTextOnTheFirst(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	start(t, s, h)
	m := msg("1", "71", "42", "look at these")
	m["attachments"] = []any{
		attached(s, "5", "a.png", "image/png", "/cdn/a.png?sig=SIGNED", "PNG", nil),
		attached(s, "6", "", "text/plain; charset=utf-8", "/cdn/b?sig=SIGNED", "text", nil),
	}
	s.push(m)
	v := msg("2", "71", "42", "")
	v["flags"] = 1 << 13
	v["attachments"] = []any{attached(s, "7", "voice-message.ogg", "audio/ogg", "/cdn/v.ogg", "OGG", map[string]any{"duration_secs": 3.2})}
	s.push(v)
	h.wait(t, 3)
	got := h.inbound()
	assert.Equal(t, "photo", got[0].Media)
	assert.Equal(t, "look at these", got[0].Text)
	assert.EqualValues(t, 3, got[0].Size)
	assert.Equal(t, "a.png", got[0].Attachment.Name)
	assert.Equal(t, "file", got[1].Media)
	assert.Empty(t, got[1].Text, "the text is the first one's caption only")
	assert.Equal(t, "file", got[1].Attachment.Name, "a nameless attachment is named")
	assert.Equal(t, "text/plain", got[1].Attachment.MIME)
	assert.Equal(t, "71:1", got[1].Native)
	assert.Equal(t, "voice note", got[2].Media)
	assert.Equal(t, 4, got[2].Seconds, "a recording's length is rounded up")
	assert.NotEqual(t, got[0].Attachment.Ref, got[1].Attachment.Ref)
	for _, in := range got {
		assert.NotContains(t, in.Attachment.Ref, "SIGNED")
	}
}

func TestAnAttachmentWithoutAnAddressCarriesNothingToFetch(t *testing.T) {
	a := &Adapter{refs: map[string]string{}}
	for _, u := range []string{"", "file:///etc/passwd", "::bad"} {
		at, _, _ := a.attachmentOf(attachmentWithURL(u))
		assert.Nil(t, at, u)
	}
	assert.Empty(t, a.refs)
}

func TestAnAttachmentIsFetchedByItsReferenceWithoutTheCredential(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	a := start(t, s, h)
	m := msg("1", "71", "42", "")
	m["attachments"] = []any{attached(s, "5", "a.png", "image/png", "/cdn/a.png?sig=SIGNED", "PNG-DATA", nil)}
	s.push(m)
	h.wait(t, 1)
	ref := h.inbound()[0].Attachment.Ref
	data, err := a.Fetch(context.Background(), ref, 100)
	require.NoError(t, err)
	assert.Equal(t, "PNG-DATA", string(data))
	s.mu.Lock()
	assert.Equal(t, []string{""}, s.downloads, "no credential is sent to the file host")
	s.mu.Unlock()

	_, err = a.Fetch(context.Background(), ref, 3)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "SIGNED")
	_, err = a.Fetch(context.Background(), "a999", 100)
	assert.ErrorIs(t, err, errNoFile)
}

func TestAFetchPastTheLimitOrRefusedSaysSoWithoutTheAddress(t *testing.T) {
	t.Parallel()
	s := newService(t)
	s.content["/cdn/big"] = strings.Repeat("x", 50)
	a, err := newAdapter(spec(s, nil), newHandler())
	require.NoError(t, err)
	ctx := context.Background()

	_, err = a.Fetch(ctx, a.keepRef(s.ts.URL+"/cdn/big?sig=SIGNED"), 10)
	require.Error(t, err, "a stated length past the limit")
	assert.Equal(t, "it is 50 bytes, more than the 10 bytes taken", err.Error(), "refused before it is read")
	_, err = a.Fetch(ctx, a.keepRef(s.ts.URL+"/cdn/big?nolength=1&sig=SIGNED"), 10)
	require.Error(t, err, "an unstated length read past the limit")
	assert.Equal(t, "it is more than the 10 bytes taken", err.Error())
	_, err = a.Fetch(ctx, a.keepRef(s.ts.URL+"/cdn/gone?sig=SIGNED"), 10)
	require.Error(t, err)
	assert.Equal(t, "the file could not be read: the service answered 404", err.Error())
	_, err = a.Fetch(ctx, a.keepRef("http://127.0.0.1:1/cdn/x?sig=SIGNED"), 10)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "SIGNED")
	assert.True(t, strings.HasPrefix(err.Error(), "the file could not be read: "), err.Error())

	data, err := a.Fetch(ctx, a.keepRef(s.ts.URL+"/cdn/big?nolength=1"), 50)
	require.NoError(t, err, "exactly the limit is taken")
	assert.Len(t, data, 50)
}

func TestAnEndlessAttachmentIsReadNoFurtherThanTheLimit(t *testing.T) {
	t.Parallel()
	s := newService(t)
	a, err := newAdapter(spec(s, nil), newHandler())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = a.Fetch(ctx, a.keepRef(s.ts.URL+"/cdn/stream?endless=1"), 4096)
	require.Error(t, err)
	assert.Equal(t, "it is more than the 4096 bytes taken", err.Error())
}

func TestOnlyTheNewestAttachmentsAreKeptForFetching(t *testing.T) {
	a := &Adapter{refs: map[string]string{}}
	first := a.keepRef("https://x/0")
	for i := range maxRefs {
		a.keepRef(fmt.Sprint("https://x/", i+1))
	}
	assert.Len(t, a.refs, maxRefs)
	assert.NotContains(t, a.refs, first)
}

func TestAFileAskedForInAGroupChannelGoesToTheSenderPrivately(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	s.people["42"] = true
	h.set(comm.ChannelResult{Reply: "notes/a.txt", File: &chatapi.File{Name: "a.txt", Data: []byte("hello")}}, nil)
	start(t, s, h)
	s.push(inGuild(msg("1", "300", "42", "/pao file notes a.txt")))
	posts := s.sentEventually(t, 1)
	time.Sleep(200 * time.Millisecond)
	require.Len(t, s.sent(), 1, "nothing is said in the group channel")
	assert.Equal(t, "742", posts[0].Channel)
	assert.Equal(t, []upload{{Name: "a.txt", Data: "hello"}}, posts[0].Files)
	assert.Equal(t, paoSays("notes/a.txt"), posts[0].content(), "the caption is pao's")
}

func TestAFileThatCannotReachTheSenderSaysSoWithoutNamingIt(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	s.dmStatus = 403
	h.set(comm.ChannelResult{Reply: "secret-plan.txt", File: &chatapi.File{Name: "secret-plan.txt", Data: []byte("x")}}, nil)
	start(t, s, h)
	s.push(inGuild(msg("1", "300", "42", "/pao file notes secret-plan.txt")))
	posts := s.sentEventually(t, 1)
	assert.Equal(t, "300", posts[0].Channel)
	assert.Equal(t, paoSays(fileNotSentPrivately), posts[0].content())
	assert.Empty(t, posts[0].Files)
}

func TestAFileTooLargeAskedForPrivatelySaysWhy(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.set(comm.ChannelResult{File: &chatapi.File{Name: "big", Data: make([]byte, maxDocument+1)}}, nil)
	start(t, s, h)
	s.push(msg("1", "71", "42", "/pao file notes big"))
	posts := s.sentEventually(t, 1)
	assert.Equal(t, paoSays("the file could not be sent: "+errFileTooLarge.Error()), posts[0].content())
	assert.Empty(t, posts[0].Files)
}

func TestAFilesLongCaptionGoesOnAfterIt(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	caption := strings.Repeat("line of caption\n", 200)
	h.set(comm.ChannelResult{Reply: caption, File: &chatapi.File{Name: "a", Data: []byte("x")}}, nil)
	start(t, s, h)
	s.push(msg("1", "71", "42", "/pao file notes a"))
	posts := s.sentEventually(t, 2)
	assert.Len(t, posts[0].Files, 1)
	for _, p := range posts[1:] {
		assert.Empty(t, p.Files)
	}
	var got []string
	for _, p := range posts {
		assert.LessOrEqual(t, units(p.content()), DefaultMessageLimit)
		got = append(got, p.content())
	}
	assert.Equal(t, strings.Count(caption, "line"), strings.Count(strings.Join(got, "\n"), "line"), "nothing of it is lost")
}

func attachmentWithURL(u string) model.Attachment {
	return model.Attachment{ID: 1, Filename: "f", URL: u}
}

func TestVoiceEchoReturnsToTheSameGroup(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.set(comm.ChannelResult{Reply: "Heard: hello", Delivery: &comm.Delivery{}}, nil)
	start(t, s, h)
	v := inGuild(msg("1", "300", "42", ""))
	v["flags"] = 1 << 13
	v["attachments"] = []any{attached(s, "7", "voice-message.ogg", "audio/ogg", "/cdn/v.ogg", "OGG", nil)}
	s.push(v)
	posts := s.sentEventually(t, 1)
	require.Len(t, posts, 1)
	assert.Equal(t, "voice note", h.inbound()[0].Media)
	assert.Equal(t, "300", posts[0].Channel)
	assert.Equal(t, paoSays("Heard: hello"), posts[0].content())
}
