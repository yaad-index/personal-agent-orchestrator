package outfile

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

var (
	png  = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	jpeg = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00")
	ogg  = []byte("OggS\x00\x02\x00\x00\x00\x00\x00\x00\x00\x00")
	mp4  = []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom")
	pdf  = []byte("%PDF-1.7\n")
	text = []byte("# Notes\n\nplain words\n")
	blob = []byte{0x00, 0x01, 0x02, 0x03, 0xfe}
	id3  = []byte("ID3\x03\x00\x00\x00\x00\x00\x00")
)

func TestTheContentDecidesWhatAFileIs(t *testing.T) {
	for name, c := range map[string]struct {
		file string
		data []byte
		want string
	}{
		"a png":                       {"chart.png", png, "image/png"},
		"a png named otherwise":       {"chart.txt", png, "image/png"},
		"a jpeg":                      {"photo.jpg", jpeg, "image/jpeg"},
		"a pdf":                       {"r.pdf", pdf, "application/pdf"},
		"a video":                     {"clip.mp4", mp4, "video/mp4"},
		"an mp3 with a tag":           {"a.bin", id3, "audio/mpeg"},
		"text":                        {"notes.txt", text, "text/plain"},
		"text with no name":           {"", text, "text/plain"},
		"markdown by its name":        {"notes.md", text, "text/markdown"},
		"markdown in capitals":        {"NOTES.MD", text, "text/markdown"},
		"csv by its name":             {"t.csv", []byte("a,b\n1,2\n"), "text/csv"},
		"ogg audio by its name":       {"note.ogg", ogg, "audio/ogg"},
		"opus by its name":            {"note.opus", ogg, "audio/ogg"},
		"an ogg container unnamed":    {"note", ogg, "application/ogg"},
		"unknown bytes named mp3":     {"a.mp3", blob, "audio/mpeg"},
		"unknown bytes named m4a":     {"a.m4a", blob, "audio/mp4"},
		"unknown bytes":               {"a.bin", blob, "application/octet-stream"},
		"a name never makes text":     {"a.md", blob, "application/octet-stream"},
		"a name never makes an image": {"a.png", text, "text/plain"},
		"a name never makes audio":    {"a.ogg", text, "text/plain"},
		"a pdf named markdown":        {"a.md", pdf, "application/pdf"},
		"a png named mp3":             {"a.mp3", png, "image/png"},
	} {
		assert.Equal(t, c.want, Detect(c.file, c.data), name)
	}
}

func TestAFileIsShownAsItsKind(t *testing.T) {
	for typ, want := range map[string]string{
		"image/jpeg": config.FileKindPhoto, "image/png": config.FileKindPhoto, "image/webp": config.FileKindPhoto,
		"image/gif": config.FileKindDocument, "image/bmp": config.FileKindDocument,
		"audio/ogg": config.FileKindVoice, "audio/mpeg": config.FileKindDocument, "audio/mp4": config.FileKindDocument,
		"video/mp4": config.FileKindVideo, "video/webm": config.FileKindDocument,
		"application/pdf": config.FileKindDocument, "text/plain": config.FileKindDocument,
		"application/ogg": config.FileKindDocument,
	} {
		assert.Equal(t, want, KindOf(typ), typ)
	}
}

func TestNewReadsTypeAndKind(t *testing.T) {
	f := New("note.ogg", ogg)
	assert.Equal(t, File{Name: "note.ogg", Type: "audio/ogg", Kind: config.FileKindVoice, Data: ogg}, f)
}
