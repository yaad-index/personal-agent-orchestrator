package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/disgoorg/disgo/rest"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodelog"
)

func TestOptionsAreCheckedWithoutTheNetwork(t *testing.T) {
	t.Parallel()
	ok := map[string]any{"api": "https://api.example/v10", "gateway": "wss://gw.example"}
	require.NoError(t, CheckOptions(ok))
	for name, o := range map[string]map[string]any{
		"no api":          {"gateway": "wss://gw.example"},
		"api not http":    {"api": "ftp://api.example", "gateway": "wss://gw.example"},
		"no gateway":      {"api": "https://api.example"},
		"gateway not ws":  {"api": "https://api.example", "gateway": "https://gw.example"},
		"gateway query":   {"api": "https://api.example", "gateway": "wss://gw.example?v=10"},
		"limit too small": {"api": "https://api.example", "gateway": "wss://gw.example", "message_limit": 99},
		"limit too large": {"api": "https://api.example", "gateway": "wss://gw.example", "message_limit": 2001},
		"limit not whole": {"api": "https://api.example", "gateway": "wss://gw.example", "message_limit": 1.5},
		"unknown option":  {"api": "https://api.example", "gateway": "wss://gw.example", "endpoint": "x"},
	} {
		assert.Error(t, CheckOptions(o), name)
	}
	assert.NoError(t, CheckOptions(map[string]any{"api": "http://127.0.0.1:1/v10", "gateway": "ws://127.0.0.1:1", "message_limit": 100}))
}

func TestANodeWithoutTheCredentialDoesNotStart(t *testing.T) {
	t.Parallel()
	s := newService(t)
	sp := spec(s, nil)
	sp.Credential = "  "
	_, err := New(sp, newHandler())
	require.Error(t, err)
}

func TestTheGatewayIsAskedForMessagesAndTheirText(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	start(t, s, h)
	s.mu.Lock()
	id := s.identify
	s.mu.Unlock()
	assert.Equal(t, tok, id["token"])
	// guild messages (1<<9), direct messages (1<<12), message content (1<<15)
	assert.EqualValues(t, 1<<9|1<<10|1<<12|1<<13|1<<15, id["intents"])
}

func TestAPrivateMessageReachesTheLayerWithItsSender(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	start(t, s, h)
	s.push(msg("11", "71", "42", "hello"))
	h.wait(t, 1)
	in := h.inbound()[0]
	assert.Equal(t, "dc", in.Provider)
	assert.Equal(t, "42", in.Sender)
	assert.Equal(t, "Person 42 @u42", in.SenderName)
	assert.Equal(t, "hello", in.Text)
	assert.Equal(t, "71:11", in.Native)
	assert.False(t, in.Group)
	assert.Empty(t, in.Conversation)
	assert.False(t, in.Registration)
}

func TestAGroupChannelsMessageNamesItsConversation(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	start(t, s, h)
	s.push(inGuild(msg("12", "300", "42", "hi all")))
	h.wait(t, 1)
	in := h.inbound()[0]
	assert.True(t, in.Group)
	assert.Equal(t, "300", in.Conversation)
	assert.Equal(t, "300:12", in.Native)
}

func TestTheBotsOwnMessagesAndTheServicesNoticesAreNotMessages(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	start(t, s, h)
	s.push(msg("1", "71", selfID, "my own words"))
	join := inGuild(msg("2", "300", "42", ""))
	join["type"] = 7 // someone joined
	s.push(join)
	pin := inGuild(msg("3", "300", "42", "pinned"))
	pin["type"] = 6
	s.push(pin)
	empty := msg("4", "71", "42", "")
	s.push(empty)
	s.push(msg("5", "71", "42", "after"))
	h.wait(t, 1)
	got := h.inbound()
	require.Len(t, got, 1)
	assert.Equal(t, "after", got[0].Text)
}

func TestAMessageFromAnotherBotOrAWebhookIsRecordedAndNeverAnswered(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.set(comm.ChannelResult{Reply: "who are you?"}, nil)
	start(t, s, h)
	other := inGuild(msg("1", "300", "77", "/register 1234567890"))
	other["author"].(map[string]any)["bot"] = true
	s.push(other)
	hook := inGuild(msg("2", "300", "78", "/pao agents"))
	hook["webhook_id"] = "78"
	s.push(hook)
	h.wait(t, 2)
	got := h.inbound()
	require.Len(t, got, 2)
	assert.False(t, got[0].Registration, "a bot never registers")
	assert.Equal(t, "/register 1234567890", got[0].Text)
	assert.Equal(t, "77", got[0].Sender)
	assert.Equal(t, "/pao agents", got[1].Text)
	time.Sleep(200 * time.Millisecond)
	assert.Empty(t, s.sent(), "nothing is said to a bot")
}

