// Package trigger is what fires a task (ADR-0060): a stored definition of an
// owner, the signal it waits for and the task it fires. A firing creates an
// ordinary task (ADR-0037), owned by the trigger's owner, which pao dispatches
// by its tags as any other. A trigger runs nothing itself.
package trigger

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// The kinds of signal a trigger waits for (ADR-0060 point 2).
//
// A trigger is one kind of task template, launched three ways: by hand at any
// time, by an outside call (a call signal, with its own key), and on a
// schedule. The schedule is a property of the template, not a kind of its own:
// a manual or call signal may carry one (every, daily or weekly) beside how it
// is otherwise fired, and a time signal is a template whose only other launch
// is by hand. Any template, scheduled or not, is fired by hand the same way,
// and a call template answers its key whether or not it has a schedule.
const (
	// SignalTime is a schedule pao checks about once a minute; it always
	// carries one.
	SignalTime = "time"
	// SignalManual is fired on demand by the operator, and may carry a
	// schedule too.
	SignalManual = "manual"
	// SignalCall is fired by an HTTP call carrying the trigger's own key, and
	// may carry a schedule too.
	SignalCall = "call"
)

// The states of a trigger.
const (
	// Active fires on its signal.
	Active = "active"
	// Paused does not fire until the operator resumes it: its owner no longer
	// holds a tag its task carries (ADR-0060 point 4).
	Paused = "paused"
)

// MinEvery is the shortest interval a schedule may repeat at: pao checks about
// once a minute, so a shorter one would not be kept anyway.
const MinEvery = time.Minute

// MaxNotify is the longest reminder a trigger may carry.
const MaxNotify = 2000

// MaxLog is how many log entries a trigger keeps, the oldest let go first.
const MaxLog = 50

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Signal is what a trigger waits for: how it is fired from outside, and its
// schedule, if it has one.
type Signal struct {
	// Kind is time, manual or call.
	Kind string `yaml:"kind" json:"kind"`
	// Every repeats a scheduled signal at this interval, from the last firing.
	Every string `yaml:"every,omitempty" json:"every,omitempty"`
	// Daily fires a scheduled signal once a day at this time, "HH:MM", in the
	// node's local time.
	Daily string `yaml:"daily,omitempty" json:"daily,omitempty"`
	// Weekly fires a scheduled signal once a week on this day at this time,
	// "Mon 07:30", in the node's local time.
	Weekly string `yaml:"weekly,omitempty" json:"weekly,omitempty"`
}

// Spec is the task a trigger fires, defined inline (ADR-0060 point 1).
type Spec struct {
	AllowDuplicates bool             `yaml:"allow_duplicates,omitempty" json:"allow_duplicates,omitempty"`
	Title           string           `yaml:"title" json:"title"`
	Description     string           `yaml:"description" json:"description"`
	Done            string           `yaml:"done" json:"done"`
	How             string           `yaml:"how,omitempty" json:"how,omitempty"`
	Profile         string           `yaml:"profile,omitempty" json:"profile,omitempty"`
	Tags            []string         `yaml:"tags" json:"tags"`
	Attachments     task.Attachments `yaml:"attachments,omitempty" json:"attachments,omitzero"`
	// StillAsk keeps the calls of each task it fires going to the gate
	// (ADR-0062 point 9).
	StillAsk bool `yaml:"still_ask,omitempty" json:"still_ask,omitempty"`
	// Priority is each fired task's priority; empty is the node's default
	// (ADR-0113).
	Priority string `yaml:"priority,omitempty" json:"priority,omitempty"`
}

// Entry is one thing that happened to a trigger.
type Entry struct {
	At time.Time `yaml:"at" json:"at"`
	// Text says what: a task it fired, a firing it skipped and why, a pause or
	// a resume.
	Text string `yaml:"text" json:"text"`
	// Task is the task a firing created, if any.
	Task string `yaml:"task,omitempty" json:"task,omitempty"`
}

