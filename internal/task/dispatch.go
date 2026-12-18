package task

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/runsecret"
)

// Candidate is an agent a task could be dispatched to.
type Candidate struct {
	Name    string
	Tags    []string
	Account string
	Budget  core.BudgetRule
	// Running says its session is up. A stopped configured agent is still a
	// candidate: delivering to it starts it, as routing does.
	Running bool
}

// Fleet is the node's agents as dispatch sees them.
type Fleet interface {
	// Candidates are the agents work may be dispatched to on this node. The
	// governor is never one: it runs no work.
	Candidates() []Candidate
	// Deliver hands text to the agent as a message from pao about a task of
	// owner's, as grants name the owner: what the agent says to it is for the
	// owner (ADR-0088).
	Deliver(ctx context.Context, agent, owner, text string) error
}

// Tools says which tool names are tools pao offers on behalf of an upstream
// server, and whether an agent's own access reaches one.
type Tools interface {
	Proxied(tool string) bool
	Reaches(agent, tool string) bool
	// Carried says whether one of tags carries the tool: what a one-off,
	// which carries its task's tags, reaches (ADR-0065 point 8).
	Carried(tags []string, tool string) bool
}

// Headroom answers whether an agent on account, judged by its rule, may be
// given work (ADR-0035).
type Headroom interface {
	Headroom(account string, rule core.BudgetRule) bool
}

// Dispatcher hands open tasks to agents (ADR-0036 point 3): an agent that
// carries every one of a task's tags, that the task's owner may send work to,
// that holds no other task, and whose account has headroom. With none, the
// task waits.
type Dispatcher struct {
	Svc    *Service
	Fleet  Fleet
	Budget Headroom
	// OneOffs, when set, spawns an agent for a task no existing agent can run,
	// and kills it when the task is over.
	OneOffs OneOffs
	// Liveness, when set, says whether an assignee has gone quiet.
	Liveness Liveness
	// Injected, when set, says whether a secret is put into a one-off's calls
	// by the egress proxy, with the variable holding its placeholder and the
	// hosts it is filled in for, so the brief says so instead of a file.
	Injected func(secret string) (env string, hosts []string, ok bool)
	// SecretPath, when set, says where a one-off's secret is put, so its brief
	// can name the file as well as the variable: an agent with no shell cannot
	// read a variable. The path is not the secret (ADR-0036 point 3).
	SecretPath func(agent, secret string) (string, error)
	// Warn, when set, tells the operator of something pao could not do that
	// leaves a risk behind, such as a transcript of a run with a secret it
	// could not remove.
	Warn func(text string)
	// Tools, when set, says which attached tools are pao's proxied tools and
	// who reaches them. An attachment grants nothing; such a tool only narrows
	// the agents a task can go to (ADR-0036 point 2).
	Tools Tools
	// Secrets, when set, puts a task's secret into the calls of an agent
	// already running, so a secret task may go to a running agent that
	// carries the secret's tag rather than only to a one-off (ADR-0109).
	// Without it, a secret task runs only on a one-off.
	Secrets Secrets

	kick chan struct{}

	mu       sync.Mutex
	spawning map[string]bool
	removing map[string]bool
	retryAt  map[string]time.Time
	// spawnAt is when a task whose one-off failed to start may be tried again.
	spawnAt map[string]time.Time
	// told are the tasks the operator was told no one-off can start for.
	told map[string]bool
	// attached are the tasks whose secret is put into a running agent's calls,
	// by id: the agent and the secret, taken off when the task is over.
	attached map[string]attachment
}

type attachment struct{ agent, secret string }

// Secrets puts a task's secret into the calls of a running agent for one run
// (ADR-0109, ADR-0049): the agent is given a placeholder, never the value.
type Secrets interface {
	// Ready reports whether secret can be put into agent's calls now.
	Ready(agent, secret string) bool
	// Attach puts secret into agent's calls and returns how the agent names
	// it in its requests, and the hosts it is filled in for.
	Attach(agent, secret string) (use string, hosts []string, err error)
	// Detach takes secret out of agent's calls. Taking out one that is not
	// in is not an error.
	Detach(agent, secret string) error
}

