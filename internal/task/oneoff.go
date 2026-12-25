package task

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Recipe is a recipe a one-off agent could be spawned from for a task.
type Recipe struct {
	Name    string
	Tags    []string
	Account string
	Budget  core.BudgetRule
	// Checkouts says it can check out a task's ref: its working directory is
	// a git clone into a directory of its own.
	Checkouts bool
}

// OneOffs spawns and kills the temporary agents pao starts for tasks
// (ADR-0036 point 1). Both act for the task's owner as requester, so the
// access matrix and the gate judge them as they would the owner's own spawn or
// kill (ADR-0006 points 2 and 3).
type OneOffs interface {
	Recipes() []Recipe
	// Spawn starts an agent from recipe and returns its resolved profile once
	// ready. The dispatcher needs the actual tags before assignment,
	// while the worker still confers none. A secret, when named, is
	// materialized for that agent's run alone; a checkout is the ref its
	// working directory checks out.
	// The agent carries the recipe's tags and tags (ADR-0068 point 6), which
	// the recipe already carries (ADR-0107).
	Spawn(ctx context.Context, owner access.Subject, recipe, secret, checkout string, tags []string) (core.Profile, error)
	// Kill tears agent down, harvesting first, and returns the harvest's id.
	// gone says there was no such agent to kill.
	Kill(ctx context.Context, owner access.Subject, agent string) (harvest string, gone bool, err error)
	// Forget removes a killed agent's transcript and confirms it is gone. A
	// transcript it cannot find, or cannot remove, is an error.
	Forget(agent, transcript string) error
}

// Liveness says whether an agent has gone quiet (ADR-0007 point 5).
type Liveness interface {
	Stalled(agent string) bool
}

// MaxAttempts is how many one-offs pao tries for a task before the task
// fails: each one that could not be started, a start that was not ready in
// time among them, and each that went away while it held the task, counts.
// Starts are retrySpawn apart, so a task whose one-off never comes up fails
// after about (MaxAttempts-1)*retrySpawn, and a trigger's next task goes on.
const MaxAttempts = 3

// retryRemoval is how long after a failed kill it is tried again, and
// retrySpawn after a failed spawn, so a refused one is not asked about on
// every pass.
const (
	retryRemoval = 5 * time.Minute
	retrySpawn   = 5 * time.Minute
)

// A task that cannot start only because what it needs is unavailable, a folder
// held read-write by another agent, waits and is tried again, never failed
// (#851): first after unavailableBase, then twice as long each time, up to
// unavailableCeiling, and with no end to the waiting.
const (
	unavailableBase    = 10 * time.Second
	unavailableCeiling = 5 * time.Minute
)

// unavailableWait is how long the n'th (from 1) retry of a task waits.
func unavailableWait(n int) time.Duration {
	w := unavailableBase
	for i := 1; i < n && w < unavailableCeiling; i++ {
		w *= 2
	}
	return min(w, unavailableCeiling)
}

// waitingRecipe is the recipe task id waits to start a one-off from because
// what it needs is held, or "" if it does not wait on that.
func (d *Dispatcher) waitingRecipe(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.unavailable[id] == 0 {
		return ""
	}
	return d.unavailableRecipe[id]
}

