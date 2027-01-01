// Package operational keeps each person's operational folder (ADR-0148): a
// folder of pao's at <state_dir>/operational/<person>/ holding notices.jsonl,
// every notice pao sends that person, at every level, one JSON object a line,
// rotated as the node log is (package rotate).
package operational

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/rotate"
)

// NoticesFile is the name of the notice log in a person's folder.
const NoticesFile = "notices.jsonl"

// Entry is one line of notices.jsonl.
type Entry struct {
	Actor   string           `json:"actor,omitempty"`
	Time    time.Time        `json:"time"`
	Level   core.NoticeLevel `json:"level"`
	Kind    string           `json:"kind"`
	Task    string           `json:"task,omitempty"`
	Title   string           `json:"title,omitempty"`
	Trigger string           `json:"trigger,omitempty"`
	Agent   string           `json:"agent,omitempty"`
	Owner   string           `json:"owner,omitempty"`
	// Text is the notice as chat shows it, its label included.
	Text string `json:"text"`
}

// Folders is every person's operational folder, under Root.
type Folders struct {
	// Root is <state_dir>/operational.
	Root string
	// MaxSize and Keep are the rotation's limits; zero is the default.
	MaxSize int64
	Keep    int
	// Now stamps an entry; nil is time.Now.
	Now func() time.Time
}

// Dir is person's folder. A name that is not one path segment has none.
func (f Folders) Dir(person string) (string, error) {
	if person == "" || person == "." || person == ".." || strings.ContainsAny(person, `/\`+"\x00") {
		return "", fmt.Errorf("person %q has no operational folder", person)
	}
	return filepath.Join(f.Root, person), nil
}

// Ensure makes person's folder, readable by pao's user alone, if it is not
// there.
func (f Folders) Ensure(person string) error {
	dir, err := f.Dir(person)
	if err != nil {
		return err
	}
	return os.MkdirAll(dir, 0o700)
}

// Log is person's notices.jsonl, as a rotated file.
func (f Folders) Log(person string) (rotate.File, error) {
	dir, err := f.Dir(person)
	if err != nil {
		return rotate.File{}, err
	}
	return rotate.File{Path: filepath.Join(dir, NoticesFile), MaxSize: f.MaxSize, Keep: f.Keep}, nil
}

// Write appends m, a notice of pao's, to person's notices.jsonl, making the
// folder first if it is not there. m.Label is the label chat shows it with.
func (f Folders) Write(person string, m core.Message) error {
	if err := f.Ensure(person); err != nil {
		return err
	}
	log, err := f.Log(person)
	if err != nil {
		return err
	}
	now := time.Now
	if f.Now != nil {
		now = f.Now
	}
	e := Entry{Time: now().UTC(), Text: m.Text}
	if m.Label != "" {
		e.Text = m.Label + " " + m.Text
	}
	if n := m.Notice; n != nil {
		e.Actor = n.Actor
		e.Level, e.Kind, e.Task, e.Title, e.Trigger, e.Agent, e.Owner = n.Level, n.Kind, n.Task, n.Title, n.Trigger, n.Agent, n.Owner
	}
	if e.Kind == "" {
		e.Kind = core.NoticeNode
	}
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return log.Append(append(line, '\n'))
}