// Pao is the name pao's own log entries are made under.
const Pao = "pao"

// Kick asks for a dispatch pass soon, as after a task is created or finished.
func (d *Dispatcher) Kick() {
	if d.kick == nil {
		return
	}
	select {
	case d.kick <- struct{}{}:
	default:
	}
}

// Run dispatches every interval, and when kicked, until ctx ends.
func (d *Dispatcher) Run(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = 5 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		d.Pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-d.kick:
		}
	}
}

// NewDispatcher returns a dispatcher whose Kick wakes its Run.
func NewDispatcher(svc *Service, fleet Fleet, budget Headroom) *Dispatcher {
	return &Dispatcher{Svc: svc, Fleet: fleet, Budget: budget, kick: make(chan struct{}, 1),
		spawning: map[string]bool{}, removing: map[string]bool{}, retryAt: map[string]time.Time{}, spawnAt: map[string]time.Time{}, told: map[string]bool{}, attached: map[string]attachment{}}
}

// Pass dispatches the open tasks once, the oldest first.
func (d *Dispatcher) Pass(ctx context.Context) {
	all, err := d.Svc.Store.List()
	if err != nil {
		slog.Warn("dispatch: some task files could not be read", "error", err)
	}
	d.release(all)
	busy := map[string]bool{}
	var open []Task
	for _, e := range all {
		t := e.Task
		switch {
		case t.Assignee != "" && !t.stopped():
			busy[t.Assignee] = true
			d.watch(t)
			d.recheckOneOff(ctx, t)
		case t.Assignee != "" && t.OneOff && !t.Removed:
			d.startRemoval(ctx, t.ID)
		case e.Folder == FolderOpen && t.Status == Open && t.Assignee == "":
			open = append(open, t)
		}
	}
	sort.Slice(open, func(i, j int) bool {
		if !open[i].Created.Equal(open[j].Created) {
			return open[i].Created.Before(open[j].Created)
		}
		return open[i].ID < open[j].ID
	})
	candidates := d.Fleet.Candidates()
	for _, t := range open {
		if ctx.Err() != nil {
			return
		}
		if d.inFlight(d.spawning, t.ID) {
			continue
		}
		// A task is no stronger than its owner now: one whose owner lost a tag
		// it carries is paused and shown, never run with it nor left waiting
		// (ADR-0060 points 3 and 4).
		if tag, missing := d.Svc.Unauthorized(t); missing {
			d.pause(ctx, t, tag)
			continue
		}
		agent, why := d.pick(t, candidates, busy)
		if agent == "" && d.OneOffs != nil {
			recipe, rwhy, detail := d.pickRecipe(t)
			if recipe != "" && d.spawnHeld(t.ID) {
				// Its last one-off failed to start: it waits out the retry,
				// so a refused spawn is not asked about on every pass.
				continue
			}
			if recipe != "" {
				if owner, err := access.ParseSubject(t.Owner); err == nil && d.begin(d.spawning, t.ID) {
					go d.spawnFor(ctx, t.ID, recipe, t.Attachments, t.Tags, owner)
				}
				continue
			}
			why += "; " + rwhy
			d.noOneOff(t, rwhy+detail)
		}
		if agent == "" {
			d.wait(t.ID, why)
			continue
		}
		if d.assign(ctx, t.ID, agent) {
			busy[agent] = true
			d.end(d.told, t.ID)
		}
	}
}

// recheckOneOff pauses the run of t's one-off once its owner no longer holds
// a tag the one-off carries, its recipe's as well as its task's, read afresh
// at each pass (ADR-0068 point 6, ADR-0060 point 3). The one-off confers every
// tag it carries while it works, so each stays bounded by its owner for the
// whole run, not only at its launch. The run is paused, and the one-off
// removed, as a run whose owner lost a tag is (ADR-0062 point 4).
func (d *Dispatcher) recheckOneOff(ctx context.Context, t Task) {
	if !t.OneOff || d.Svc.Carries == nil {
		return
	}
	owner, err := access.ParseSubject(t.Owner)
	if err != nil {
		return
	}
	carried := d.Svc.Carries(t.Assignee)
	if tag, missing := (access.Holder{Auth: d.Svc.Auth, Carries: d.Svc.Carries}).Unheld(owner, access.Spawn, carried); missing {
		d.PauseRun(ctx, t.ID, tag)
	}
}

