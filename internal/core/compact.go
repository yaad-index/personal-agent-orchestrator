package core

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// CompactHowTo is how a template's backend is compacted and how its context
// usage is read (ADR-0069 point 1). Its zero value is a template pao cannot
// compact.
type CompactHowTo struct {
	// Reader names how pao reads the backend's context usage from the
	// backend's own source.
	Reader string `yaml:"reader"`
	// Window is the size, in tokens, of the context usage is a share of. It
	// follows the model and tier the template runs, so it is stated here
	// rather than read from the backend.
	Window int `yaml:"window"`
	// Command is what pao sends into the agent's session to make the backend
	// compact.
	Command string `yaml:"command"`
}

// Set reports whether any part of the how-to is given.
func (h CompactHowTo) Set() bool { return h != CompactHowTo{} }

// MaxCompactCommand bounds a compact command's length.
const MaxCompactCommand = 200

// Validate reports whether the how-to is either empty or complete: a reader
// that is one of readers, a positive window, and a one-line command.
func (h CompactHowTo) Validate(readers []string) error {
	if !h.Set() {
		return nil
	}
	switch {
	case h.Reader == "":
		return errors.New("reader is required: how pao reads the backend's context usage")
	case !slices.Contains(readers, h.Reader):
		return fmt.Errorf("reader %q is not a context reader in this build (have: %s)", h.Reader, strings.Join(readers, ", "))
	case h.Window <= 0:
		return errors.New("window must be positive: the context size in tokens, for the model and tier the template runs")
	case strings.TrimSpace(h.Command) == "":
		return errors.New("command is required: what pao sends to make the backend compact")
	case len(h.Command) > MaxCompactCommand:
		return fmt.Errorf("command is longer than %d bytes", MaxCompactCommand)
	}
	for _, r := range h.Command {
		if unicode.IsControl(r) {
			return errors.New("command must be one line of printable text")
		}
	}
	return nil
}

// CompactPolicy is when an agent is compacted and what it is asked to do
// first (ADR-0069 point 2). Its zero value is no policy: pao never compacts
// the agent.
type CompactPolicy struct {
	// OK is the share of the window used, in percent, from which compacting an
	// idle agent is welcome.
	OK float64 `yaml:"ok"`
	// Must is the share of the window used, in percent, at which compacting is
	// due whether or not the agent is idle. It is above OK.
	Must float64 `yaml:"must"`
	// Prep, when set, is sent to the agent before it is compacted, so it
	// writes out what it will need afterwards.
	Prep string `yaml:"prep"`
}

// Set reports whether the policy is given.
func (c CompactPolicy) Set() bool { return c != CompactPolicy{} }

// MaxCompactPrep bounds a prep prompt's length.
const MaxCompactPrep = 8000

// Validate reports whether the policy is either empty or has an ok threshold
// above 0 and below a must limit of at most 100, and a prep prompt that is
// text.
func (c CompactPolicy) Validate() error {
	if !c.Set() {
		return nil
	}
	switch {
	case c.OK <= 0:
		return fmt.Errorf("ok %v must be above 0: the share of the window used from which compacting an idle agent is welcome", c.OK)
	case c.Must > 100:
		return fmt.Errorf("must %v must be at most 100", c.Must)
	case c.OK >= c.Must:
		return fmt.Errorf("ok %v must be below must %v", c.OK, c.Must)
	case len(c.Prep) > MaxCompactPrep:
		return fmt.Errorf("prep is longer than %d bytes", MaxCompactPrep)
	case strings.ContainsRune(c.Prep, 0):
		return errors.New("prep must be text")
	}
	return nil
}

// ContextReading is what one line of a backend's source says of the context
// in use (ADR-0069 point 1).
type ContextReading struct {
	// Tokens is the context in use, in tokens. After a compaction the backend
	// does not size, it is 0.
	Tokens int
	// Compacted is set when the line records the backend's own compaction.
	Compacted bool
	// TurnEnded is set when the line ends an assistant turn, rather than
	// stopping it for a tool call.
	TurnEnded bool
}

// ContextReader reads an agent's context usage from the lines of its
// transcript (ADR-0069 point 1).
type ContextReader interface {
	// Format is the transcript format the reader reads.
	Format() string
	// Read returns what line says of the context in use; ok is false for a
	// line that says nothing of it.
	Read(line []byte) (r ContextReading, ok bool)
}