func TestRegistrationIsPrivateAndASecretSaidInAGroupIsNeverKept(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	start(t, s, h)
	s.push(msg("1", "71", "42", "/register  abcdef "))
	s.push(inGuild(msg("2", "300", "42", "/register abcdef")))
	s.push(msg("3", "71", "42", "/registerabc"))
	h.wait(t, 3)
	got := h.inbound()
	assert.True(t, got[0].Registration)
	assert.Equal(t, "abcdef", got[0].Text)
	assert.True(t, got[1].Registration)
	assert.Empty(t, got[1].Text)
	assert.Empty(t, got[1].Raw)
	assert.False(t, got[2].Registration)
}

func TestAClaimIsTakenInAServersChannelOrPrivatelyAndItsTokenIsNotKept(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	start(t, s, h)
	s.push(inGuild(msg("1", "300", "42", "/claim AAAA-BBBB-CCCC")))
	s.push(msg("2", "71", "42", "/claim  AAAA-BBBB-CCCC "))
	s.push(msg("3", "71", "42", "/claimed"))
	h.wait(t, 3)
	got := h.inbound()
	assert.True(t, got[0].Claim)
	assert.True(t, got[0].Group)
	assert.Equal(t, "300", got[0].Conversation)
	assert.Equal(t, "AAAA-BBBB-CCCC", got[0].Text)
	assert.Empty(t, got[0].Raw, "the token is not kept")
	assert.True(t, got[1].Claim)
	assert.Equal(t, "AAAA-BBBB-CCCC", got[1].Text)
	assert.Empty(t, got[1].Raw)
	assert.False(t, got[2].Claim)
}

func TestAReplyNamesTheMessageItAnswersAndAForwardDoesNot(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	start(t, s, h)
	r := msg("2", "71", "42", "yes")
	r["type"] = 19
	r["message_reference"] = map[string]any{"type": 0, "message_id": "1", "channel_id": "71"}
	s.push(r)
	f := msg("3", "71", "42", "look")
	f["message_reference"] = map[string]any{"type": 1, "message_id": "9", "channel_id": "88"}
	s.push(f)
	h.wait(t, 2)
	got := h.inbound()
	assert.Equal(t, "71:1", got[0].ReplyNative)
	assert.Empty(t, got[1].ReplyNative)
}

func TestTextGoesWhereTheSenderLastAddressedUnlessItAnswersAMessage(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	notes := core.Target{Kind: core.ByName, Value: "notes"}
	h.set(comm.ChannelResult{Addressed: &notes, Delivery: &comm.Delivery{}}, nil)
	start(t, s, h)
	s.push(msg("1", "71", "42", "/pao agent notes hi"))
	h.wait(t, 1)
	h.set(comm.ChannelResult{}, nil)
	s.push(msg("2", "71", "42", "and more"))
	s.push(inGuild(msg("3", "300", "42", "elsewhere")))
	r := msg("4", "71", "42", "an answer")
	r["type"] = 19
	r["message_reference"] = map[string]any{"type": 0, "message_id": "1"}
	s.push(r)
	h.wait(t, 3)
	got := h.inbound()
	assert.Equal(t, notes, got[1].Target, "sticky in the same conversation")
	assert.Zero(t, got[2].Target, "not in another conversation")
	assert.Zero(t, got[3].Target, "a reply goes to what it answers")
	assert.Equal(t, "71:1", got[3].ReplyNative, "a reference without a channel is in the message's own")
}

