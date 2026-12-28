package update

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// RecordFile is the self-update record in the node's state directory: the
// outcome of the last update, until the build that serves has reported it,
// and the releases that failed, which automatic updates skip.
const RecordFile = "self-update.json"

// Outcome is how one update went.
type Outcome struct {
	From string    `json:"from"`
	To   string    `json:"to"`
	At   time.Time `json:"at"`
	// Updated is set when the node now runs To.
	Updated bool `json:"updated"`
	// Reason is why the update did not happen or was rolled back.
	Reason string `json:"reason,omitempty"`
}

// Record is what RecordFile holds.
type Record struct {
	// Last is the last update's outcome, kept until Reported.
	Last     *Outcome `json:"last,omitempty"`
	Reported bool     `json:"reported,omitempty"`
	// Failed are the releases that failed their checksum, the configuration
	// check or their start. An automatic update never tries one again; a newer
	// release does, a pin newly set to one tries it once more, and removing
	// the file lets each be tried again.
	Failed []string `json:"failed,omitempty"`
	// FailedPins maps a failed release to the pin that was in effect when it
	// last failed. A pin already in effect then does not try it again; the
	// entry is dropped once the pin changes, so setting that pin again does.
	FailedPins map[string]string `json:"failed_pins,omitempty"`
	// Attempt is the release last being staged and the pin in effect then,
	// written before it is staged so that a failure recorded later, by the
	// node or by its supervisor after a failed start, knows the pin.
	Attempt *Attempt `json:"attempt,omitempty"`
}

// Attempt is one release being tried and the pin in effect for it.
type Attempt struct {
	Tag string `json:"tag"`
	Pin string `json:"pin,omitempty"`
}

// ReadRecord reads the record in stateDir; a missing one is empty.
func ReadRecord(stateDir string) (Record, error) {
	var r Record
	b, err := os.ReadFile(filepath.Join(stateDir, RecordFile))
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(b, &r)
}

// WriteRecord writes r to stateDir whole.
func WriteRecord(stateDir string, r Record) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(stateDir, RecordFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// RecordOutcome sets o as the last outcome, to report, and adds a failed
// release to the ones automatic updates skip, with the pin its attempt was
// made under.
func RecordOutcome(stateDir string, o Outcome) error {
	return recordOutcome(stateDir, o, nil)
}

// recordOutcome is RecordOutcome with the attempt the outcome is of, when the
// caller knows it: it stands in for an attempt the record lacks, so the pin a
// release failed under is kept even then.
func recordOutcome(stateDir string, o Outcome, attempt *Attempt) error {
	r, err := ReadRecord(stateDir)
	if err != nil {
		r = Record{} // a damaged record must not hide this outcome
	}
	if o.At.IsZero() {
		o.At = time.Now().UTC()
	}
	r.Last, r.Reported = &o, false
	if attempt != nil && attempt.Tag == o.To && (r.Attempt == nil || r.Attempt.Tag != o.To) {
		r.Attempt = attempt
	}
	if !o.Updated && o.To != "" {
		if !slices.Contains(r.Failed, o.To) {
			r.Failed = append(r.Failed, o.To)
		}
		if r.Attempt != nil && r.Attempt.Tag == o.To && r.Attempt.Pin != "" {
			if r.FailedPins == nil {
				r.FailedPins = map[string]string{}
			}
			r.FailedPins[o.To] = r.Attempt.Pin
		}
	}
	if r.Attempt != nil && r.Attempt.Tag == o.To {
		r.Attempt = nil
	}
	return WriteRecord(stateDir, r)
}

// RecordInstall records in stateDir how installing s went (err nil when the
// node now runs it), under the pin it was staged with.
func (s *Staged) RecordInstall(stateDir string, err error) error {
	from := s.Report.From
	if from == "" {
		from = "the previous build"
	}
	o := Outcome{From: from, To: s.Tag, Updated: err == nil}
	if err != nil {
		o.Reason = err.Error()
	}
	return recordOutcome(stateDir, o, &Attempt{Tag: s.Tag, Pin: s.Report.Pin})
}

// TakeOutcome returns the last outcome not yet reported and marks it
// reported, so it is reported once; nil when there is none.
func TakeOutcome(stateDir string) (*Outcome, error) {
	r, err := ReadRecord(stateDir)
	if err != nil || r.Last == nil || r.Reported {
		return nil, err
	}
	r.Reported = true
	return r.Last, WriteRecord(stateDir, r)
}

// Text says o in a line for the operator.
func (o Outcome) Text() string {
	if o.Updated {
		return "pao updated itself from " + o.From + " to " + o.To + "."
	}
	return "pao did not update itself from " + o.From + " to " + o.To + ": " + o.Reason + ". It runs " + o.From + " and will not try " + o.To + " again automatically."
}
