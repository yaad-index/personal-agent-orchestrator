package config

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Speech is a node's transcription endpoint (ADR-0066 point 4).
type Speech struct {
	// Echo posts voice note transcripts back to their chat after delivery.
	Echo bool `yaml:"echo"`
	// URL is the endpoint's base, such as https://stt.example/v1: pao posts
	// the audio to its /audio/transcriptions.
	URL string `yaml:"url"`
	// Language is the language spoken, as an ISO 639-1 code; empty lets the
	// endpoint tell.
	Language string `yaml:"language"`
	// Secret names one of the node's secrets as the endpoint's bearer token,
	// for one that needs it.
	Secret string `yaml:"secret"`
	// MaxSeconds is the longest recording transcribed; a longer one is refused
	// with a reason. Default 600.
	MaxSeconds int `yaml:"max_seconds"`
}

// DefaultSpeechSeconds is the longest recording transcribed by default.
const DefaultSpeechSeconds = 600

// DefaultInboxDays is how long kept media stays, by default.
const DefaultInboxDays = 30

// DefaultInboxMaxMB is the largest file taken into the inbox by default, in
// megabytes; MaxInboxMaxMB is the most it may be set to. A file is read whole
// into memory before it is kept, so the cap bounds that too.
const (
	DefaultInboxMaxMB    = 20
	DefaultUIUploadMaxMB = 4096
	MaxInboxMaxMB        = 2000
)

// checkSpeech checks the transcription endpoint, and fills in its defaults.
func checkSpeech(o Orchestrator) error {
	s := o.Speech
	if s == nil {
		return nil
	}
	u, err := url.Parse(s.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("speech.url %q must be an http or https URL", s.URL)
	}
	if u.User != nil || u.RawQuery != "" {
		return errors.New("speech.url must carry no credential or query: give a credential as speech.secret")
	}
	s.URL = strings.TrimRight(s.URL, "/")
	if s.Language != "" && (len(s.Language) != 2 || strings.ToLower(s.Language) != s.Language) {
		return fmt.Errorf("speech.language %q must be a two-letter ISO 639-1 code, such as en", s.Language)
	}
	if s.Secret != "" {
		i := slices.IndexFunc(o.Secrets, func(x Secret) bool { return x.Name == s.Secret })
		switch {
		case i < 0:
			return fmt.Errorf("speech.secret: no secret named %q is configured", s.Secret)
		case o.Secrets[i].Inject != nil:
			return fmt.Errorf("speech.secret: secret %q is injected through the egress proxy; the endpoint's is its own", s.Secret)
		}
	}
	switch {
	case s.MaxSeconds < 0:
		return errors.New("speech.max_seconds must be positive")
	case s.MaxSeconds == 0:
		s.MaxSeconds = DefaultSpeechSeconds
	}
	return nil
}