func TestAMessageWithAnAttachmentIsMediaAndItsTextOnlyACaption(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	start(t, s, h)
	att := func(ct string) []any {
		return []any{map[string]any{"id": "5", "filename": "f", "size": 10, "url": "https://cdn.example/f", "proxy_url": "https://cdn.example/f", "content_type": ct}}
	}
	p := msg("1", "71", "42", "/register abc")
	p["attachments"] = att("image/png")
	s.push(p)
	v := msg("2", "71", "42", "")
	v["attachments"] = att("audio/ogg")
	v["flags"] = 1 << 13
	s.push(v)
	for i, ct := range []string{"video/mp4", "audio/mpeg", "application/pdf"} {
		m := msg(string(rune('3'+i)), "71", "42", "")
		m["attachments"] = att(ct)
		s.push(m)
	}
	st := msg("6", "71", "42", "")
	st["sticker_items"] = []any{map[string]any{"id": "1", "name": "s", "format_type": 1}}
	s.push(st)
	h.wait(t, 6)
	got := h.inbound()
	assert.Equal(t, "photo", got[0].Media)
	assert.Equal(t, "/register abc", got[0].Text)
	assert.False(t, got[0].Registration, "a caption is never a registration")
	assert.Equal(t, "f", got[0].Attachment.Name)
	assert.Equal(t, "image/png", got[0].Attachment.MIME)
	assert.NotContains(t, got[0].Attachment.Ref, "cdn", "the service's address stays in the adapter")
	assert.Equal(t, "voice note", got[1].Media)
	assert.Equal(t, "video", got[2].Media)
	assert.Equal(t, "audio file", got[3].Media)
	assert.Equal(t, "file", got[4].Media)
	assert.Equal(t, "sticker", got[5].Media)
}

func TestTheLayersAnswerIsSaidWhereTheMessageWasWritten(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.set(comm.ChannelResult{Reply: "done"}, nil)
	start(t, s, h)
	s.push(msg("1", "71", "42", "/pao help"))
	s.push(inGuild(msg("2", "300", "42", "/pao help")))
	posts := s.sentEventually(t, 2)
	assert.Equal(t, "71", posts[0].Channel, "privately, in the conversation the message came from")
	assert.Equal(t, "300", posts[1].Channel)
	assert.Equal(t, `(pao): done`, posts[0].content(), "marked as pao's")
	assert.Empty(t, s.opens(), "a known private conversation is not opened again")
}

func TestAFileRefusedForItsSizeIsToldToItsSenderWhereItWasSent(t *testing.T) {
	t.Parallel()
	refused := fmt.Sprintf(comm.ReplyMediaFailed, "file", "it is 60.0 MB, more than the 50 MB this node takes")
	for name, res := range map[string]comm.ChannelResult{
		"refused outright":            {Reply: refused},
		"refused, its caption passed": {Reply: refused + comm.ReplyCaptionPassed, Delivery: &comm.Delivery{}},
	} {
		s, h := newService(t), newHandler()
		h.set(res, nil)
		start(t, s, h)
		att := []any{map[string]any{"id": "5", "filename": "rules.pdf", "size": 60 << 20, "url": "https://cdn.example/f", "proxy_url": "https://cdn.example/f", "content_type": "application/pdf"}}
		p := msg("1", "71", "42", "what does rule 4 say?")
		p["attachments"] = att
		s.push(p)
		g := inGuild(msg("2", "300", "42", ""))
		g["attachments"] = att
		s.push(g)
		posts := s.sentEventually(t, 2)
		require.Len(t, posts, 2, name)
		assert.Equal(t, "71", posts[0].Channel, name)
		assert.Equal(t, "300", posts[1].Channel, name)
		assert.Equal(t, paoSays(res.Reply), posts[0].content(), name)
		assert.Equal(t, paoSays(res.Reply), posts[1].content(), name)
	}
}

func TestTheLayersRefusalsAreAnswered(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	start(t, s, h)
	h.set(comm.ChannelResult{}, core.ErrNoTarget)
	s.push(msg("1", "71", "42", "hello"))
	s.sentEventually(t, 1)
	h.set(comm.ChannelResult{}, errors.New("not allowed"))
	s.push(msg("2", "71", "42", "hello"))
	s.sentEventually(t, 2)
	h.set(comm.ChannelResult{File: &chatapi.File{Name: "a.txt", Data: []byte("x")}}, nil)
	s.push(msg("3", "71", "42", "/pao file notes a.txt"))
	posts := s.sentEventually(t, 3)
	assert.Equal(t, paoSays(usage), posts[0].content())
	assert.Equal(t, paoSays("not allowed"), posts[1].content())
	assert.Equal(t, []upload{{Name: "a.txt", Data: "x"}}, posts[2].Files, "a file asked for privately is sent there")
	assert.Equal(t, "71", posts[2].Channel)

	h.set(comm.ChannelResult{Reply: "never"}, comm.ErrRecord)
	s.push(msg("4", "71", "42", "x"))
	h.wait(t, 4)
	time.Sleep(200 * time.Millisecond)
	assert.Len(t, s.sent(), 3, "nothing is said when the record failed")
}

