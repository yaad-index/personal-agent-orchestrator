package config

import (
	"errors"
	"fmt"
	"maps"
	"mime"
	"slices"
	"strings"
)

// The kinds of file pao sends, by how a platform shows it (ADR-0118 point 6).
const (
	FileKindPhoto    = "photo"
	FileKindVoice    = "voice"
	FileKindVideo    = "video"
	FileKindDocument = "document"
)

// FileKinds are the kinds of file pao sends, in the order they are told.
var FileKinds = []string{FileKindPhoto, FileKindVoice, FileKindVideo, FileKindDocument}

// OutboundFiles is what an agent may send its user and how large, per platform
// and per kind (ADR-0118 point 7). The sizes are also the command path's
// (ADR-0052); the types are the agent's alone.
type OutboundFiles struct {
	// MaxPerCall is how many files one send takes. Default 5.
	MaxPerCall int `yaml:"max_per_call"`
	// Types are the media types an agent may send, each a type such as
	// application/pdf or a family such as image/*. Unset is DefaultFileTypes.
	Types []string `yaml:"types"`
	// MaxMB is the largest file of each kind, in megabytes. A kind not named
	// has its default (DefaultFileMB).
	MaxMB map[string]int `yaml:"max_mb"`
	// Providers lowers or raises MaxMB for one provider's channels, by the
	// provider's name, kind by kind. A platform's own limit is never passed.
	Providers map[string]map[string]int `yaml:"providers"`
}

// DefaultFilesPerCall is how many files one send takes by default.
const DefaultFilesPerCall = 5

// MaxFileMB is the most a file limit may be set to, in megabytes. A file is
// read whole into memory before it is sent, so the cap bounds that too.
const MaxFileMB = 2000

// DefaultFileTypes are the media types an agent may send by default: images,
// common audio and video, text and PDF.
var DefaultFileTypes = []string{"image/*", "audio/*", "video/*", "text/plain", "text/markdown", "text/csv", "application/pdf"}

// DefaultFileMB is the largest file of each kind by default, in megabytes.
var DefaultFileMB = map[string]int{FileKindPhoto: 10, FileKindVoice: 20, FileKindVideo: 20, FileKindDocument: 20}

// MB is the largest file of kind sent on provider's channels, in megabytes:
// the provider's own where it sets one, else the node's, else the default.
func (f OutboundFiles) MB(provider, kind string) int {
	if mb := f.Providers[provider][kind]; mb > 0 {
		return mb
	}
	if mb := f.MaxMB[kind]; mb > 0 {
		return mb
	}
	return DefaultFileMB[kind]
}

// Allows reports whether an agent may send a file of media type t: one the
// types name, or whose family they name.
func (f OutboundFiles) Allows(t string) bool {
	types := f.Types
	if len(types) == 0 {
		types = DefaultFileTypes
	}
	base, _, err := mime.ParseMediaType(t)
	family, _, ok := strings.Cut(base, "/")
	if err != nil || !ok {
		return false
	}
	return slices.ContainsFunc(types, func(x string) bool { return x == base || x == family+"/*" })
}

// checkOutboundFiles checks the outbound file settings, and fills in their
// defaults.
func checkOutboundFiles(o *Orchestrator) error {
	f := &o.OutboundFiles
	switch {
	case f.MaxPerCall < 0:
		return errors.New("outbound_files.max_per_call must be positive")
	case f.MaxPerCall == 0:
		f.MaxPerCall = DefaultFilesPerCall
	}
	for _, t := range f.Types {
		if !mediaType(t) {
			return fmt.Errorf("outbound_files.types: %q is not a media type such as application/pdf or image/*", t)
		}
	}
	if err := checkKindMB("outbound_files.max_mb", f.MaxMB); err != nil {
		return err
	}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(f.Providers)) {
		mb := f.Providers[name]
		if !slices.ContainsFunc(o.Providers, func(p Provider) bool { return p.Name == name }) {
			errs = append(errs, fmt.Errorf("outbound_files.providers: no provider named %q", name))
			continue
		}
		errs = append(errs, checkKindMB("outbound_files.providers."+name, mb))
	}
	return errors.Join(errs...)
}

// checkKindMB checks a limit for each kind named.
func checkKindMB(where string, mb map[string]int) error {
	for _, kind := range slices.Sorted(maps.Keys(mb)) {
		n := mb[kind]
		switch {
		case !slices.Contains(FileKinds, kind):
			return fmt.Errorf("%s: no kind of file %q (have: %s)", where, kind, strings.Join(FileKinds, ", "))
		case n < 1 || n > MaxFileMB:
			return fmt.Errorf("%s.%s must be 1 to %d", where, kind, MaxFileMB)
		}
	}
	return nil
}

// mediaType reports whether t is a media type, or a family of them, written
// as pao compares them: lower case, with no parameters.
func mediaType(t string) bool {
	family, sub, ok := strings.Cut(t, "/")
	token := func(s string) bool {
		allowed := func(r rune) bool {
			return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$&-^_.+", r)
		}
		return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return !allowed(r) })
	}
	return ok && token(family) && (sub == "*" || token(sub))
}
