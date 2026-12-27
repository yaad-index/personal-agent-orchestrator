// Package task is the task, the unit of work pao dispatches (ADR-0036): what to
// do and what done means, how, the tags that decide where it runs, what it
// carries, and who owns it. A task is a file; the store keeps tasks in folders.
package task

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

// Status is where a task is in its life. pao sets a new task open; the agent
// working it reports the rest (ADR-0036 point 4), and pao never sets done.
type Status string

// The statuses a task can have.
const (
	Open     Status = "open"
	Assigned Status = "assigned"
	Running  Status = "running"
	Blocked  Status = "blocked"
	Done     Status = "done"
	Failed   Status = "failed"
	Canceled Status = "canceled"
	// Paused is a task pao will not dispatch because its owner no longer holds
	// a tag it carries (ADR-0060 point 4), until the operator resumes it. A
	// one-off's run paused this way keeps its assignee until the one-off is
	// removed (ADR-0062 point 4).
	Paused Status = "paused"
	// Draft is a task recorded but never dispatched until it is promoted
	// (ADR-0115 point 1): it reaches no agent and may be incomplete.
	Draft Status = "draft"
)

// Statuses are every status, in a task's usual order.
var Statuses = []Status{Draft, Open, Paused, Assigned, Running, Blocked, Done, Failed, Canceled}

// Valid reports whether s is a known status.
func (s Status) Valid() bool { return slices.Contains(Statuses, s) }

// Attachments are what an agent needs to run a task. A tool or script is still
// bound by the running agent's access and the gate (ADR-0036 point 2), except
// that a task running under its standing authorization runs the backend tools
// it names, and the shell for a script it names, unasked (ADR-0062 point 3).
// The secret is a reference, never its value (ADR-0036 point 3).
type Attachments struct {
	// Tools names tools the task uses.
	Tools []string `yaml:"tools,omitempty" json:"tools,omitempty"`
	// Scripts names scripts the task runs.
	Scripts []string `yaml:"scripts,omitempty" json:"scripts,omitempty"`
	// Secret names the secret the run needs, resolved from the orchestrator
	// config at run. The task holds only this name.
	Secret string `yaml:"secret,omitempty" json:"secret,omitempty"`
	// Checkout is a ref of the profile's repository the run's working
	// directory checks out in place of the profile's own: a pull request's head
	// (pull/<n>/head), a branch, a tag or a commit. A task with one runs only
	// on a one-off started for it, from a profile with a git source.
	Checkout string `yaml:"checkout,omitempty" json:"checkout,omitempty"`
}

