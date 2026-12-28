package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// TriggersCmd groups the commands on triggers, which fire tasks (ADR-0060).
type TriggersCmd struct {
	List   TriggersListCmd   `cmd:"" help:"List the triggers."`
	Show   TriggersShowCmd   `cmd:"" help:"Show one trigger and what it did."`
	Set    TriggersSetCmd    `cmd:"" help:"Make or replace a trigger, owned by the operator, from a YAML file."`
	Remove TriggersRemoveCmd `cmd:"" help:"Remove a trigger; the tasks it fired stay."`
	Fire   TriggersFireCmd   `cmd:"" help:"Fire a trigger now, by hand."`
	Resume TriggersResumeCmd `cmd:"" help:"Make a paused trigger active again, once its owner holds its task's tags."`
	Key    TriggersKeyCmd    `cmd:"" help:"Give a call trigger a new key; the old one fires nothing from then on."`
	Accept TriggersAcceptCmd `cmd:"" help:"Accept a trigger an agent set without your answer, as it stands, so the tasks it fires start accepted."`
}

// TriggersListCmd lists the triggers.
type TriggersListCmd struct{ NodeFlags }

// Run implements triggers list.
func (c TriggersListCmd) Run() error { return c.run(os.Stdout) }

func (c TriggersListCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	ts, err := cl.Triggers(ctx)
	if err != nil {
		return err
	}
	for _, t := range ts {
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", t.Name, t.State, signalText(t.Signal), t.LastTask); err != nil {
			return err
		}
	}
	return nil
}

func signalText(s trigger.Signal) string {
	var at string
	switch {
	case s.Every != "":
		at = "every " + s.Every
	case s.Daily != "":
		at = "daily " + s.Daily
	case s.Weekly != "":
		at = "weekly " + s.Weekly
	default:
		return s.Kind
	}
	if s.Kind == trigger.SignalTime {
		return at
	}
	// a manual or call template that also has a schedule
	return s.Kind + ", " + at
}

// TriggersShowCmd shows one trigger.
type TriggersShowCmd struct {
	NodeFlags
	Name string `arg:"" help:"The trigger's name."`
}

// Run implements triggers show.
func (c TriggersShowCmd) Run() error { return c.run(os.Stdout) }

func (c TriggersShowCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	t, err := cl.Trigger(ctx, c.Name)
	if err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "name:      %s\nstate:     %s\nsignal:    %s\nowner:     %s\ntask:      %s\ntags:      %s\n", t.Name, t.State, signalText(t.Signal), t.Owner, t.Task.Title, strings.Join(t.Task.Tags, ", "))
	if t.Maker != "" {
		fmt.Fprintf(&b, "made by:   %s\n", t.Maker)
	}
	if t.Unaccepted {
		fmt.Fprintf(&b, "unaccepted: an agent set it without your answer; each task it fires goes to the gate until you accept it (pao triggers accept %s)\n", t.Name)
	}
	if t.LastTask != "" {
		fmt.Fprintf(&b, "last task: %s (%s)\n", t.LastTask, t.Fired.Format(time.RFC3339))
	}
	for _, e := range t.Log {
		fmt.Fprintf(&b, "  %s  %s", e.At.Format(time.RFC3339), e.Text)
		if e.Task != "" {
			fmt.Fprintf(&b, " (%s)", e.Task)
		}
		b.WriteString("\n")
	}
	_, err = io.WriteString(w, b.String())
	return err
}

// TriggersSetCmd makes or replaces a trigger from a file.
type TriggersSetCmd struct {
	NodeFlags
	File string `arg:"" type:"existingfile" help:"A YAML file holding the trigger: name, signal and task."`
}

// Run implements triggers set.
func (c TriggersSetCmd) Run() error { return c.run(os.Stdout) }

func (c TriggersSetCmd) run(w io.Writer) error {
	b, err := os.ReadFile(c.File)
	if err != nil {
		return err
	}
	var t trigger.Trigger
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&t); err != nil {
		return fmt.Errorf("%s: %w", c.File, err)
	}
	if strings.TrimSpace(t.Name) == "" {
		return fmt.Errorf("%s: set the trigger name before submitting it", c.File)
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	got, err := cl.SetTrigger(ctx, t)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "%s %s\n", got.Trigger.Name, got.Trigger.State); err != nil {
		return err
	}
	return printKey(w, got.Trigger.Name, got.Key)
}

// printKey shows a call trigger's new key, the one time it is shown.
func printKey(w io.Writer, name, key string) error {
	if key == "" {
		return nil
	}
	_, err := fmt.Fprintf(w, "key: %s\nThis key is shown once and is not kept: store it where the caller reads it. A call fires %s with\n  POST /v1/signal/%s, header Authorization: Bearer <key>, the body its payload.\n", key, name, name)
	return err
}

// TriggersKeyCmd gives a call trigger a new key.
type TriggersKeyCmd struct {
	NodeFlags
	Name string `arg:"" help:"The call trigger's name."`
}

// Run implements triggers key.
func (c TriggersKeyCmd) Run() error { return c.run(os.Stdout) }

func (c TriggersKeyCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	key, err := cl.RotateTriggerKey(ctx, c.Name)
	if err != nil {
		return err
	}
	return printKey(w, c.Name, key)
}

// TriggersRemoveCmd removes a trigger.
type TriggersRemoveCmd struct {
	NodeFlags
	Name string `arg:"" help:"The trigger's name."`
}

// Run implements triggers remove.
func (c TriggersRemoveCmd) Run() error { return c.run(os.Stdout) }

func (c TriggersRemoveCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	if err := cl.RemoveTrigger(ctx, c.Name); err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s removed\n", c.Name)
	return err
}

// TriggersFireCmd fires a trigger by hand.
type TriggersFireCmd struct {
	NodeFlags
	Name    string `arg:"" help:"The trigger's name."`
	Title   string `help:"Override the task title for this firing only."`
	Target  string `help:"Stable target for grouping repeat signals while the task is active."`
	Payload string `help:"Text the task is given to read, as data."`
}

// Run implements triggers fire.
func (c TriggersFireCmd) Run() error { return c.run(os.Stdout) }

func (c TriggersFireCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	t, err := cl.FireTrigger(ctx, c.Name, trigger.FireInput{Target: c.Target, Title: c.Title, Payload: c.Payload})
	if err != nil {
		return err
	}
	if t.ID == "" {
		_, err = fmt.Fprintf(w, "%s: reminder sent\n", c.Name)
		return err
	}
	_, err = fmt.Fprintln(w, t.ID)
	return err
}

// TriggersResumeCmd resumes a paused trigger.
type TriggersResumeCmd struct {
	NodeFlags
	Name string `arg:"" help:"The trigger's name."`
}

// Run implements triggers resume.
func (c TriggersResumeCmd) Run() error { return c.run(os.Stdout) }

func (c TriggersResumeCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	t, err := cl.ResumeTrigger(ctx, c.Name)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s %s\n", t.Name, t.State)
	return err
}

// TriggersAcceptCmd accepts a trigger as it stands, as the operator.
type TriggersAcceptCmd struct {
	NodeFlags
	Name string `arg:"" help:"The trigger's name."`
}

// Run implements triggers accept.
func (c TriggersAcceptCmd) Run() error { return c.run(os.Stdout) }

func (c TriggersAcceptCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	t, err := cl.AcceptTrigger(ctx, c.Name)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s accepted\n", t.Name)
	return err
}
