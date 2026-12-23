package bot

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/outfile"
)

func fileOf(name, kind, data string) outfile.File {
	return outfile.File{Name: name, Kind: kind, Data: []byte(data), DocumentLimit: maxDocument}
}

func sendFiles(t *testing.T, s *server, conversation string, m core.Message, files ...outfile.File) error {
	t.Helper()
	b, err := newBot(spec(s, nil), &handler{})
	require.NoError(t, err)
	return b.For("chat").SendFiles(context.Background(), conversation, m, files)
}

func TestEachKindIsSentAsThePlatformShowsIt(t *testing.T) {
	s := newServer(t)
	require.NoError(t, sendFiles(t, s, "42", core.Message{Sender: "bee", Text: "made these"},
		fileOf("a.png", config.FileKindPhoto, "P"), fileOf("n.ogg", config.FileKindVoice, "V"),
		fileOf("c.mp4", config.FileKindVideo, "M"), fileOf("r.pdf", config.FileKindDocument, "D")))
	got := s.snapshot(&s.documents)
	require.Len(t, got, 4, "one message per file")
	for i, want := range [][3]string{{"sendPhoto", "a.png", "P"}, {"sendVoice", "n.ogg", "V"}, {"sendVideo", "c.mp4", "M"}, {"sendDocument", "r.pdf", "D"}} {
		assert.Equal(t, want[0], got[i]["method"])
		assert.Equal(t, want[1], got[i]["filename"])
		assert.Equal(t, want[2], got[i]["data"])
		assert.Equal(t, "42", got[i]["chat_id"])
	}
	assert.Equal(t, "[bee]: made these", got[0]["caption"], "the text is the first file's caption, as the agent's output is shown")
	for _, d := range got[1:] {
		assert.Empty(t, d["caption"], "only the first file carries it")
	}
	assert.Empty(t, s.snapshot(&s.sent), "no message of its own")
}

func TestATopicIsSentToInItsChat(t *testing.T) {
	s := newServer(t)
	require.NoError(t, sendFiles(t, s, "-500/7", core.Message{Sender: "bee"}, fileOf("r.pdf", config.FileKindDocument, "D")))
	got := s.snapshot(&s.documents)
	require.Len(t, got, 1)
	assert.Equal(t, "-500", got[0]["chat_id"])
	assert.Equal(t, "7", got[0]["message_thread_id"])
	assert.Empty(t, got[0]["caption"], "no text, no caption")
}

func TestTextLongerThanACaptionGoesBeforeTheFiles(t *testing.T) {
	s := newServer(t)
	long := strings.Repeat("word ", 300)
	require.NoError(t, sendFiles(t, s, "42", core.Message{Sender: "bee", Text: long}, fileOf("a.png", config.FileKindPhoto, "P")))
	sent := s.snapshot(&s.sent)
	require.Len(t, sent, 1)
	assert.Equal(t, "[bee]: "+long, sent[0]["text"])
	got := s.snapshot(&s.documents)
	require.Len(t, got, 1)
	assert.Empty(t, got[0]["caption"])
}

func TestTextThatJustFitsACaptionIsOne(t *testing.T) {
	s := newServer(t)
	text := strings.Repeat("x", captionLimit-len("[bee]: "))
	require.NoError(t, sendFiles(t, s, "42", core.Message{Sender: "bee", Text: text}, fileOf("a.png", config.FileKindPhoto, "P")))
	assert.Empty(t, s.snapshot(&s.sent))
	assert.Equal(t, "[bee]: "+text, s.snapshot(&s.documents)[0]["caption"])
}

func TestTheDefaultAgentsCaptionHasNoName(t *testing.T) {
	s := newServer(t)
	b, err := newBot(spec(s, nil), &handler{defaults: map[string]string{"chat": "bee"}})
	require.NoError(t, err)
	require.NoError(t, b.For("chat").SendFiles(context.Background(), "42", core.Message{Sender: "bee", Text: "here"}, []outfile.File{fileOf("a.png", config.FileKindPhoto, "P")}))
	assert.Equal(t, "here", s.snapshot(&s.documents)[0]["caption"])
}

func TestAFileTheServiceWillNotTakeAsItsKindGoesAsADocument(t *testing.T) {
	s := newServer(t)
	s.refuseMethod["sendVoice"] = true
	require.NoError(t, sendFiles(t, s, "42", core.Message{Sender: "bee", Text: "listen"}, fileOf("n.ogg", config.FileKindVoice, "V")))
	got := s.snapshot(&s.documents)
	require.Len(t, got, 1)
	assert.Equal(t, "sendDocument", got[0]["method"])
	assert.Equal(t, "n.ogg", got[0]["filename"])
	assert.Equal(t, "[bee]: listen", got[0]["caption"], "with its caption")
}