// Task is one task file.
type Task struct {
	// ReportTurn is the last running report's opaque correlation key.
	// Keep it in the local store only, never in task responses.
	ReportTurn string `yaml:"report_turn,omitempty" json:"-"`
	// Interrupted flags a verified failure of the reporting turn without
	// replacing the assignee's last status. It survives log truncation.
	Interrupted bool `yaml:"interrupted,omitempty" json:"interrupted,omitempty"`
	// ID names the task. pao gives it at creation.
	ID string `yaml:"id" json:"id"`
	// Title is a short name for the task.
	Title string `yaml:"title" json:"title"`
	// Description is what to do.
	Description string `yaml:"description" json:"description"`
	// Done is the definition of done: what the agent reports as met.
	Done string `yaml:"done" json:"done"`
	// How names the skill, tool or template the task is done with. Its format
	// is open (ADR-0036 point 2).
	How string `yaml:"how,omitempty" json:"how,omitempty"`
	// Tags decide which agents may run it (ADR-0036 point 3).
	Profile string   `yaml:"profile,omitempty" json:"profile,omitempty"`
	Tags    []string `yaml:"tags" json:"tags"`
	// Owner is the subject the task belongs to, as grants name it: "operator"
	// or "agent:<name>".
	Owner string `yaml:"owner" json:"owner"`
	// Maker is the agent that made the operator's task, as grants name it,
	// where an agent made it (ADR-0073 point 6); empty where its owner did.
	Maker string `yaml:"maker,omitempty" json:"maker,omitempty"`
	// Parent is the task this one was created from, if any (ADR-0036 point 5).
	Parent string `yaml:"parent,omitempty" json:"parent,omitempty"`
	// Trigger is the trigger whose firing created it, if any (ADR-0060 point 1).
	Trigger string `yaml:"trigger,omitempty" json:"trigger,omitempty"`
	// Attachments are what an agent needs to run it.
	Attachments Attachments `yaml:"attachments,omitempty" json:"attachments,omitzero"`
	// Priority is one of the node's priorities (ADR-0113): it orders the
	// queue, and one exempt from the budget is dispatched without headroom.
	// Empty is the node's default.
	Priority string `yaml:"priority,omitempty" json:"priority,omitempty"`
	// StillAsk keeps every call of its run going to the gate, even where it
	// would run under its standing authorization (ADR-0062 point 9): the
	// owner's choice to watch this one task.
	StillAsk bool `yaml:"still_ask,omitempty" json:"still_ask,omitempty"`
	// Status is where it is in its life.
	Status Status `yaml:"status" json:"status"`
	// OutputChannel selects a dedicated one-off's initial output only.
	OutputChannel string `yaml:"output_channel,omitempty" json:"output_channel,omitempty"`
	// Assignee is the agent working it, once dispatched.
	Assignee string `yaml:"assignee,omitempty" json:"assignee,omitempty"`
	// OneOff says the assignee is a temporary agent pao spawned for this task,
	// which is killed when the task is over (ADR-0036 point 1, ADR-0006).
	OneOff bool `yaml:"one_off,omitempty" json:"one_off,omitempty"`
	// Removed says that one-off agent has been killed.
	Removed bool `yaml:"removed,omitempty" json:"removed,omitempty"`
	// Transcript is where the backend keeps the one-off's transcript, recorded
	// for a task with a secret so it can be removed with the agent (ADR-0037
	// point 3). It names a path, not anything in it.
	Transcript string `yaml:"transcript,omitempty" json:"transcript,omitempty"`
	// Released says the task was taken back from its one-off to be dispatched
	// afresh (ADR-0072 point 4): it is open, but not handed out until the
	// one-off is removed.
	Released bool `yaml:"released,omitempty" json:"released,omitempty"`
	// Attempts counts the one-offs pao could not start for it, or that went
	// away while it worked it. At MaxAttempts the task fails, so one that
	// cannot be run does not hold its trigger's queue for ever.
	Attempts int `yaml:"attempts,omitempty" json:"attempts,omitempty"`
	// Unaccepted says someone other than the operator commented on or edited
	// the operator's task since the operator last accepted it as it stands, or
	// that an agent made it and no operator answered for it (ADR-0073 point
	// 5): none of its runs is under standing authorization until the operator
	// accepts it (ADR-0072 point 6).
	Unaccepted bool `yaml:"unaccepted,omitempty" json:"unaccepted,omitempty"`
	// AwaitsAcceptance holds an unaccepted task back from dispatch: it went
	// live unaccepted, made by an agent for the operator, fired by a trigger
	// the operator has not accepted, or promoted by other than the operator,
	// so no one has read it yet. It is not assigned, and no one-off is started
	// for it, until the operator accepts it; the operator may reject it
	// instead. A standing allow can make work unseen but never makes it run
	// unseen (ADR-0073 point 5).
	AwaitsAcceptance bool `yaml:"awaits_acceptance,omitempty" json:"awaits_acceptance,omitempty"`
	// Dismissed acknowledges the current status or a single period of inactivity.
	DismissedActivity time.Time `yaml:"dismissed_activity,omitempty" json:"-"`
	Dismissed         bool      `yaml:"dismissed,omitempty" json:"dismissed,omitempty"`
	// Created and Updated are when it was made and last changed.
	Created time.Time `yaml:"created" json:"created"`
	Updated time.Time `yaml:"updated" json:"updated"`
	// Log is what was reported on the task, oldest first: the running agent's
	// comments, status changes and log lines, and a cancel (ADR-0036 point 4).
	Log []LogEntry `yaml:"log,omitempty" json:"log,omitempty"`
	// Dropped counts the oldest entries let go to keep the log at MaxLog.
	Dropped int `yaml:"dropped,omitempty" json:"dropped,omitempty"`
}

// The kinds of log entry.
const (
	EntryComment = "comment"
	EntryStatus  = "status"
	EntryLog     = "log"
	// EntryEdit records a change to a field of the task's text, with the text
	// it replaced (ADR-0072 point 3).
	EntryEdit = "edit"
)

// LogEntry is one thing reported on a task.
type LogEntry struct {
	At time.Time `yaml:"at" json:"at"`
	// By is who reported it, as grants name a subject.
	By   string `yaml:"by" json:"by"`
	Kind string `yaml:"kind" json:"kind"`
	// Status is the status set, on a status entry.
	Status Status `yaml:"status,omitempty" json:"status,omitempty"`
	// Field is the field changed, on an edit entry, whose Text is the text
	// that field held before.
	Field string `yaml:"field,omitempty" json:"field,omitempty"`
	Text  string `yaml:"text,omitempty" json:"text,omitempty"`
}

