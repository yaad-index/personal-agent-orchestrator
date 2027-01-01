package task

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
)

// Profile is a profile a one-off agent could be spawned from for a task.
type Profile struct {
	Name    string
	Account string
	Budget  core.BudgetRule
	// Checkouts says it can check out a task's ref: its working directory is
	// a git clone into a directory of its own.
	Checkouts bool
}

// OneOffResult records cleanup outcomes independently of task success.
type OneOffResult struct {
	Harvest       string
	Gone          bool
	TranscriptErr error
	WorkdirReason string
}

// OneOffs spawns and kills the agents pao starts for tasks
// (ADR-0036 point 1). Both act for the task's owner as requester, so the
// access matrix and the gate judge them as they would the owner's own spawn or
// kill (ADR-0006 points 2 and 3).
type OneOffs interface {
	LaunchProfiles() []Profile
	// Spawn starts an agent from profile and returns its resolved profile once
	// ready. The dispatcher needs the actual tags before assignment,
	// while the worker still confers none. A secret, when named, is
	// materialized for that agent's run alone; a checkout is the ref its
	// working directory checks out. An empty output channel selects local.
	// Call starting with the chosen name before starting the sandbox.
	// Only the explicitly requested task tags are passed to the launch.
	Spawn(ctx context.Context, owner access.Subject, profile, secret, checkout, channel string, tags []string, starting func(string)) (core.Profile, error)
	// Kill tears agent down, harvesting first, and returns an OneOffResult.
	// Gone says there was no such agent to kill.
	// A non-empty transcript is the path of the agent's transcript, kept with
	// the harvest for audit (#618). TranscriptErr is why that copy failed, nil when it
	// was made or not asked for; a failed copy does not fail the kill.
	Kill(ctx context.Context, owner access.Subject, agent, transcript string) (OneOffResult, error)
	// Forget removes a killed agent's transcript and confirms it is gone. A
	// transcript it cannot find, or cannot remove, is an error.
	Forget(agent, transcript string) error
}

// Liveness says whether an agent has gone quiet (ADR-0007 point 5).
type Liveness interface {
	// Stalled returns the last activity and whether the agent is idle.
	Stalled(agent string) (time.Time, bool)
}

// retryRemoval is how long after a failed kill it is tried again, and
// retrySpawn after a failed spawn, so a refused one is not asked about on
// every pass.
const (
	retryRemoval = 5 * time.Minute
	retrySpawn   = 5 * time.Minute
)

// Only the explicitly selected profile can supply this task's runtime.
func (d *Dispatcher) selectedProfile(t Task) (name, why, detail string) {
	owner, err := access.ParseSubject(t.Owner)
	if err != nil {
		return "", "its owner is not a subject", ""
	}
	holder := access.Holder{Policy: d.Svc.TagPolicy, Auth: d.Svc.Auth, Carries: d.Svc.Carries}
	if t.Grantor == "" {
		if tag, missing := holder.Unheld(owner, access.Spawn, t.Tags); missing {
			return "", fmt.Sprintf("owner %s cannot spawn with tag %q. Check the carried tags and spawn grants", t.Owner, tag), ""
		}
	}
	if tool := d.unreached(t.Tags, t); tool != "" {
		return "", "its tags do not reach the attached tool " + tool + ". Grant tool access to a task tag or remove the attachment", ""
	}
	if !d.carriesSecret(t.Tags, t) {
		return "", "its tags do not reach the attached secret " + t.Attachments.Secret, ""
	}
	for _, p := range d.OneOffs.LaunchProfiles() {
		if p.Name != t.Profile {
			continue
		}
		if t.Attachments.Checkout != "" && !p.Checkouts {
			return "", "the selected profile has no git source with a dir", ""
		}
		if !d.headroom(t, p.Account, p.Budget) {
			return "", "held: the selected profile has no budget headroom", ""
		}
		return p.Name, "", ""
	}
	return "", "the selected profile is unavailable", ""
}

