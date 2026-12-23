package task

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// Responsiveness says what a one-off assignee is doing, as a trigger's turn
// needs to know (ADR-0126 point 5).
type Responsiveness interface {
	// Asking says a question a call of agent raised waits on the operator.
	Asking(agent string) bool
	// Unresponsive says agent has no question waiting, no call running, and
	// has written nothing, been sent nothing and had no question settle for
	// the node's tasks.unresponsive_after; silent is for how long. An agent
	// whose calls and last activity are not yet known is not unresponsive.
	Unresponsive(agent string) (silent time.Duration, ok bool)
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

// assigneeUnresponsive gives t back when its one-off has stopped answering,
// counting a try, as assigneeGone does for one that went away.
func (d *Dispatcher) assigneeUnresponsive(ctx context.Context, t Task) bool {
	if !t.OneOff || d.Responsive == nil {
		return false
	}
	silent, ok := d.Responsive.Unresponsive(t.Assignee)
	if !ok {
		return false
	}
	why := fmt.Sprintf("its one-off %s stopped answering: no question waiting, no call running, and nothing from it for %s", t.Assignee, silent.Round(time.Second))
	n, failed := d.attemptFailed(ctx, t.ID, t.Assignee, why)
	if n == 0 || failed {
		return n > 0
	}
	d.Svc.notify(ctx, t, Pao, fmt.Sprintf("%s: %s; it is dispatched afresh (attempt %d of %d).", head(t), why, n, MaxAttempts))
	return true
}

// heldByParked says t waits because a parked task of its trigger holds a
// read-write folder t's one-off from recipe would need, and tells the
// operator so once.
func (d *Dispatcher) heldByParked(t Task, recipe string, parked []string) bool {
	if len(parked) == 0 || d.FolderClash == nil || d.Svc.Carries == nil {
		return false
	}
	var wants []string
	for _, r := range d.OneOffs.Recipes() {
		if r.Name == recipe {
			wants = r.Tags
		}
	}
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