// The bounds on a task's log.
const (
	MaxLog   = 500
	MaxEntry = 4 << 10
)

// Terminal reports whether a task in status s is over: it takes no more reports
// and is kept in the archive.
func (s Status) Terminal() bool { return s == Done || s == Failed || s == Canceled }

// stopped reports whether the task's agent has no more work on it: the task
// is over, paused, or released from it.
func (t Task) stopped() bool { return t.Status.Terminal() || t.Status == Paused || t.Released }

// Log texts that marked a task unaccepted from the moment it went live,
// written before AwaitsAcceptance existed: one an agent made for the operator
// that no operator answered for, and one a trigger the operator had not
// accepted fired. A task that became unaccepted later, by an edit or comment,
// carries neither. A draft an agent promoted went live with the open status
// entry legacyPromotedText, by that agent.
const (
	legacyUnansweredMark = "standing authorization off: no operator answered for it;"
	legacyTriggerMark    = "standing authorization off: trigger "
	legacyPromotedText   = "promoted from a draft"
	legacyAcceptedMark   = "accepted as it stands:"
)

// upgradeAcceptance holds a task saved before AwaitsAcceptance existed that
// would be held had it been made now: an open operator's task, never handed
// out, unaccepted from the moment it went live: made for the operator
// unanswered, fired by an unaccepted trigger, or a draft an agent promoted
// while it was unaccepted. Its first run waits for the operator as a new
// one's does (ADR-0073 point 5). A task once handed out, or made unaccepted
// only by a later edit or comment, is left as it is.
func (t *Task) upgradeAcceptance() {
	if !t.Unaccepted || t.AwaitsAcceptance || t.Owner != access.Operator.String() || t.Status != Open || t.Assignee != "" || t.Attempts != 0 {
		return
	}
	marked := false
	for _, e := range t.Log {
		if e.Kind == EntryStatus && e.Status != Open {
			// It was handed out, or ran, before: not its first run.
			return
		}
		if e.Kind == EntryStatus && e.Text == legacyPromotedText && e.By != access.Operator.String() {
			// An agent promoted it from a draft, unaccepted as it went live.
			marked = true
		}
		if e.Kind == EntryLog && e.By == Pao && (strings.HasPrefix(e.Text, legacyUnansweredMark) || strings.HasPrefix(e.Text, legacyTriggerMark)) {
			marked = true
		}
		if e.Kind == EntryLog && strings.HasPrefix(e.Text, legacyAcceptedMark) {
			// Accepted since: unaccepted now only by a later edit or comment.
			marked = false
		}
	}
	t.AwaitsAcceptance = marked
}