// carriesSecret reports whether an agent carrying tags may resolve t's
// attached secret: it carries one of the tags the secret lists (ADR-0107
// point 3, ADR-0044 point 2). A secret that lists none reaches no agent.
func (d *Dispatcher) carriesSecret(tags []string, t Task) bool {
	if t.Attachments.Secret == "" {
		return true
	}
	return slices.ContainsFunc(d.secretTags(t), func(tag string) bool { return slices.Contains(tags, tag) })
}

// secretTags are the tags of t's attached secret, one of which an agent must
// carry to be given it; nil for no secret, or one that lists none.
func (d *Dispatcher) secretTags(t Task) []string {
	sec := t.Attachments.Secret
	if sec == "" || d.Svc.SecretTags == nil {
		return nil
	}
	return d.Svc.SecretTags(sec)
}

// unreached returns an attached proxied tool of t that an agent carrying tags
// would not reach, or "".
func (d *Dispatcher) unreached(tags []string, t Task) string {
	if d.Tools == nil {
		return ""
	}
	for _, tool := range t.Attachments.Tools {
		if d.Tools.Proxied(tool) && !d.Tools.Carried(tags, tool) {
			return tool
		}
	}
	return ""
}

// begin marks id as having work in flight; it reports false if some already is.
func (d *Dispatcher) begin(set map[string]bool, id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if set[id] {
		return false
	}
	set[id] = true
	return true
}

func (d *Dispatcher) end(set map[string]bool, id string) {
	d.mu.Lock()
	delete(set, id)
	d.mu.Unlock()
}

// inFlightSet is a copy of set as it stands.
func (d *Dispatcher) inFlightSet(set map[string]bool) map[string]bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return maps.Clone(set)
}

func (d *Dispatcher) inFlight(set map[string]bool, id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return set[id]
}

// EgressRun includes a pending launch only while its task is still
// available and the owner still holds the tags. Tool calls use RunOf.
func (d *Dispatcher) EgressRun(name string, tags []string) bool {
	d.mu.Lock()
	job, pending := d.launches[name]
	d.mu.Unlock()
	if pending {
		t, folder, err := d.Svc.Store.Get(job.ID)
		if err == nil && folder == FolderOpen && t.Status == Open && t.Assignee == "" && !t.Released &&
			!t.AwaitsAcceptance && t.Owner == job.Owner && slices.Equal(t.Tags, job.Tags) {
			t.Assignee = name
			_, missing := d.unheldOneOff(t, tags)
			return !missing
		}
	}
	_, active := d.Svc.RunOf(name)
	return active
}

