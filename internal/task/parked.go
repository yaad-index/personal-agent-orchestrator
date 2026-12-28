package task

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"
)

// Responsiveness says what an assignee is doing, as a trigger's turn
// needs to know (ADR-0126 point 5).
type Responsiveness interface {
	// Asking says a question a call of agent raised waits on the operator.
	Asking(agent string) bool
	// Unresponsive says agent has no question waiting, no call running, and
	// has written nothing, been sent nothing and had no question settle for
	// the node's tasks.unresponsive_after; silent is for how long. An agent
	// whose calls and last activity are not yet known is not unresponsive.
	Unresponsive(agent string, progress time.Time) (silent time.Duration, ok bool)
}

// parkedNote is the log line of a task whose one-off agent waits on the
// operator, so the task gives up its trigger's turn.
func parkedNote(agent string) string {
	return fmt.Sprintf("its one-off %s waits on the operator's answer, so it gives up its trigger's turn: the trigger's next task goes on", agent)
}

// parkedTask says t gave up its trigger's turn: its one-off waits on the
// operator, or did while it held t, and does not take the turn back. A
// task's first wait is noted in its log.
func (d *Dispatcher) parkedTask(t Task) bool {
	if !t.OneOff || t.Trigger == "" {
		return false
	}
	note := parkedNote(t.Assignee)
	if slices.ContainsFunc(t.Log, func(e LogEntry) bool { return e.By == Pao && e.Text == note }) {
		return true
	}
	if d.Responsive == nil || !d.Responsive.Asking(t.Assignee) {
		return false
	}
	d.note(t.ID, note)
	return true
}

// assigneeUnresponsive retries idle work without charging a launch failure.
func (d *Dispatcher) assigneeUnresponsive(ctx context.Context, before Task) bool {
	if d.Responsive == nil || before.Interrupted {
		return false
	}
	// Dispatcher observations (such as "gone quiet") are not task progress.
	progress := before.Created
	for _, e := range before.Log {
		if e.By != Pao || e.Kind == EntryStatus {
			progress = e.At
		}
	}
	silent, ok := d.Responsive.Unresponsive(before.Assignee, progress)
	if !ok {
		return false
	}
	d.Svc.mu.Lock()
	t, folder, err := d.Svc.Store.Get(before.ID)
	if err != nil || t.stopped() || t.Interrupted || t.Assignee != before.Assignee || !t.Updated.Equal(before.Updated) || t.Status != before.Status {
		d.Svc.mu.Unlock()
		return false
	}
	why := fmt.Sprintf("%s stopped answering for %s", t.Assignee, silent.Round(time.Second))
	if t.OneOff {
		t.setStatus(Open)
		t.Released = true
		why += "; released to be dispatched afresh"
	} else {
		t.setStatus(Assigned)
		why += "; reassigned to the same agent"
	}
	t.add(LogEntry{At: d.Svc.now(), By: Pao, Kind: EntryStatus, Status: t.Status, Text: why})
	err = d.Svc.Store.Put(folder, t)
	d.Svc.mu.Unlock()
	if err != nil {
		slog.Warn("dispatch: could not reclaim idle task", "task", t.ID, "error", err)
		return false
	}
	if !t.OneOff {
		if err := d.Fleet.Deliver(ctx, t.Assignee, t.Owner, d.brief(t, t.Assignee)); err != nil {
			// Keep the reservation for the next timeout.
			slog.Warn("dispatch: could not redeliver task", "task", t.ID, "error", err)
		}
	}
	d.Svc.notify(ctx, t, Pao, head(t)+": "+why+".")
	return true
}

// heldByParked says t waits because a parked task of its trigger holds a
// read-write folder t's one-off from profile would need, and tells the
// operator so once.
func (d *Dispatcher) heldByParked(t Task, parked []string) bool {
	if len(parked) == 0 || d.FolderClash == nil || d.Svc.Carries == nil {
		return false
	}
	wants := t.Tags
	for _, agent := range parked {
		folder, clash := d.FolderClash(d.Svc.Carries(agent), wants)
		if !clash {
			continue
		}
		why := fmt.Sprintf("the one-off %s of a parked task of trigger %s holds folder %s read-write, which this task's one-off would need", agent, t.Trigger, folder)
		d.wait(t.ID, why)
		if d.begin(d.toldHeld, t.ID) && d.Warn != nil {
			d.Warn(fmt.Sprintf("%s waits: %s, until that task's question is answered or it ends.", head(t), why))
		}
		return true
	}
	return false
}