// Trigger is one trigger.
type Trigger struct {
	Grantor        string `yaml:"grantor,omitempty" json:"grantor,omitempty"`
	GrantorProfile string `yaml:"grantor_profile,omitempty" json:"grantor_profile,omitempty"`
	GrantorUser    string `yaml:"grantor_user,omitempty" json:"grantor_user,omitempty"`
	rootApproval   string
	Name           string `yaml:"name" json:"name"`
	// Owner is the subject its tasks belong to, as grants name it.
	Owner  string `yaml:"owner" json:"owner"`
	Signal Signal `yaml:"signal" json:"signal"`
	// Task is the task a firing makes. A trigger has a task or a Notify, not
	// both.
	Task Spec `yaml:"task,omitempty" json:"task,omitzero"`
	// Notify, in place of a task, is a reminder: the message a firing sends
	// its owner, with no agent and no task (ADR-0060 point 6).
	Notify string `yaml:"notify,omitempty" json:"notify,omitempty"`
	// Level is a reminder's notice level (ADR-0148 point 1): info, warn or
	// error. "" is warn, since its owner asked for it.
	Level string `yaml:"level,omitempty" json:"level,omitempty"`
	// State is active or paused.
	State string `yaml:"state" json:"state"`
	// Created is when it was made; a schedule counts from it until it fires.
	Created time.Time `yaml:"created" json:"created"`
	// Fired is when it last created a task, and LastTask that task.
	Fired    time.Time `yaml:"fired,omitempty" json:"fired,omitzero"`
	LastTask string    `yaml:"last_task,omitempty" json:"last_task,omitempty"`
	// Checked is the last scheduled time it was considered for, fired or not,
	// so a firing that was skipped is not tried again for the same time.
	Checked time.Time `yaml:"checked,omitempty" json:"checked,omitzero"`
	Log     []Entry   `yaml:"log,omitempty" json:"log,omitempty"`
	// KeyHash is the hash of a call trigger's key; the key itself is shown
	// once, when it is issued, and never kept (ADR-0060 point 2).
	KeyHash string `yaml:"key_hash,omitempty" json:"key_hash,omitempty"`
	// Maker records the agent that set the trigger (ADR-0155).
	Maker string `yaml:"maker,omitempty" json:"maker,omitempty"`
	// Unaccepted says an agent set it and no operator answered for it: each
	// task it fires starts unaccepted until the operator accepts it as it
	// stands (ADR-0073 point 5).
	Unaccepted bool `yaml:"unaccepted,omitempty" json:"unaccepted,omitempty"`
}

// definition is what a trigger does, apart from its state and history: what
// an operator approved and what must still stand when the act is done.
type definition struct {
	Owner  string `json:"owner"`
	Signal Signal `json:"signal"`
	Task   Spec   `json:"task,omitzero"`
	Notify string `json:"notify,omitempty"`
	Level  string `json:"level,omitempty"`
}

func (t Trigger) definition() definition {
	return definition{Owner: t.Owner, Signal: t.Signal, Task: t.Task, Notify: t.Notify, Level: t.Level}
}

// Notice is the notice a reminder of t's is (ADR-0148): warn unless t sets
// another level.
func (t Trigger) Notice() core.Notice {
	n := *core.NewNotice(core.NoticeReminder)
	if t.Level != "" {
		n.Level, _ = core.ParseNoticeLevel(t.Level)
	}
	n.Trigger, n.Owner = t.Name, t.Owner
	return n
}

// Validate reports whether t is a whole trigger.
func (t Trigger) Validate() error {
	return errors.Join(t.validateDefinition(), t.authority().Validate())
}
func (t Trigger) validateDefinition() error {
	var errs []error
	if !namePattern.MatchString(t.Name) {
		errs = append(errs, fmt.Errorf("name %q must be lowercase letters, digits, '-' or '_', at most 64", t.Name))
	}
	if t.Maker != "" && !strings.HasPrefix(t.Maker, "agent:") {
		errs = append(errs, fmt.Errorf("maker %q is not an agent", t.Maker))
	}
	switch t.State {
	case Active, Paused:
	default:
		errs = append(errs, fmt.Errorf("state %q is not %s or %s", t.State, Active, Paused))
	}
	if err := t.Signal.validate(); err != nil {
		errs = append(errs, err)
	}
	if t.Level != "" {
		if _, err := core.ParseNoticeLevel(t.Level); err != nil {
			errs = append(errs, err)
		}
		if t.Notify == "" {
			errs = append(errs, errors.New("level is a reminder's: a trigger with a task has none"))
		}
	}
	if t.Notify != "" {
		switch {
		case !t.Task.isZero():
			errs = append(errs, errors.New("a trigger has a task or a notify, not both"))
		case len(t.Notify) > MaxNotify:
			errs = append(errs, fmt.Errorf("notify is at most %d bytes", MaxNotify))
		}
		return errors.Join(errs...)
	}
	// the task it fires must be one, as any task is checked when made
	if t.Task.Profile == "" {
		errs = append(errs, errors.New("task.profile is required"))
	}
	probe := task.Task{ID: "t-20000101-000000-000000", Title: t.Task.Title, Description: t.Task.Description, Done: t.Task.Done, How: t.Task.How, Profile: t.Task.Profile, Tags: t.Task.Tags, Attachments: t.Task.Attachments, Owner: "operator", Grantor: "operator", Status: task.Open}
	if err := probe.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("task: %w", err))
	}
	return errors.Join(errs...)
}

func (s Spec) isZero() bool {
	return s.Profile == "" && s.Title == "" && s.Description == "" && s.Done == "" && s.How == "" && len(s.Tags) == 0 &&
		len(s.Attachments.Tools) == 0 && len(s.Attachments.Scripts) == 0 && s.Attachments.Secret == "" && !s.StillAsk && !s.AllowDuplicates
}

