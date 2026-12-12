package task

import (
	"context"
	"fmt"
	"log/slog"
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
	// Spawn starts an agent from recipe and returns its name, and where its
	// backend keeps its transcript, once it is ready. A secret, when named, is
	// materialized for that agent's run alone; a checkout is the ref its
	// working directory checks out.
	// The agent carries the recipe's tags and tags (ADR-0068 point 6).
	Spawn(ctx context.Context, owner access.Subject, recipe, secret, checkout string, tags []string) (name, transcript string, err error)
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

// retryRemoval is how long after a failed kill it is tried again, and
// retrySpawn after a failed spawn, so a refused one is not asked about on
// every pass.
const (
	retryRemoval = 5 * time.Minute
	retrySpawn   = 5 * time.Minute
)

// pickRecipe chooses the recipe to start a one-off from for t, or says why
// there is none (ADR-0068 point 6): why for the task's log, which its owner
// reads, and detail for the operator alone, since which recipes exist is not
// an agent's to learn. Any recipe may start one: the one-off
// carries the recipe's tags and t's, so a recipe need not already carry t's.
// Only a recipe whose every such tag t's owner holds, and that reaches t's
// attached tools, is a candidate. Among those it prefers the one carrying the
// most of t's tags, so a selection tag on t picks the recipe that carries it,
// then the one carrying the fewest tags t does not ask for, then the first by
// name; the first of them with budget headroom is chosen.
func (d *Dispatcher) pickRecipe(t Task) (recipe, why, detail string) {
	owner, err := access.ParseSubject(t.Owner)
	if err != nil {
		return "", "its owner is not a subject", ""
	}
	holder := access.Holder{Auth: d.Svc.Auth, Carries: d.Svc.Carries}
	type fit struct {
		Recipe
		covered, extra int
	}
	var fits []fit
	var unheld []string
	var noTool string
	noGit := false
	for _, r := range d.OneOffs.Recipes() {
		if t.Attachments.Checkout != "" && !r.Checkouts {
			noGit = true
			continue
		}
		carried := oneOffTags(r.Tags, t.Tags)
		if tag, missing := holder.Unheld(owner, access.Spawn, carried); missing {
			unheld = append(unheld, fmt.Sprintf("%s (%s)", r.Name, tag))
			continue
		}
		if tool := d.unreached(carried, t); tool != "" {
			noTool = tool
			continue
		}
		f := fit{Recipe: r}
		for _, tag := range r.Tags {
			if slices.Contains(t.Tags, tag) {
				f.covered++
			} else {
				f.extra++
			}
		}
		fits = append(fits, f)
	}
	sort.Slice(fits, func(i, j int) bool {
		a, b := fits[i], fits[j]
		if a.covered != b.covered {
			return a.covered > b.covered
		}
		if a.extra != b.extra {
			return a.extra < b.extra
		}
		return a.Name < b.Name
	})
	for _, f := range fits {
		if d.Budget != nil && d.Budget.Headroom(f.Account, f.Budget) {
			return f.Name, "", ""
		}
	}
	switch {
	case len(fits) > 0:
		return "", "no recipe a one-off could start from has budget headroom", ""
	case noTool != "":
		return "", fmt.Sprintf("no recipe a one-off could start from carries a tag that reaches the attached tool %s", noTool), ""
	case len(unheld) > 0:
		return "", "its owner does not hold every tag of any recipe a one-off could start from", " (" + strings.Join(unheld, ", ") + ")"
	case noGit:
		return "", "it checks out " + t.Attachments.Checkout + ", and no recipe a one-off could start from can: none has a git source with a dir", ""
	}
	return "", "no recipe to start a one-off from", ""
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

// oneOffTags are the tags a one-off from a recipe carrying recipe carries for
// a task carrying task: the recipe's, then the task's it lacks.
func oneOffTags(recipe, task []string) []string {
	out := slices.Clone(recipe)
	for _, tag := range task {
		if !slices.Contains(out, tag) {
			out = append(out, tag)
		}
	}
	return out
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

func (d *Dispatcher) inFlight(set map[string]bool, id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return set[id]
}

// spawnFor starts a one-off agent from recipe for the task and assigns the task
// to it. A spawn takes as long as the agent takes to be ready, and as long as
// the gate takes to answer, so it runs beside the pass, never in it.
func (d *Dispatcher) spawnFor(ctx context.Context, id, recipe string, att Attachments, tags []string, owner access.Subject) {
	defer func() {
		d.end(d.spawning, id)
		d.Kick()
	}()
	secret := att.Secret
	name, transcript, err := d.OneOffs.Spawn(ctx, owner, recipe, secret, att.Checkout, tags)
	if err != nil {
		d.mu.Lock()
		d.spawnAt[id] = d.Svc.now().Add(retrySpawn)
		d.mu.Unlock()
		d.wait(id, fmt.Sprintf("a one-off from recipe %s could not be started: %v", recipe, err))
		return
	}
	d.mu.Lock()
	delete(d.spawnAt, id)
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
		t.Transcript = transcript
	}
	t.add(LogEntry{At: d.Svc.now(), By: Pao, Kind: EntryStatus, Status: Assigned, Text: fmt.Sprintf("assigned to %s, a one-off from recipe %s", name, recipe)})
	err = d.Svc.Store.Put(FolderOpen, t)
	d.Svc.mu.Unlock()
	if err != nil {
		slog.Warn("dispatch: could not assign a task to its one-off", "task", id, "agent", name, "error", err)
		d.kill(ctx, owner, name)
		return
	}
	text := ""
	if env, hosts, ok := d.injected(secret); ok {
		text = BriefInjected(t, env, hosts)
	} else {
		path := ""
		if secret != "" && d.SecretPath != nil {
			if p, err := d.SecretPath(name, secret); err == nil {
				path = p
			}
		}
		text = BriefWith(t, path)
	}
	if err := d.Fleet.Deliver(ctx, name, t.Owner, text); err != nil {
		d.unassign(id, name, err)
		d.kill(ctx, owner, name)
		return
	}
	d.pickedUp(ctx, t)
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