// add appends e to the log, letting the oldest entries go past MaxLog.
func (t *Task) add(e LogEntry) {
	t.ReportTurn = ""
	if t.Status != Running {
		t.Interrupted = false
	}
	t.Log = append(t.Log, e)
	if over := len(t.Log) - MaxLog; over > 0 {
		t.Log = append([]LogEntry(nil), t.Log[over:]...)
		t.Dropped += over
	}
	t.Updated = e.At
}

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	idPattern   = regexp.MustCompile(`^t-[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)
)

// The bounds on a task's text, so one file stays small.
const (
	MaxTitle = 200
	MaxText  = 16 << 10
	MaxItems = 32
)

// NewID returns a fresh task id: "t-", the creation time in UTC, and a random
// suffix.
func NewID(at time.Time) (string, error) {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "t-" + at.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:]), nil
}

// ValidID reports whether id has the shape NewID gives, so an id from a caller
// can never name a path outside the store.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// Validate reports whether the task is complete and well formed. A draft
// need not carry a definition of done or tags (ADR-0115 point 2): the full
// shape is checked when it is promoted, by Validate on it as open. Nor need a
// canceled task, which may be a draft canceled: it runs nothing either.
func (t Task) Validate() error {
	draft := t.Status == Draft || t.Status == Canceled
	if !ValidID(t.ID) {
		return fmt.Errorf("id %q is not a task id", t.ID)
	}
	if strings.TrimSpace(t.Title) == "" || len(t.Title) > MaxTitle || strings.ContainsAny(t.Title, "\n\r") {
		return fmt.Errorf("title must be one line of 1 to %d bytes", MaxTitle)
	}
	if strings.TrimSpace(t.Description) == "" || len(t.Description) > MaxText {
		return fmt.Errorf("description must be 1 to %d bytes", MaxText)
	}
	if (!draft && strings.TrimSpace(t.Done) == "") || len(t.Done) > MaxText {
		return fmt.Errorf("done, the definition of done, must be 1 to %d bytes", MaxText)
	}
	if len(t.How) > MaxText {
		return fmt.Errorf("how must be at most %d bytes", MaxText)
	}
	if len(t.Tags) == 0 && !draft {
		return errors.New("at least one tag is required: tags decide where a task runs")
	}
	if err := names("tag", t.Tags); err != nil {
		return err
	}
	if t.Owner == "" {
		return errors.New("owner is required")
	}
	if t.Maker != "" && !strings.HasPrefix(t.Maker, "agent:") {
		return fmt.Errorf("maker %q is not an agent", t.Maker)
	}
	if t.Parent != "" && !ValidID(t.Parent) {
		return fmt.Errorf("parent %q is not a task id. Use a task ID or omit parent", t.Parent)
	}
	if err := items("tool", t.Attachments.Tools); err != nil {
		return err
	}
	if err := items("script", t.Attachments.Scripts); err != nil {
		return err
	}
	if s := t.Attachments.Secret; s != "" && !namePattern.MatchString(s) {
		return fmt.Errorf("secret %q must be a name: lowercase letters, digits, '-' or '_'", s)
	}
	if c := t.Attachments.Checkout; c != "" {
		if err := workdir.CheckRef(c); err != nil {
			return err
		}
	}
	if !t.Status.Valid() {
		return fmt.Errorf("status %q is not a task status", t.Status)
	}
	if t.Assignee != "" && !namePattern.MatchString(t.Assignee) {
		return fmt.Errorf("assignee %q is not an agent name", t.Assignee)
	}
	if len(t.Log) > MaxLog {
		return fmt.Errorf("at most %d log entries", MaxLog)
	}
	for i, e := range t.Log {
		switch {
		case e.Kind != EntryComment && e.Kind != EntryStatus && e.Kind != EntryLog && e.Kind != EntryEdit:
			return fmt.Errorf("log[%d]: kind %q is not comment, status, log or edit", i, e.Kind)
		case e.Kind == EntryEdit && !slices.Contains(EditFields, e.Field) && e.Field != FieldPriority && e.Field != FieldTags && e.Field != FieldProfile:
			return fmt.Errorf("log[%d]: an edit names a field of title, description, done, how, tags or priority, not %q", i, e.Field)
		case e.Kind != EntryEdit && e.Field != "":
			return fmt.Errorf("log[%d]: only an edit entry names a field", i)
		case e.Kind == EntryEdit && len(e.Text) > MaxText:
			return fmt.Errorf("log[%d]: text must be at most %d bytes", i, MaxText)
		case e.Kind == EntryStatus && !e.Status.Valid():
			return fmt.Errorf("log[%d]: status %q is not a task status", i, e.Status)
		case e.Kind != EntryStatus && e.Status != "":
			return fmt.Errorf("log[%d]: only a status entry sets a status", i)
		case e.Kind != EntryEdit && len(e.Text) > MaxEntry:
			return fmt.Errorf("log[%d]: text must be at most %d bytes", i, MaxEntry)
		case e.By == "":
			return fmt.Errorf("log[%d]: by is required", i)
		}
	}
	return nil
}

func names(what string, vs []string) error {
	if len(vs) > MaxItems {
		return fmt.Errorf("at most %d %ss", MaxItems, what)
	}
	seen := map[string]bool{}
	for _, v := range vs {
		if !namePattern.MatchString(v) {
			return fmt.Errorf("%s %q must be lowercase letters, digits, '-' or '_'", what, v)
		}
		if seen[v] {
			return fmt.Errorf("%s %q is given twice", what, v)
		}
		seen[v] = true
	}
	return nil
}

func items(what string, vs []string) error {
	if len(vs) > MaxItems {
		return fmt.Errorf("at most %d %ss", MaxItems, what)
	}
	for _, v := range vs {
		if strings.TrimSpace(v) == "" || len(v) > 256 || strings.ContainsAny(v, "\n\r\x00") {
			return fmt.Errorf("%s %q must be one non-empty line of at most 256 bytes", what, v)
		}
	}
	return nil
}