// forgetUnavailable drops the waiting state of tasks that are no longer open
// and unassigned, such as one cancelled while it waited.
func (d *Dispatcher) forgetUnavailable(open []Task) {
	live := make(map[string]bool, len(open))
	for _, t := range open {
		live[t.ID] = true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for id := range d.unavailable {
		if !live[id] {
			delete(d.unavailable, id)
			delete(d.unavailableRecipe, id)
		}
	}
}

// pickRecipe chooses the recipe to start a one-off from for t, or says why
// there is none (ADR-0107, amending ADR-0068 point 6): why for the task's log,
// which its owner reads, and detail for the operator alone, since which
// recipes exist is not an agent's to learn. A recipe is a candidate only if it
// already carries every one of t's tags, since its instructions and working
// directory are what the one-off does, and adding t's tags does not change
// them. A candidate must also be one whose every tag t's owner holds, that
// reaches t's attached tools, and that carries one of the tags of t's attached
// secret, if the secret lists any. Candidates are ranked by the fewest tags t
// does not ask for, then by name; the first with budget headroom is chosen.
func (d *Dispatcher) pickRecipe(t Task) (recipe, why, detail string) {
	owner, err := access.ParseSubject(t.Owner)
	if err != nil {
		return "", "its owner is not a subject", ""
	}
	holder := access.Holder{Auth: d.Svc.Auth, Carries: d.Svc.Carries}
	type fit struct {
		Recipe
		extra int
	}
	var fits []fit
	var unheld []string
	var noTool, noSecret string
	matched, noGit := false, false
	for _, r := range d.OneOffs.Recipes() {
		if !carries(r.Tags, t.Tags) {
			continue
		}
		matched = true
		if t.Attachments.Checkout != "" && !r.Checkouts {
			noGit = true
			continue
		}
		if tag, missing := holder.Unheld(owner, access.Spawn, r.Tags); missing {
			unheld = append(unheld, fmt.Sprintf("%s (%s)", r.Name, tag))
			continue
		}
		if tool := d.unreached(r.Tags, t); tool != "" {
			noTool = tool
			continue
		}
		if !d.carriesSecret(r.Tags, t) {
			noSecret = t.Attachments.Secret
			continue
		}
		f := fit{Recipe: r}
		for _, tag := range r.Tags {
			if !slices.Contains(t.Tags, tag) {
				f.extra++
			}
		}
		fits = append(fits, f)
	}
	sort.Slice(fits, func(i, j int) bool {
		a, b := fits[i], fits[j]
		if a.extra != b.extra {
			return a.extra < b.extra
		}
		return a.Name < b.Name
	})
	for _, f := range fits {
		if d.headroom(t, f.Account, f.Budget) {
			return f.Name, "", ""
		}
	}
	if len(fits) > 0 {
		return "", "a recipe that carries its tags has no budget headroom", ""
	}
	if !matched {
		if len(d.OneOffs.Recipes()) == 0 {
			return "", "no recipe to start a one-off from", ""
		}
		return "", "no recipe carries every one of its tags", ""
	}
	// Every recipe that carries its tags is excluded: each reason is named,
	// so the operator knows which to fix.
	var excluded []string
	if len(unheld) > 0 {
		excluded = append(excluded, "its owner does not hold every tag of any of them")
	}
	if noTool != "" {
		excluded = append(excluded, "none reaches the attached tool "+noTool)
	}
	if noSecret != "" {
		excluded = append(excluded, "none carries a tag of the attached secret "+noSecret)
	}
	if noGit {
		excluded = append(excluded, "none can check out "+t.Attachments.Checkout+": none has a git source with a dir")
	}
	if len(unheld) > 0 {
		detail = " (" + strings.Join(unheld, ", ") + ")"
	}
	return "", "every recipe that carries its tags is excluded: " + strings.Join(excluded, "; "), detail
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

// spawnFor starts a one-off agent from recipe for the task and assigns the task
// to it. A spawn takes as long as the agent takes to be ready, and as long as
// the gate takes to answer, so it runs beside the pass, never in it.
func (d *Dispatcher) spawnFor(ctx context.Context, id, recipe string, att Attachments, tags []string, owner access.Subject, budgetNote string) {
	defer func() {
		d.end(d.spawning, id)
		d.Kick()
	}()
	secret := att.Secret
	worker, err := d.OneOffs.Spawn(ctx, owner, recipe, secret, att.Checkout, tags)
	if err != nil && errors.Is(err, core.ErrUnavailable) {
		// Not a failure and not an attempt: the task waits, longer each time,
		// until what it needs is free.
		d.mu.Lock()
		d.unavailable[id]++
		n := d.unavailable[id]
		d.unavailableRecipe[id] = recipe
		d.spawnAt[id] = d.Svc.now().Add(unavailableWait(n))
		d.mu.Unlock()
		d.wait(id, fmt.Sprintf("a one-off from recipe %s cannot start yet: %v (retry %d, in %s)", recipe, err, n, unavailableWait(n)))
		return
	}
	if err != nil {
		// A genuine failure ends the wait on a held resource, so its own
		// retry does not hold up other tasks that want the recipe.
		d.mu.Lock()
		delete(d.unavailable, id)
		delete(d.unavailableRecipe, id)
		d.mu.Unlock()
		why := fmt.Sprintf("a one-off from recipe %s could not be started: %v", recipe, err)
		if n, failed := d.attemptFailed(ctx, id, "", why); !failed {
			d.mu.Lock()
			d.spawnAt[id] = d.Svc.now().Add(retrySpawn)
			d.mu.Unlock()
			d.wait(id, fmt.Sprintf("%s (attempt %d of %d)", why, n, MaxAttempts))
		}
		return
	}
	name := worker.Name
	d.mu.Lock()
	delete(d.spawnAt, id)
	delete(d.unavailable, id)
	delete(d.unavailableRecipe, id)
	delete(d.told, id)
	d.mu.Unlock()
	d.Svc.mu.Lock()
	t, _, err := d.Svc.Store.Get(id)
	if err != nil || t.Status != Open || t.Assignee != "" {
		d.Svc.mu.Unlock()
		// The task went elsewhere, or away, while the agent started.
		d.kill(ctx, owner, name)
		return
	}
	t.Assignee, t.Status, t.OneOff = name, Assigned, true
	if secret != "" {
		t.Transcript = worker.Transcript.Path
	}
	t.add(LogEntry{At: d.Svc.now(), By: Pao, Kind: EntryStatus, Status: Assigned, Text: fmt.Sprintf("assigned to %s, a one-off from recipe %s%s", name, recipe, budgetNote)})
	// Startup can outlast the owner's grants. Persist a lost grant and
	// the assignee together so RunOf never exposes an unauthorized run.
	tag, missing := d.unheldOneOff(t, worker.Tags)
	if missing {
		d.Svc.markRunPaused(&t, lostOwnerTag(t, tag))
	}
	err = d.Svc.Store.Put(FolderOpen, t)
	d.Svc.mu.Unlock()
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
	logBudgetNote(id, name, budgetNote)
	d.pickedUp(ctx, t)
}

// recipeBudget is the account recipe's one-offs draw on, and their rule.
func (d *Dispatcher) recipeBudget(recipe string) (string, core.BudgetRule) {
	for _, r := range d.OneOffs.Recipes() {
		if r.Name == recipe {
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
	if _, _, err := d.OneOffs.Kill(ctx, owner, name); err != nil {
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
	harvest, gone, err := d.OneOffs.Kill(ctx, owner, t.Assignee)
	if err != nil {
		d.mu.Lock()
		d.retryAt[id] = d.Svc.now().Add(retryRemoval)
		d.mu.Unlock()
		d.note(id, fmt.Sprintf("one-off %s could not be removed: %v", t.Assignee, err))
		return
	}
	text := fmt.Sprintf("one-off %s removed; its outputs are in harvest %s", t.Assignee, harvest)
	if gone {
		text = fmt.Sprintf("one-off %s was already gone", t.Assignee)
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
	if t.Released && !t.Status.Terminal() {
		// A released task is dispatched afresh once its one-off is gone, as if
		// never handed out (ADR-0072 point 4).
		t.Assignee, t.OneOff, t.Removed, t.Transcript, t.Released = "", false, false, "", false
		t.add(LogEntry{At: d.Svc.now(), By: Pao, Kind: EntryLog, Text: "open to be dispatched afresh"})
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
	stalled := d.Liveness.Stalled(t.Assignee)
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

// assigneeGone heals a task whose one-off went away while it held it: the
// task is released to be dispatched afresh, as a release takes it back
// (ADR-0072 point 4), or failed once it has used up its attempts. Either way
// dispatch then removes what is left of the one-off, and the task no longer
// holds its trigger's turn. It reports whether t was healed.
func (d *Dispatcher) assigneeGone(ctx context.Context, t Task) bool {
	if !t.OneOff || d.Gone == nil || !d.Gone(ctx, t.Assignee) {
		return false
	}
	why := fmt.Sprintf("its one-off %s went away while it held the task", t.Assignee)
	n, failed := d.attemptFailed(ctx, t.ID, t.Assignee, why)
	if n == 0 || failed {
		return n > 0
	}
	d.Svc.notify(ctx, t, Pao, fmt.Sprintf("%s: %s; it is dispatched afresh (attempt %d of %d).", head(t), why, n, MaxAttempts))
	return true
}

// attemptFailed counts a failed attempt at running task id. Once the task
// has used up MaxAttempts it fails, with why in its log, and its owner is
// told; until then a task whose one-off, gone, held it is released. It
// returns the attempts counted, 0 where the task was no longer the one-off's
// to heal, and whether the task failed.
func (d *Dispatcher) attemptFailed(ctx context.Context, id, gone, why string) (int, bool) {
	d.Svc.mu.Lock()
	t, _, err := d.Svc.Store.Get(id)
	if err != nil || t.stopped() || t.Assignee != gone {
		d.Svc.mu.Unlock()
		return 0, false
	}
	t.Attempts++
	now := d.Svc.now()
	folder := FolderOpen
	failed := t.Attempts >= MaxAttempts
	switch {
	case failed:
		t.Status = Failed
		folder = FolderArchive
		t.add(LogEntry{At: now, By: Pao, Kind: EntryStatus, Status: Failed, Text: fmt.Sprintf("%s; failed after %d attempts", why, t.Attempts)})
	case gone != "":
		// The one-off keeps the task until dispatch has removed it, as for
		// any release, so it is never handed out while it may still work.
		t.Status, t.Released = Open, true
		t.add(LogEntry{At: now, By: Pao, Kind: EntryStatus, Status: Open, Text: fmt.Sprintf("%s; released to be dispatched afresh (attempt %d of %d)", why, t.Attempts, MaxAttempts)})
	}
	err = d.Svc.Store.Put(folder, t)
	d.Svc.mu.Unlock()
	if err != nil {
		slog.Warn("dispatch: could not record a failed attempt at a task", "task", id, "error", err)
		return 0, false
	}
	if failed {
		d.Svc.notify(ctx, t, Pao, fmt.Sprintf("%s: failed: %s, and pao gave up after %d attempts.", head(t), why, t.Attempts))
		d.Svc.changed()
	}
	return t.Attempts, failed
}