// spawnFor starts a one-off agent from profile for the task and assigns the task
// to it. A spawn takes as long as the agent takes to be ready, and as long as
// the gate takes to answer, so it runs beside the pass, never in it.
func (d *Dispatcher) spawnFor(ctx context.Context, job Task, profile string, owner access.Subject, budgetNote string, release func()) {
	id := job.ID
	// A refused start (a resource held) must not wake the loop: it would retry
	// at once, and spin for as long as the resource stays held. The task is
	// retried on the next tick or on any other kick (#864).
	refused := false
	defer func() {
		d.end(d.spawning, id)
		if !refused {
			d.Kick()
		}
	}()
	defer func() {
		if release != nil {
			release()
		}
	}()
	secret := job.Attachments.Secret
	var launching string
	starting := func(name string) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.launches == nil {
			d.launches = make(map[string]Task)
		}
		launching = name
		d.launches[name] = job
	}
	finish := func() {
		d.mu.Lock()
		delete(d.launches, launching)
		d.mu.Unlock()
	}
	worker, err := d.OneOffs.Spawn(ctx, owner, profile, secret, job.Attachments.Checkout, job.OutputChannel, job.Tags, starting)
	if err != nil {
		finish()
	}
	if err != nil && errors.Is(err, core.ErrUnavailable) {
		// Not a failure, not an attempt and no backoff: the task stays open and
		// is tried again on the next pass, in its place in line (#864).
		refused = true
		// Launch diagnostics include a new worker name on every pass.
		// Give wait only the stable conflict so it can recognize a repeat.
		holder := ""
		if held, ok := errors.AsType[*core.MountHeld](err); ok {
			err = held
			holder = held.Holder
		}
		d.noteWait(id, WaitOneOffUnavailable, fmt.Sprintf("a one-off from profile %s cannot start yet: %v", profile, err), holder, false)
		return
	}
	if err != nil {
		why := fmt.Sprintf("a one-off from profile %s could not be started: %v", profile, err)
		metrics.DispatchOutcomes.Inc(DispatchOneOffFailed)
		if n, failed := d.attemptFailed(ctx, id, "", why, nil); !failed {
			d.mu.Lock()
			d.spawnAt[id] = d.Svc.now().Add(retrySpawn)
			d.mu.Unlock()
			d.wait(id, WaitOneOffRetry, fmt.Sprintf("%s (attempt %d of %d)", why, n, d.MaxAttempts))
		}
		return
	}
	name := worker.Name
	d.mu.Lock()
	delete(d.spawnAt, id)
	delete(d.told, id)
	d.mu.Unlock()
	d.Svc.mu.Lock()
	t, _, err := d.Svc.Store.Get(id)
	if err != nil || t.Status != Open || t.Assignee != "" {
		d.Svc.mu.Unlock()
		finish()
		// The task went elsewhere, or away, while the agent started.
		d.kill(ctx, owner, name)
		return
	}
	t.Assignee, t.OneOff = name, true
	t.setStatus(Assigned)
	t.Transcript = worker.Transcript.Path
	t.add(LogEntry{At: d.Svc.now(), By: Pao, Kind: EntryStatus, Status: Assigned, Text: fmt.Sprintf("assigned to %s, a one-off from profile %s%s", name, profile, budgetNote)})
	// Startup can outlast the owner's grants. Persist a lost grant and
	// the assignee together so RunOf never exposes an unauthorized run.
	tag, missing := d.unheldOneOff(t, worker.Tags)
	if missing {
		d.Svc.markRunPaused(&t, lostOwnerTag(t, tag))
	}
	err = d.Svc.Store.Put(FolderOpen, t)
	d.Svc.mu.Unlock()
	finish()
	if err != nil {
		slog.Warn("dispatch: could not assign a task to its one-off", "task", id, "agent", name, "error", err)
		d.kill(ctx, owner, name)
		return
	}
	if missing {
		d.Svc.changed()
		d.tellPaused(ctx, t, tag)
		return
	}
	if err := d.Fleet.Deliver(ctx, name, t.Owner, d.brief(t, name)); err != nil {
		d.unassign(id, name, err)
		d.kill(ctx, owner, name)
		return
	}
	release = nil
	logBudgetNote(id, name, budgetNote)
	metrics.DispatchOutcomes.Inc(DispatchOneOff)
	d.pickedUp(ctx, t)
}

// profileBudget is the account profile's one-offs draw on, and their rule.
func (d *Dispatcher) profileBudget(profile string) (string, core.BudgetRule) {
	for _, r := range d.OneOffs.LaunchProfiles() {
		if r.Name == profile {
			return r.Account, r.Budget
		}
	}
	return "", core.BudgetRule{}
}

func (d *Dispatcher) injected(secret string) (string, []string, bool) {
	if secret == "" || d.Injected == nil {
		return "", nil, false
	}
	return d.Injected(secret)
}

// kill tears down a one-off that never took its task, logging a failure.
func (d *Dispatcher) kill(ctx context.Context, owner access.Subject, name string) {
	if _, err := d.OneOffs.Kill(ctx, owner, name, ""); err != nil {
		slog.Warn("dispatch: could not kill a one-off that took no task", "agent", name, "error", err)
	}
}

