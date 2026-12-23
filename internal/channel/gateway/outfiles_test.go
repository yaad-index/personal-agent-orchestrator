package gateway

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
	return outfile.File{Name: name, Kind: kind, Data: []byte(data)}
}

func fileFace(t *testing.T, s *service) *Face {
	t.Helper()
	s.people["42"] = true
	a := start(t, s, newHandler())
	return a.Channels()[0].(*Face)
}

func TestEachFileIsAMessageOfItsOwnAndTheFirstCarriesTheText(t *testing.T) {
	t.Parallel()
	s := newService(t)
	f := fileFace(t, s)
	require.NoError(t, f.SendFiles(context.Background(), "42", core.Message{Sender: "bee", Text: "made these"},
		[]outfile.File{fileOf("a.png", config.FileKindPhoto, "P"), fileOf("n.ogg", config.FileKindVoice, "V"), fileOf("r.pdf", config.FileKindDocument, "D")}))
	posts := s.sent()
	require.Len(t, posts, 3)
	for i, want := range []upload{{Name: "a.png", Data: "P"}, {Name: "n.ogg", Data: "V"}, {Name: "r.pdf", Data: "D"}} {
		assert.Equal(t, "742", posts[i].Channel, "the person's private conversation")
		assert.Equal(t, []upload{want}, posts[i].Files, "every kind as an attachment")
	}
	assert.Equal(t, escape([]rune(core.Message{Sender: "bee", Text: "made these"}.Shown())), posts[0].content(), "as the agent's output is shown")
	assert.Empty(t, posts[1].content())
	assert.Empty(t, posts[2].content())
}

func TestFileTextLongerThanAMessageGoesBeforeTheFiles(t *testing.T) {
	t.Parallel()
	s := newService(t)
	f := fileFace(t, s)
	text := strings.Repeat("line of text\n", 300)
	require.NoError(t, f.SendFiles(context.Background(), "42", core.Message{Sender: "bee", Text: text}, []outfile.File{fileOf("a.png", config.FileKindPhoto, "P")}))
	posts := s.sent()
	require.Greater(t, len(posts), 2)
	last := posts[len(posts)-1]
	assert.Equal(t, []upload{{Name: "a.png", Data: "P"}}, last.Files)
	assert.Empty(t, last.content(), "the file after the text, with none of its own")
	var got []string
	for _, p := range posts[:len(posts)-1] {
		assert.Empty(t, p.Files)
		assert.LessOrEqual(t, units(p.content()), DefaultMessageLimit)
		got = append(got, p.content())
	}
	assert.Equal(t, strings.Count(text, "line"), strings.Count(strings.Join(got, "\n"), "line"), "nothing of it is lost")
}

func TestAFilesTextWhoseFormattingIsRefusedGoesAsPlainText(t *testing.T) {
	t.Parallel()
	s := newService(t)
	s.refuseMD = true
	f := fileFace(t, s)
	require.NoError(t, f.SendFiles(context.Background(), "42", core.Message{Sender: "bee", Text: "a **bold** chart", Format: core.FormatMarkdown}, []outfile.File{fileOf("a.png", config.FileKindPhoto, "P")}))
	posts := s.sent()
	require.Len(t, posts, 1)
	assert.Equal(t, escape([]rune("[bee]: "))+"a bold chart", posts[0].content())
	assert.Len(t, posts[0].Files, 1)
}

func TestAFilePastTheLimitIsRefusedBeforeAnythingIsSent(t *testing.T) {
	t.Parallel()
	s := newService(t)
	f := fileFace(t, s)
	err := f.SendFiles(context.Background(), "42", core.Message{Sender: "bee", Text: "two"},
		[]outfile.File{fileOf("ok.pdf", config.FileKindDocument, "D"), {Name: "big", Kind: config.FileKindVideo, Data: make([]byte, maxDocument+1)}})
	require.ErrorIs(t, err, errFileTooLarge)
	assert.Empty(t, s.sent(), "not even the text or the first file")
}

func TestAFileTheServiceRefusesIsAnError(t *testing.T) {
	t.Parallel()
	s := newService(t)
	s.failPost = 403
	f := fileFace(t, s)
	err := f.SendFiles(context.Background(), "42", core.Message{Sender: "bee"}, []outfile.File{fileOf("r.pdf", config.FileKindDocument, "D")})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), tok)
}

func TestEveryKindHasTheChannelsOneLimit(t *testing.T) {
	f := &Face{}
	for _, k := range config.FileKinds {
		assert.Equal(t, int64(10<<20), f.FileLimit(k), k)
	}
}