// noOneOff tells the operator, once for t, that no one-off can be started for
// it, so a task no agent can take is not left waiting unseen (ADR-0068 point
// 6). Its log says why on every change of reason.
func (d *Dispatcher) noOneOff(t Task, why string) {
	if !d.begin(d.told, t.ID) {
		return
	}
	text := fmt.Sprintf("Task %s (%s) waits: no running agent can take it, and no one-off can be started for it: %s.", t.ID, t.Title, why)
	if d.Warn != nil {
		d.Warn(text)
		return
	}
	slog.Warn("task waits: no one-off can be started for it", "task", t.ID, "why", why)
}

// pause pauses t, whose owner no longer holds tag, and tells the operator and
// the owner.
func (d *Dispatcher) pause(ctx context.Context, t Task, tag string) {
	_, paused, err := d.Svc.Pause(t.ID, tag)
	if err != nil {
		slog.Warn("dispatch: could not pause a task its owner may no longer run", "task", t.ID, "error", err)
		return
	}
	if paused {
		d.tellPaused(ctx, t, tag)
	}
}

// PauseRun pauses the run of task id, which a one-off is working, its owner
// no longer holding tag (ADR-0062 point 4): the one-off is removed on the next
// pass and the operator and the owner are told as for any pause.
func (d *Dispatcher) PauseRun(ctx context.Context, id, tag string) {
	t, paused, err := d.Svc.PauseRun(id, tag)
	if err != nil {
		slog.Warn("dispatch: could not pause a run its owner may no longer authorize", "task", id, "error", err)
		return
	}
	if paused {
		d.tellPaused(ctx, t, tag)
	}
}

// PauseRunsOn pauses the tasks agent is working that carry a tag it no
// longer carries, and tells the operator, each task's owner, and a configured
// agent to stop (ADR-0068 point 7). A one-off is removed on the next pass.
func (d *Dispatcher) PauseRunsOn(ctx context.Context, agent string, lost []string) {
	runs, err := d.Svc.PauseRunsOn(agent, lost)
	if err != nil {
		slog.Warn("dispatch: could not pause the runs of an agent that lost a tag", "agent", agent, "error", err)
	}
	for _, r := range runs {
		t := r.Task
		warn := fmt.Sprintf("Task %s (%s) is paused: its agent %s no longer carries tag %q. Resume it (pao tasks resume %s) to dispatch it again, or cancel it.", t.ID, t.Title, agent, r.Tag, t.ID)
		d.Svc.notify(ctx, t, Pao, fmt.Sprintf("%s is paused: the agent working it, %s, no longer carries tag %q, which the task needs. Only the operator can resume it.", head(t), agent, r.Tag))
		if !t.OneOff && d.Svc.Tell != nil {
			if err := d.Svc.Tell(ctx, agent, t.Owner, fmt.Sprintf("Task %s (%s) is paused: you no longer carry tag %q. Stop working on it.", t.ID, t.Title, r.Tag)); err != nil {
				slog.Warn("dispatch: could not tell an agent to stop a paused task", "agent", agent, "task", t.ID, "error", err)
			}
		}
		if d.Warn != nil {
			d.Warn(warn)
		} else {
			slog.Warn("task paused: its agent no longer carries a tag it carries", "task", t.ID, "agent", agent, "tag", r.Tag)
		}
	}
}

// tellPaused tells the operator and the owner that t is paused.
func (d *Dispatcher) tellPaused(ctx context.Context, t Task, tag string) {
	// The operator holds every tag (ADR-0068 point 4), so the owner of a
	// paused task is never the operator.
	warn := fmt.Sprintf("Task %s (%s) is paused: its owner %s no longer holds tag %q. Grant the tag again and resume it (pao tasks resume %s), or cancel it.", t.ID, t.Title, t.Owner, tag, t.ID)
	d.Svc.notify(ctx, t, Pao, fmt.Sprintf("%s is paused: you no longer hold tag %q, which it carries. Only the operator can resume it.", head(t), tag))
	if d.Warn != nil {
		d.Warn(warn)
		return
	}
	slog.Warn("task paused: its owner no longer holds a tag it carries", "task", t.ID, "owner", t.Owner, "tag", tag)
}