func TestOutputReachesAPersonAndAGroupChannelByTheLayersIds(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	s.people["42"] = true
	h.recipients = []string{"42", "300", "500/301"}
	a := start(t, s, h)
	f := a.Channels()[0].(*Face)
	assert.Equal(t, "chat", f.Name())
	natives, err := f.SendNative(context.Background(), core.Message{ID: "m1", Sender: "notes", Text: "hi"})
	require.NoError(t, err)
	posts := s.sent()
	require.Len(t, posts, 3)
	assert.Equal(t, "742", posts[0].Channel, "a person is reached in the private conversation opened with them")
	assert.Equal(t, "300", posts[1].Channel, "an id the service refuses as a person is a channel")
	assert.Equal(t, "301", posts[2].Channel, "a topic is its thread")
	assert.Equal(t, []string{"742:1001", "300:1002", "301:1003"}, natives)
	assert.Equal(t, []string{"42", "300"}, s.opens(), "a thread is never tried as a person")

	require.NoError(t, f.Send(context.Background(), core.Message{ID: "m2", Sender: "notes", Text: "again"}))
	assert.Equal(t, []string{"42", "300"}, s.opens(), "what an id is, is learned once")
	assert.Len(t, s.sent(), 6)
}

func TestNothingPaoSendsPingsAnyoneOrUnfurlsALink(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.recipients = []string{"300"}
	a := start(t, s, h)
	require.NoError(t, a.Channels()[0].Send(context.Background(), core.Message{Sender: "notes", Text: "@everyone see https://x.example"}))
	p := s.sent()[0]
	assert.Equal(t, map[string]any{"parse": []any{}, "roles": nil, "users": nil, "replied_user": false}, p.Body["allowed_mentions"])
	assert.EqualValues(t, 1<<2, p.Body["flags"])
}

func TestTheDefaultAgentSpeaksWithoutItsName(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.recipients = []string{"300"}
	h.defaults["chat"] = "notes"
	a := start(t, s, h)
	c := a.Channels()[0]
	require.NoError(t, c.Send(context.Background(), core.Message{Sender: "notes", Text: "mine"}))
	require.NoError(t, c.Send(context.Background(), core.Message{Sender: "other", Text: "theirs"}))
	posts := s.sent()
	assert.Equal(t, "mine", posts[0].content())
	assert.Equal(t, escape([]rune(core.Message{Sender: "other", Text: "theirs"}.Shown())), posts[1].content())
}

func TestALongMessageIsCutIntoPiecesTheServiceTakes(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.recipients = []string{"300"}
	a := start(t, s, h)
	text := strings.Repeat("**bold** and_more ", 300)
	natives, err := a.Channels()[0].(*Face).SendNative(context.Background(), core.Message{Sender: "notes", Text: text, Format: core.FormatMarkdown})
	require.NoError(t, err)
	posts := s.sent()
	require.Greater(t, len(posts), 2)
	for _, p := range posts {
		assert.LessOrEqual(t, units(p.content()), DefaultMessageLimit)
	}
	assert.Len(t, natives, 1, "a conversation's message is named by its first piece")
}

func TestALongReplyFullOfWideCharactersArrivesWholeAndInOrder(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.recipients = []string{"300"}
	a := start(t, s, h)
	var lines []string
	for i := range 300 {
		lines = append(lines, fmt.Sprintf("line %d of a long reply", i))
	}
	text := strings.Join(lines, "\n") + "\n" + strings.Repeat("😀", DefaultMessageLimit) + "\nthe end"
	_, err := a.Channels()[0].(*Face).SendNative(context.Background(), core.Message{Sender: "notes", Text: text, Format: core.FormatMarkdown})
	require.NoError(t, err)
	posts := s.sent()
	require.Greater(t, len(posts), 3)
	var got strings.Builder
	for i, p := range posts {
		assert.True(t, utf8.ValidString(p.content()), "piece %d is whole characters", i)
		assert.LessOrEqual(t, units(p.content()), DefaultMessageLimit, "piece %d within the limit as the service counts", i)
		got.WriteString(p.content())
	}
	noSpace := func(s string) string { return strings.Join(strings.Fields(s), "") }
	assert.Equal(t, noSpace(escape([]rune("[notes]: "+text))), noSpace(got.String()), "the whole reply, in order")
}