func TestADocumentTheServiceRefusesIsAnError(t *testing.T) {
	s := newServer(t)
	s.refuseMethod["sendDocument"] = true
	err := sendFiles(t, s, "42", core.Message{Sender: "bee"}, fileOf("r.pdf", config.FileKindDocument, "D"), fileOf("s.pdf", config.FileKindDocument, "E"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bad request")
	assert.NotContains(t, err.Error(), tok)
	assert.Len(t, s.snapshot(&s.refused), 1, "it stops at the first file that fails")
}

func TestACaptionWhoseFormattingIsRefusedGoesAsPlainText(t *testing.T) {
	s := newServer(t)
	s.refuseEntities = true
	require.NoError(t, sendFiles(t, s, "42", core.Message{Sender: "bee", Text: "a **bold** chart", Format: core.FormatMarkdown}, fileOf("a.png", config.FileKindPhoto, "P")))
	got := s.snapshot(&s.documents)
	require.Len(t, got, 1)
	assert.Equal(t, "sendPhoto", got[0]["method"], "still a photo")
	assert.Equal(t, "[bee]: a bold chart", got[0]["caption"])
	assert.Empty(t, got[0]["caption_entities"])
	require.Len(t, s.snapshot(&s.refused), 1)
	assert.NotEmpty(t, s.snapshot(&s.refused)[0]["caption_entities"], "first tried formatted")
}

func TestAPhotoPastAPhotosLimitGoesAsADocument(t *testing.T) {
	s := newServer(t)
	require.NoError(t, sendFiles(t, s, "42", core.Message{Sender: "bee"}, outfile.File{Name: "big.png", Kind: config.FileKindPhoto, Data: make([]byte, maxPhoto+1), DocumentLimit: maxDocument}))
	got := s.snapshot(&s.documents)
	require.Len(t, got, 1)
	assert.Equal(t, "sendDocument", got[0]["method"])
}

func TestAFilePastTheChannelsLimitIsRefusedWithoutUploading(t *testing.T) {
	s := newServer(t)
	err := sendFiles(t, s, "42", core.Message{Sender: "bee"}, outfile.File{Name: "big.mp4", Kind: config.FileKindVideo, Data: make([]byte, maxDocument+1)})
	require.ErrorIs(t, err, errFileTooLarge)
	assert.Empty(t, s.snapshot(&s.documents))
}

func TestAFileAtTheChannelsLimitIsSent(t *testing.T) {
	s := newServer(t)
	require.NoError(t, sendFiles(t, s, "42", core.Message{Sender: "bee"}, outfile.File{Name: "p.png", Kind: config.FileKindPhoto, Data: make([]byte, maxPhoto)}))
	assert.Equal(t, "sendPhoto", s.snapshot(&s.documents)[0]["method"], "a photo at its limit is still a photo")
}

func TestTheChannelsLimitsByKind(t *testing.T) {
	f := (&Bot{}).For("chat")
	assert.Equal(t, int64(10<<20), f.FileLimit(config.FileKindPhoto))
	for _, k := range []string{config.FileKindVoice, config.FileKindVideo, config.FileKindDocument} {
		assert.Equal(t, int64(20<<20), f.FileLimit(k), k)
	}
}

func TestAConversationThatIsNotAChatIsAnError(t *testing.T) {
	s := newServer(t)
	assert.ErrorContains(t, sendFiles(t, s, "nope", core.Message{}, fileOf("r.pdf", config.FileKindDocument, "D")), "not a chat id")
	assert.Empty(t, s.snapshot(&s.documents))
}

func TestAFileGoesAsADocumentInItsKindsPlaceOnlyWithinTheDocumentLimit(t *testing.T) {
	s := newServer(t)
	s.refuseMethod["sendVoice"] = true
	voice := outfile.File{Name: "n.ogg", Kind: config.FileKindVoice, Data: make([]byte, 10<<20), DocumentLimit: 5 << 20}
	err := sendFiles(t, s, "42", core.Message{Sender: "bee"}, voice)
	require.ErrorContains(t, err, "too large to go as a document")
	require.Len(t, s.snapshot(&s.refused), 1, "tried as a voice note")
	assert.Empty(t, s.snapshot(&s.documents), "no document uploaded past the document limit")

	photo := outfile.File{Name: "big.png", Kind: config.FileKindPhoto, Data: make([]byte, maxPhoto+1), DocumentLimit: maxPhoto}
	require.ErrorIs(t, sendFiles(t, s, "42", core.Message{Sender: "bee"}, photo), errFileTooLarge)
	assert.Empty(t, s.snapshot(&s.documents))

	voice.Data = make([]byte, 5<<20)
	require.NoError(t, sendFiles(t, s, "42", core.Message{Sender: "bee"}, voice))
	require.Len(t, s.snapshot(&s.documents), 1, "at the document limit it goes as a document")
}