// spawnHeld reports whether a task's last one-off failed to start too recently
// to try again.
func (d *Dispatcher) spawnHeld(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	at, ok := d.spawnAt[id]
	return ok && d.Svc.now().Before(at)
}

// startRemoval kills a finished task's one-off beside the pass, unless a kill
// is already under way or failed too recently.
func (d *Dispatcher) startRemoval(ctx context.Context, id string) {
	if d.OneOffs == nil {
		return
	}
	d.mu.Lock()
	if at, ok := d.retryAt[id]; ok && d.Svc.now().Before(at) {
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()
	if d.begin(d.removing, id) {
		go d.remove(ctx, id)
	}
}

// pick chooses the agent for t, or says why there is none.
func (d *Dispatcher) pick(t Task, candidates []Candidate, busy map[string]bool) (string, string) {
	owner, err := access.ParseSubject(t.Owner)
	if err != nil {
		return "", fmt.Sprintf("its owner %q is not a subject", t.Owner)
	}
	sec := t.Attachments.Secret
	if sec != "" && d.Secrets == nil {
		// Without a way to put the secret into a running agent's calls, a
		// task with a secret runs on a one-off started for it.
		return "", "it names a secret, so it runs only on an agent started for it"
	}
	if t.Attachments.Checkout != "" {
		// A running agent's working directory is not at the ref, so a task
		// that checks one out runs on a one-off made from it.
		return "", "it checks out " + t.Attachments.Checkout + ", so it runs only on an agent started for it"
	}
	var free, withHeadroom []Candidate
	carriers := 0
	for _, c := range candidates {
		if !carries(c.Tags, t.Tags) || !access.Allowed(d.Svc.Auth, owner, access.Route, access.AgentResource(c.Name, c.Tags)) || !d.reachesTools(c.Name, t) {
			continue
		}
		// A secret goes only to a running agent that carries one of its tags
		// and can be given it now (ADR-0109 point 1).
		if sec != "" && (!c.Running || !d.carriesSecret(c.Tags, t) || !d.Secrets.Ready(c.Name, sec)) {
			continue
		}
		carriers++
		if busy[c.Name] {
			continue
		}
		free = append(free, c)
		if d.Budget != nil && d.Budget.Headroom(c.Account, c.Budget) {
			withHeadroom = append(withHeadroom, c)
		}
	}
	switch {
	case carriers == 0 && sec != "":
		return "", fmt.Sprintf("no running agent its owner may reach, and that reaches its tools, carries every tag of %s and can be given its secret %s", strings.Join(t.Tags, ", "), sec)
	case carriers == 0:
		return "", fmt.Sprintf("no agent its owner may reach, and that reaches its tools, carries every tag of %s", strings.Join(t.Tags, ", "))
	case len(free) == 0:
		return "", "every agent that could run it holds another task"
	case len(withHeadroom) == 0:
		return "", "no agent that could run it has budget headroom"
	}
	sort.SliceStable(withHeadroom, func(i, j int) bool {
		if withHeadroom[i].Running != withHeadroom[j].Running {
			return withHeadroom[i].Running
		}
		return withHeadroom[i].Name < withHeadroom[j].Name
	})
	return withHeadroom[0].Name, ""
}

// reachesTools reports whether agent's own access reaches every attached tool
// that is one of pao's proxied tools.
func (d *Dispatcher) reachesTools(agent string, t Task) bool {
	if d.Tools == nil {
		return true
	}
	for _, tool := range t.Attachments.Tools {
		if d.Tools.Proxied(tool) && !d.Tools.Reaches(agent, tool) {
			return false
		}
	}
	return true
}

// carries reports whether have holds every tag in want.
func carries(have, want []string) bool {
	for _, w := range want {
		if !slices.Contains(have, w) {
			return false
		}
	}
	return true
}

// wait notes in the task's log why it waits, once for each new reason.
func (d *Dispatcher) wait(id, why string) {
	text := "waiting: " + why
	d.Svc.mu.Lock()
	defer d.Svc.mu.Unlock()
	t, folder, err := d.Svc.Store.Get(id)
	if err != nil || t.Status != Open || t.Assignee != "" {
		return
	}
	for i := len(t.Log) - 1; i >= 0; i-- {
		if e := t.Log[i]; e.By == Pao && strings.HasPrefix(e.Text, "waiting: ") {
			if e.Text == text {
				return
			}
			break
		}
	}
	t.add(LogEntry{At: d.Svc.now(), By: Pao, Kind: EntryLog, Text: text})
	if err := d.Svc.Store.Put(folder, t); err != nil {
		slog.Warn("dispatch: could not note why a task waits", "task", id, "error", err)
	}
}

// assign gives the task to agent and tells the agent. If the agent cannot be
// told, the assignment is taken back and the task is open again.
func (d *Dispatcher) assign(ctx context.Context, id, agent string) bool {
	d.Svc.mu.Lock()
	t, _, err := d.Svc.Store.Get(id)
	if err != nil || t.Status != Open || t.Assignee != "" {
		d.Svc.mu.Unlock()
		return false
	}
	t.Assignee, t.Status = agent, Assigned
	t.add(LogEntry{At: d.Svc.now(), By: Pao, Kind: EntryStatus, Status: Assigned, Text: "assigned to " + agent})
	err = d.Svc.Store.Put(FolderOpen, t)
	d.Svc.mu.Unlock()
	if err != nil {
		slog.Warn("dispatch: could not assign a task", "task", id, "agent", agent, "error", err)
		return false
	}
	text := Brief(t)
	if sec := t.Attachments.Secret; sec != "" {
		use, hosts, err := d.Secrets.Attach(agent, sec)
		if err != nil {
			slog.Warn("dispatch: could not give a running agent its task's secret", "task", id, "agent", agent, "error", err)
			d.unassign(id, agent, fmt.Errorf("its secret could not be put into its calls: %w", err))
			return false
		}
		d.mu.Lock()
		d.attached[id] = attachment{agent: agent, secret: sec}
		d.mu.Unlock()
		text = briefUsing(t, use, hosts)
	}
	if err := d.Fleet.Deliver(ctx, agent, t.Owner, text); err != nil {
		slog.Warn("dispatch: could not tell the agent of its task", "task", id, "agent", agent, "error", err)
		d.unassign(id, agent, err)
		d.detach(id)
		return false
	}
	d.pickedUp(ctx, t)
	return true
}

// release takes each attached secret out of its agent's calls once its task
// no longer runs on that agent: over, paused, taken back, or gone.
func (d *Dispatcher) release(all []Entry) {
	d.mu.Lock()
	if len(d.attached) == 0 {
		d.mu.Unlock()
		return
	}
	held := map[string]attachment{}
	for id, a := range d.attached {
		held[id] = a
	}
	d.mu.Unlock()
	runs := map[string]bool{}
	for _, e := range all {
		if a, ok := held[e.Task.ID]; ok && !e.Task.stopped() && e.Task.Status != Open && e.Task.Assignee == a.agent {
			runs[e.Task.ID] = true
		}
	}
	for id := range held {
		if !runs[id] {
			d.detach(id)
		}
	}
}

// detach takes the secret of task id out of the running agent's calls it was
// put into, if any: once the task is over, paused, or taken back.
func (d *Dispatcher) detach(id string) {
	d.mu.Lock()
	a, ok := d.attached[id]
	delete(d.attached, id)
	d.mu.Unlock()
	if !ok {
		return
	}
	if err := d.Secrets.Detach(a.agent, a.secret); err != nil {
		slog.Warn("dispatch: could not take a task's secret out of its agent's calls", "task", id, "agent", a.agent, "error", err)
		if d.Warn != nil {
			d.Warn(fmt.Sprintf("task %s: secret %s could not be taken out of agent %s's calls: %v. The agent may still use it until it is restarted.", id, a.secret, a.agent, err))
		}
	}
}

// pickedUp tells the task's owner it was handed to its agent: once, when the
// agent has been told of it, so a handoff that fails and is taken back tells
// no one (ADR-0061 point 4). An owner handed its own task is told by the
// brief, not again.
func (d *Dispatcher) pickedUp(ctx context.Context, t Task) {
	if t.Owner == access.Agent(t.Assignee).String() {
		return
	}
	d.Svc.notify(ctx, t, Pao, fmt.Sprintf("%s: picked up by agent %s.", head(t), t.Assignee))
}

// unassign takes a task back from agent, if it is still assigned to it and the
// agent has reported nothing since.
func (d *Dispatcher) unassign(id, agent string, why error) {
	d.Svc.mu.Lock()
	defer d.Svc.mu.Unlock()
	t, _, err := d.Svc.Store.Get(id)
	if err != nil || t.Assignee != agent || t.Status != Assigned {
		return
	}
	t.Assignee, t.Status = "", Open
	t.add(LogEntry{At: d.Svc.now(), By: Pao, Kind: EntryStatus, Status: Open, Text: fmt.Sprintf("%s could not be told of it: %v", agent, why)})
	if err := d.Svc.Store.Put(FolderOpen, t); err != nil {
		slog.Warn("dispatch: could not take a task back", "task", id, "error", err)
	}
}

// Brief is the message an agent is given its task in.
func Brief(t Task) string { return BriefWith(t, "") }

// BriefWith is Brief naming secretPath, the file the task's secret is in for
// this run, beside the variable that holds it.
func BriefWith(t Task, secretPath string) string {
	return brief(t, func(sec string) string {
		// The name and where to find it: a secret's value never crosses a
		// channel (ADR-0036 point 3).
		where := fmt.Sprintf("the file whose path is in $%s", runsecret.EnvName(sec))
		if secretPath != "" {
			where = fmt.Sprintf("the file %s (its path is also in $%s)", secretPath, runsecret.EnvName(sec))
		}
		return fmt.Sprintf("Secret: %s. Its value is in %s, for this run only. Read it with a file-reading tool. Never print, log, commit or copy the value anywhere.\n", sec, where)
	})
}

// BriefInjected is Brief for a task whose secret is put into the agent's calls
// by the egress proxy (ADR-0049): the agent is told the variable holding the
// placeholder and the hosts it is filled in for, and never sees the value.
func BriefInjected(t Task, env string, hosts []string) string {
	return briefUsing(t, "$"+env, hosts)
}

// briefUsing is Brief for a task whose secret the agent names in its requests
// as use: a variable holding the placeholder, or the placeholder itself.
func briefUsing(t Task, use string, hosts []string) string {
	return brief(t, func(sec string) string {
		return fmt.Sprintf("Secret: %s. Use %s as the credential in your requests to %s: it is a placeholder that pao replaces with the real value on the way out, and only for those hosts. You never see the value, and the placeholder works nowhere else.\n", sec, use, strings.Join(hosts, ", "))
	})
}

func brief(t Task, secretLine func(sec string) string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are assigned task %s: %s\n\n%s\n\nDone when: %s\n", t.ID, t.Title, t.Description, t.Done)
	if t.How != "" {
		fmt.Fprintf(&b, "How: %s\n", t.How)
	}
	if len(t.Attachments.Tools) > 0 {
		fmt.Fprintf(&b, "Tools: %s\n", strings.Join(t.Attachments.Tools, ", "))
	}
	if len(t.Attachments.Scripts) > 0 {
		fmt.Fprintf(&b, "Scripts: %s\n", strings.Join(t.Attachments.Scripts, ", "))
	}
	if sec := t.Attachments.Secret; sec != "" {
		b.WriteString(secretLine(sec))
	}
	if t.Parent != "" {
		fmt.Fprintf(&b, "Created from task: %s\n", t.Parent)
	}
	fmt.Fprintf(&b, "\nReport on it with the report_task tool, id %s: status running when you start, comments and log lines as you go, and done or failed when it is over. Done is your word that the definition of done is met.", t.ID)
	return b.String()
}