func TestFormattingTheServiceRefusesIsSentAsPlainWords(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	s.refuseMD = true
	h.recipients = []string{"300"}
	a := start(t, s, h)
	require.NoError(t, a.Channels()[0].Send(context.Background(), core.Message{Sender: "notes", Text: "a **b**", Format: core.FormatMarkdown}))
	posts := s.sent()
	require.Len(t, posts, 1)
	assert.Equal(t, "\\[notes\\]: a b", posts[0].content())
}

func TestAFailedSendSaysWhyInTheAdaptersWordsWithoutTheCredential(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	s.failPost = http.StatusForbidden
	h.recipients = []string{"300"}
	a := start(t, s, h)
	a.mu.Lock()
	a.channel["300"] = true
	a.mu.Unlock()
	err := a.Channels()[0].Send(context.Background(), core.Message{Sender: "notes", Text: "x"})
	require.Error(t, err)
	assert.Equal(t, "refused with status 403: Missing Permissions", err.Error())
	assert.NotContains(t, err.Error(), tok)
}

func TestAnAnnouncementReachesAConversationByItsId(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	s.people["42"] = true
	a := start(t, s, h)
	require.NoError(t, a.Announce(context.Background(), "42", "code *123-456*"))
	require.Error(t, a.Announce(context.Background(), "not-an-id", "x"))
	posts := s.sent()
	require.Len(t, posts, 1)
	assert.Equal(t, "742", posts[0].Channel)
	assert.Equal(t, `(pao): code \*123-456\*`, posts[0].content(), "an announcement is shown as it is, marked as pao's")
}

func TestAGatewayClosedForGoodIsLoggedWithWhyAndOpenedAgain(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&lockedWriter{w: &buf}, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	s, h := newService(t), newHandler()
	s.closeWith = 4014
	a, err := newAdapter(spec(s, nil), h)
	require.NoError(t, err)
	a.openRetry = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = a.Run(ctx); close(done) }()
	require.Eventually(t, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.connects >= 2 }, 10*time.Second, 20*time.Millisecond)
	cancel()
	<-done
	log := lockedString(&buf)
	assert.Contains(t, log, "turn on the bot's message content intent")
	assert.NotContains(t, log, tok)
}

func TestCloseReasonsSayWhatToDo(t *testing.T) {
	t.Parallel()
	a := &Adapter{token: tok}
	assert.Equal(t, "the service refused the credential", a.closeReason(&websocket.CloseError{Code: 4004}).Error())
	assert.Contains(t, a.closeReason(&websocket.CloseError{Code: 4013}).Error(), "intent")
	assert.Equal(t, "closed by the service with code 4009", a.closeReason(&websocket.CloseError{Code: 4009}).Error())
	assert.Equal(t, "cancelled", a.closeReason(context.Canceled).Error())
	assert.Equal(t, "the service's answer could not be used", a.closeReason(errors.New("x "+tok)).Error())
}

func TestTheLibrarysLogKeepsNoMessageRequestOrCredential(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	dir := t.TempDir()
	slog.SetDefault(nodelog.New(dir, &lockedWriter{w: &buf}))
	t.Cleanup(func() { slog.SetDefault(old) })
	l := slog.New(&libraryLog{provider: "dc", token: tok}).With(slog.String("name", "rest_client"))
	l.Debug("new request", slog.String("body", "secret words"))
	l.Error("error unmarshalling response for "+tok, slog.String("body", "secret words"), slog.String("endpoint", "https://x/"+tok), slog.Any("err", errors.New("bad "+tok)))
	l.WithGroup("g").Warn("gateway close received", slog.Int("code", 4009))
	log := lockedString(&buf)
	assert.NotContains(t, log, "new request")
	assert.NotContains(t, log, "secret words")
	assert.NotContains(t, log, "endpoint")
	assert.Contains(t, log, "error unmarshalling response for ***")
	assert.NotContains(t, log, tok)
	assert.Contains(t, log, "err=\"bad ***\"")
	assert.Contains(t, log, "provider=dc")
	assert.Contains(t, log, "code=4009")
	disk, err := os.ReadFile(filepath.Join(dir, "node.log"))
	require.NoError(t, err)
	assert.Equal(t, log, string(disk))
}

