// Package outfile reads what a file pao sends is (ADR-0118 point 6): its media
// type, from its content first and its name only where the content says
// little, and the kind a platform shows it as. The sender never declares it.
package outfile

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// File is one file to send: its name, what it is, and its content.
type File struct {
	Name string
	// Type is its media type, as Detect reads it.
	Type string
	// Kind is how a platform shows it: one of config.FileKinds.
	Kind string
	Data []byte
	// DocumentLimit is the largest it may be sent at as a document, should a
	// channel not take it as its kind: the limit in effect for a document
	// where it goes. Zero never sends it as a document in its kind's place.
	DocumentLimit int64
}

// New is a file named name with content data, its type and kind read.
func New(name string, data []byte) File {
	t := Detect(name, data)
	return File{Name: name, Type: t, Kind: KindOf(t), Data: data}
}

// byName are the media types a name tells where the content does not: text
// the sniffer reads as plain text, and audio it reads as a container only.
// Kept here rather than read from the system, so it is the same on every host.
var byName = map[string]string{
	".md":       "text/markdown",
	".markdown": "text/markdown",
	".csv":      "text/csv",
	".ogg":      "audio/ogg",
	".oga":      "audio/ogg",
	".opus":     "audio/ogg",
	".m4a":      "audio/mp4",
	".mp3":      "audio/mpeg",
}

// Detect is the media type of a file named name with content data, with no
// parameters. The content decides; the name only narrows what the content
// leaves general: plain text, an Ogg container, or nothing recognized. A name
// never makes text of what is not, nor an image of what is text.
func Detect(name string, data []byte) string {
	sniffed, _, _ := strings.Cut(http.DetectContentType(data), ";")
	ext := strings.ToLower(filepath.Ext(name))
	named, ok := byName[ext]
	switch {
	case !ok:
		return sniffed
	case sniffed == "text/plain" && strings.HasPrefix(named, "text/"):
		return named
	case sniffed == "application/ogg" && named == "audio/ogg":
		return named
	case sniffed == "application/octet-stream" && strings.HasPrefix(named, "audio/"):
		return named
	}
	return sniffed
}

// KindOf is how a platform shows a file of media type t: a photo, a voice
// note, a video, or else a document. Only the types platforms show natively
// are more than a document.
func KindOf(t string) string {
	switch t {
	case "image/jpeg", "image/png", "image/webp":
		return config.FileKindPhoto
	case "audio/ogg":
		return config.FileKindVoice
	case "video/mp4":
		return config.FileKindVideo
	}
	return config.FileKindDocument
}