// remove kills the one-off agent of a task that is over or paused, harvesting
// first, and notes it in the task's log.
func (d *Dispatcher) remove(ctx context.Context, id string) {
	defer d.end(d.removing, id)
	t, _, err := d.Svc.Store.Get(id)
	if err != nil || !t.stopped() || !t.OneOff || t.Removed || t.Assignee == "" {
		return
	}
	owner, err := access.ParseSubject(t.Owner)
	if err != nil {
		return
	}
	// A run with a secret keeps no transcript: the backend's record holds the
	// value its tools returned (ADR-0037 point 3). Any other run's is kept with
	// its harvest, so what it did can be audited after it is gone.
	keep := ""
	if t.Attachments.Secret == "" {
		keep = t.Transcript
	}
	result, err := d.OneOffs.Kill(ctx, owner, t.Assignee, keep)
	if err != nil {
		d.mu.Lock()
		d.retryAt[id] = d.Svc.now().Add(retryRemoval)
		d.mu.Unlock()
		d.note(id, fmt.Sprintf("one-off %s could not be removed: %v", t.Assignee, err))
		return
	}
	action := "removed"
	if result.WorkdirReason != "" {
		action = "ended"
	}
	text := fmt.Sprintf("one-off %s %s; its outputs are in harvest %s", t.Assignee, action, result.Harvest)
	if result.WorkdirReason != "" {
		text += "; its workdir was kept because " + result.WorkdirReason
	}
	if result.Gone {
		text = fmt.Sprintf("one-off %s was already gone", t.Assignee)
	} else if keep != "" {
		if result.TranscriptErr != nil {
			text += fmt.Sprintf("; its transcript could NOT be kept for audit: %v", result.TranscriptErr)
		} else {
			text += "; its transcript is kept with it for audit"
		}
	}
	if t.Attachments.Secret != "" {
		// The backend's transcript of a run with a secret holds what its tools
		// returned, the value among them: it goes with the agent, after the
		// harvest (ADR-0037 point 3).
		if ferr := d.OneOffs.Forget(t.Assignee, t.Transcript); ferr != nil {
			text += fmt.Sprintf("; its transcript could NOT be removed: %v", ferr)
			if d.Warn != nil {
				d.Warn(fmt.Sprintf("task %s: the transcript of one-off %s, which ran with a secret, could not be removed: %v. The secret's value may still be in it.", id, t.Assignee, ferr))
			}
		} else {
			text += "; its transcript was removed"
		}
	}
	d.Svc.mu.Lock()
	defer d.Svc.mu.Unlock()
	t, folder, err := d.Svc.Store.Get(id)
	if err != nil {
		return
	}
	t.Removed = true
	t.add(LogEntry{At: d.Svc.now(), By: Pao, Kind: EntryLog, Text: text})
	if (t.Released || t.Status == Blocked) && !t.Status.Terminal() {
		// A released task is dispatched afresh once its one-off is gone, as if
		// never handed out (ADR-0072 point 4).
		t.Assignee, t.OneOff, t.Removed, t.Transcript, t.Released = "", false, false, "", false
		if t.Status == Open {
			t.add(LogEntry{At: d.Svc.now(), By: Pao, Kind: EntryLog, Text: "open to be dispatched afresh"})
		}
		defer d.Svc.changed()
	}
	if err := d.Svc.Store.Put(folder, t); err != nil {
		slog.Warn("dispatch: could not note a removed one-off", "task", id, "error", err)
	}
}

// watch notes in the task's log when its assignee goes quiet, once each time.
func (d *Dispatcher) watch(t Task) {
	if d.Liveness == nil {
		return
	}
	_, stalled := d.Liveness.Stalled(t.Assignee)
	text := fmt.Sprintf("assignee %s has gone quiet", t.Assignee)
	if !stalled {
		text = fmt.Sprintf("assignee %s is active again", t.Assignee)
	}
	last := ""
	for i := len(t.Log) - 1; i >= 0; i-- {
		if e := t.Log[i]; e.By == Pao && strings.HasPrefix(e.Text, "assignee ") {
			last = e.Text
			break
		}
	}
	// Only a change is noted, and "active again" only after "gone quiet".
	if text == last || (!stalled && last == "") {
		return
	}
	d.note(t.ID, text)
}