func TestACloseFromBeforeTheGatewayOpenedDoesNotCloseIt(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&lockedWriter{w: &buf}, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	s, h := newService(t), newHandler()
	a, err := newAdapter(spec(s, nil), h)
	require.NoError(t, err)
	a.openRetry = 50 * time.Millisecond
	a.shutdown <- &websocket.CloseError{Code: 4014} // told while an earlier open was failing
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = a.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-s.ready:
	case <-time.After(10 * time.Second):
		t.Fatal("the gateway never became ready")
	}
	time.Sleep(500 * time.Millisecond)
	s.mu.Lock()
	defer s.mu.Unlock()
	assert.Equal(t, 1, s.connects, "the gateway opened once and stayed open")
	assert.NotContains(t, lockedString(&buf), "was closed", "nothing says an open gateway was closed")
}

func TestAPersonWhoseConversationCannotBeOpenedIsNotTakenForAChannel(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	s.dmStatus = http.StatusForbidden
	h.recipients = []string{"55"}
	a := start(t, s, h)
	c := a.Channels()[0]
	err := c.Send(context.Background(), core.Message{Sender: "notes", Text: "x"})
	require.Error(t, err)
	assert.Equal(t, "refused with status 403: Cannot send messages to this user", err.Error())
	require.Error(t, c.Send(context.Background(), core.Message{Sender: "notes", Text: "y"}))
	assert.Empty(t, s.sent(), "nothing is posted to the id as a channel")
	assert.Equal(t, []string{"55", "55"}, s.opens(), "nor is it remembered as one")
}

func TestTheCredentialIsMaskedInWhatTheServiceSays(t *testing.T) {
	a := &Adapter{token: tok}
	err := a.describe(&rest.Error{Message: "bad token " + tok, Response: &http.Response{StatusCode: 401}})
	assert.Equal(t, "refused with status 401: bad token ***", err.Error())
	prefix := strings.Repeat("x", 196)
	err = a.describe(&rest.Error{Message: prefix + tok})
	assert.Equal(t, "refused with status 0: "+prefix+"***", err.Error())
}

func TestACommandThatAddressedButDeliveredNothingIsNotSticky(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	notes := core.Target{Kind: core.ByName, Value: "notes"}
	h.set(comm.ChannelResult{Addressed: &notes, Reply: "notes is paused"}, nil)
	start(t, s, h)
	s.push(msg("1", "71", "42", "/pao agent notes hi"))
	h.wait(t, 1)
	s.push(msg("2", "71", "42", "and more"))
	h.wait(t, 1)
	assert.Zero(t, h.inbound()[1].Target)
}

// Every line pao sends a person is marked as pao's, once: what it answers
// directly, what it announces, and what reaches the channel as pao's message,
// a gate question with its buttons among them (issue #372).
func TestEveryLineOfPaosIsMarkedAsPaosOnce(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.recipients = []string{"300"}
	h.set(comm.ChannelResult{Reply: comm.ReplyNoAccess}, nil)
	a := start(t, s, h)
	s.push(inGuild(msg("1", "300", "42", "/pao agents")))
	s.sentEventually(t, 1)
	require.NoError(t, a.Announce(context.Background(), "300", "code 123"))
	c := a.Channels()[0]
	require.NoError(t, c.Send(context.Background(), core.Message{ID: "n1", Sender: "pao", Text: "bee stopped"}))
	require.NoError(t, c.Send(context.Background(), core.Message{ID: "q1", Sender: "pao", Text: "may bee run Bash?",
		Actions: []core.Action{{Label: "ALLOW", Command: "/pao allow q1"}}}))
	var got []string
	for _, p := range s.sent() {
		got = append(got, p.content())
	}
	assert.Equal(t, []string{paoSays(comm.ReplyNoAccess), paoSays("code 123"), paoSays("bee stopped"), paoSays("may bee run Bash?")}, got)
	for _, text := range got {
		assert.Equal(t, 1, strings.Count(text, "(pao)"), "marked once: %q", text)
		assert.True(t, strings.HasPrefix(text, "(pao): "), "with no escaping backslash: %q", text)
	}
}