// Scheduled reports whether the signal carries a schedule: every, daily or
// weekly. A scheduled trigger fires on its own besides how its kind fires it.
func (s Signal) Scheduled() bool {
	return s.Every != "" || s.Daily != "" || s.Weekly != ""
}

func (s Signal) validate() error {
	switch s.Kind {
	case SignalManual, SignalCall, SignalTime:
	default:
		return fmt.Errorf("signal kind %q is not %s, %s or %s", s.Kind, SignalTime, SignalManual, SignalCall)
	}
	set := 0
	for _, v := range []string{s.Every, s.Daily, s.Weekly} {
		if v != "" {
			set++
		}
	}
	switch {
	case set > 1:
		return errors.New("a schedule is one of every, daily or weekly")
	case set == 0 && s.Kind == SignalTime:
		return errors.New("a time signal has one of every, daily or weekly")
	case set == 0:
		return nil
	}
	switch {
	case s.Every != "":
		d, err := time.ParseDuration(s.Every)
		if err != nil || d < MinEvery {
			return fmt.Errorf("every %q must be a duration of at least %s", s.Every, MinEvery)
		}
	case s.Daily != "":
		if _, _, err := clock(s.Daily); err != nil {
			return err
		}
	default:
		if _, _, _, err := week(s.Weekly); err != nil {
			return err
		}
	}
	return nil
}

// sameSchedule reports whether two signals carry the same schedule, or none.
func sameSchedule(a, b Signal) bool {
	return a.Every == b.Every && a.Daily == b.Daily && a.Weekly == b.Weekly
}

// weekdays are the days a weekly signal names, as it writes them.
var weekdays = map[string]time.Weekday{
	"mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday, "thu": time.Thursday,
	"fri": time.Friday, "sat": time.Saturday, "sun": time.Sunday,
}

// week reads a weekly signal, "Mon 07:30": a day's first three letters, in
// any case, and a time of day.
func week(s string) (time.Weekday, int, int, error) {
	day, at, _ := strings.Cut(s, " ")
	d, known := weekdays[strings.ToLower(day)]
	if !known {
		return 0, 0, 0, fmt.Errorf("weekly %q must be a day and a time of day, such as \"Mon 07:30\"", s)
	}
	h, m, err := clock(at)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("weekly %q must be a day and a time of day, such as \"Mon 07:30\"", s)
	}
	return d, h, m, nil
}

func clock(s string) (int, int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil || !strings.Contains(s, ":") || len(s) != 5 {
		return 0, 0, fmt.Errorf("daily %q must be a time of day, HH:MM", s)
	}
	return t.Hour(), t.Minute(), nil
}

// Due returns the latest scheduled time of a scheduled trigger at or before now that
// it has not yet been considered for, and whether there is one. Missed times
// collapse to the latest, so a trigger whose node was down fires once at start,
// not once per time it missed (ADR-0060 point 2).
func (t Trigger) Due(now time.Time) (time.Time, bool) {
	if t.State != Active || !t.Signal.Scheduled() {
		return time.Time{}, false
	}
	since := t.Created
	if t.Checked.After(since) {
		since = t.Checked
	}
	var at time.Time
	if t.Signal.Every != "" {
		every, err := time.ParseDuration(t.Signal.Every)
		if err != nil {
			return time.Time{}, false
		}
		at = since.Add(every)
		if at.After(now) {
			return time.Time{}, false
		}
		// the latest step at or before now
		at = at.Add(now.Sub(at) / every * every)
	} else if t.Signal.Daily != "" {
		h, m, err := clock(t.Signal.Daily)
		if err != nil {
			return time.Time{}, false
		}
		local := now.In(time.Local)
		at = time.Date(local.Year(), local.Month(), local.Day(), h, m, 0, 0, time.Local)
		if at.After(now) {
			at = at.AddDate(0, 0, -1)
		}
	} else {
		d, h, m, err := week(t.Signal.Weekly)
		if err != nil {
			return time.Time{}, false
		}
		// the day's time this week, moved back to the named day, and a week
		// further back if that is still to come
		local := now.In(time.Local)
		back := (int(local.Weekday()) - int(d) + 7) % 7
		at = time.Date(local.Year(), local.Month(), local.Day()-back, h, m, 0, 0, time.Local)
		if at.After(now) {
			at = at.AddDate(0, 0, -7)
		}
	}
	if !at.After(since) {
		return time.Time{}, false
	}
	return at, true
}

func (t *Trigger) add(e Entry) {
	t.Log = append(t.Log, e)
	if over := len(t.Log) - MaxLog; over > 0 {
		t.Log = append([]Entry(nil), t.Log[over:]...)
	}
}

// ValidateForMigration permits an earlier format migration to preserve a
// legacy owner until startup can resolve its launch record.
func (t Trigger) ValidateForMigration() error {
	if t.Grantor == "" {
		return t.validateDefinition()
	}
	return t.Validate()
}