// note adds a pao log line to the task, whatever its status.
func (d *Dispatcher) note(id, text string) {
	d.Svc.mu.Lock()
	defer d.Svc.mu.Unlock()
	t, folder, err := d.Svc.Store.Get(id)
	if err != nil {
		return
	}
	if n := len(t.Log); n > 0 && t.Log[n-1].By == Pao && t.Log[n-1].Text == text {
		return
	}
	t.add(LogEntry{At: d.Svc.now(), By: Pao, Kind: EntryLog, Text: text})
	if err := d.Svc.Store.Put(folder, t); err != nil {
		slog.Warn("dispatch: could not note on a task", "task", id, "error", err)
	}
}

// assigneeGone releases a confirmed lost assignment. Only a task-owned
// one-off needs teardown and counts against the spawn attempt limit.
func (d *Dispatcher) assigneeGone(ctx context.Context, t Task) bool {
	if d.Gone == nil || !d.Gone(ctx, t.Assignee) {
		return false
	}
	if !t.OneOff {
		return d.releaseGone(ctx, t)
	}
	why := fmt.Sprintf("its one-off %s went away while it held the task", t.Assignee)
	n, failed := d.attemptFailed(ctx, t.ID, t.Assignee, why, nil)
	if n == 0 || failed {
		return n > 0
	}
	d.Svc.notify(ctx, t, Pao, core.NoticeTaskRetried, fmt.Sprintf("%s: %s; it is dispatched afresh (attempt %d of %d).", head(t), why, n, d.MaxAttempts))
	return true
}

// attemptFailed counts a failed try and releases assigned work for retry.
// A silence check is stale if the task changed while activity was checked.
func (d *Dispatcher) attemptFailed(ctx context.Context, id, agent, why string, snapshot *Task) (int, bool) {
	d.Svc.mu.Lock()
	t, _, err := d.Svc.Store.Get(id)
	// An interrupted turn may have committed edits. Recheck under the lock
	// in case the notice arrived while probing liveness.
	if err != nil || t.stopped() || t.Interrupted || t.Assignee != agent ||
		(snapshot != nil && (!t.Updated.Equal(snapshot.Updated) || t.Status != snapshot.Status)) {
		d.Svc.mu.Unlock()
		return 0, false
	}
	if agent != "" && !t.OneOff {
		t.Assignee = ""
	}
	t.Attempts++
	now := d.Svc.now()
	folder := FolderOpen
	failed := t.Attempts >= d.MaxAttempts
	switch {
	case failed:
		t.setStatus(Failed)
		folder = FolderArchive
		t.add(LogEntry{At: now, By: Pao, Kind: EntryStatus, Status: Failed, Text: fmt.Sprintf("%s; failed after %d attempts", why, t.Attempts)})
	case agent != "":
		// The one-off keeps the task until dispatch has removed it, as for
		// any release, so it is never handed out while it may still work.
		t.setStatus(Open)
		t.Released = t.OneOff
		t.add(LogEntry{At: now, By: Pao, Kind: EntryStatus, Status: Open, Text: fmt.Sprintf("%s; released to be dispatched afresh (attempt %d of %d)", why, t.Attempts, d.MaxAttempts)})
	}
	err = d.Svc.Store.Put(folder, t)
	d.Svc.mu.Unlock()
	if err != nil {
		slog.Warn("dispatch: could not record a failed attempt at a task", "task", id, "error", err)
		return 0, false
	}
	if failed {
		d.Svc.notify(ctx, t, Pao, core.NoticeTaskFailed, fmt.Sprintf("%s: failed: %s, and pao gave up after %d attempts.", head(t), why, t.Attempts))
		d.Svc.changed()
	}
	return t.Attempts, failed
}
