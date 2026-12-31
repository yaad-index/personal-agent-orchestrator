package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/notice"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

// DefaultSkillsEvery is how often the skills of the running agents are
// delivered again, so a change to a source reaches them (ADR-0070 point 6).
const DefaultSkillsEvery = time.Minute

// skillDeliverer delivers an agent's skills into its working directory
// (ADR-0070 point 4): the skills its tags carry, each from its user's own
// source or else the node's (point 2).
type skillDeliverer struct {
	// o gives the configuration in effect, read at each delivery.
	o          orchestrator
	ids        subjectLister
	unconfined bool
	direct     *sync.Map // agent name to []config.Mount
	// held are the folders mounted in a running agent, its session's memory
	// folder, and whether it is confined here with any (ADR-0121 point 5).
	held func(agent string) ([]config.Mount, string, bool)
}

// resolution is what an agent's skills resolve to: each skill it gets, from
// which source, and the names in none. problem is set, and the rest empty,
// when they could not be looked up.
type resolution struct {
	ds      []skills.Delivery
	user    map[string]bool
	missing []string
	problem string
}

// resolve looks p's skills up: the skills its tags carry, each in its user's
// own source and else the node's (point 2).
func (d skillDeliverer) resolve(p core.Profile) resolution {
	o := d.o()
	names := o.SkillsOf(p.Tags)
	if len(names) == 0 {
		return resolution{}
	}
	src, err := userSkills(d.ids, p.User)
	if err != nil {
		return resolution{problem: fmt.Sprintf("agent %q: its skills were left as they were: %v", p.Name, err)}
	}
	var layers []skills.Index
	var own skills.Index
	for i, dir := range []string{src, o.Skills} {
		if dir == "" {
			continue
		}
		x, err := skills.Load(dir)
		if err != nil {
			// which layer any name is in is unknown while an index does
			// not read, so nothing is changed (point 7)
			return resolution{problem: fmt.Sprintf("agent %q: its skills were left as they were, since a source it looks in does not read: %v", p.Name, err)}
		}
		if i == 0 {
			own = x
		}
		layers = append(layers, x)
	}
	ds, missing := skills.Resolve(names, layers...)
	user := map[string]bool{}
	for _, dl := range ds {
		if _, ok := own.Get(dl.Skill.Name); ok {
			user[dl.Skill.Name] = true
		}
	}
	return resolution{ds: ds, user: user, missing: missing}
}

func (d skillDeliverer) mounts(p core.Profile) []config.Mount {
	ms, _ := bundleMounts(d.o(), p, d.resolve(p))
	return ms
}

// Keep tag mounts in place during the transition from separately mounted folders.
func bundleMounts(o config.Orchestrator, p core.Profile, r resolution) ([]config.Mount, []string) {
	ms := o.Mounts(p.Tags)
	var warnings []string
	for _, dl := range r.ds {
		if dl.Folder == "" {
			continue
		}
		name := dl.Skill.Name
		if slices.ContainsFunc(ms, func(m config.Mount) bool {
			return m.At == name || strings.HasPrefix(m.At, name+string(filepath.Separator))
		}) {
			warnings = append(warnings, fmt.Sprintf("agent %q: keeping the tag mount at %s/ instead of mounting the skill folder", p.Name, name))
			continue
		}
		m := config.Mount{SkillFolder: true, Folder: dl.Folder, At: name}
		for _, tag := range p.Tags {
			if slices.Contains(o.Tags[tag].Skills, name) {
				m.Tags = append(m.Tags, tag)
			}
		}
		slices.Sort(m.Tags)
		ms = append(ms, m)
	}
	return ms, warnings
}

// prepare renders the same bytes for delivery and for the pending comparison.
// A running sandbox keeps its launch mounts across tag and source edits.
func (d skillDeliverer) prepare(p core.Profile, r resolution, running bool) ([]skills.Delivery, []string, error) {
	ms, problems := bundleMounts(d.o(), p, r)
	if d.unconfined && d.direct != nil {
		// There is no bind ledger outside confinement. Keep the start paths
		// until restart so an index edit cannot redirect a running skill.
		if running {
			held, _ := d.direct.Load(p.Name)
			ms, _ = held.([]config.Mount)
		} else {
			d.direct.Store(p.Name, ms)
		}
	} else if running && d.held != nil && !d.unconfined {
		ms, _, _ = d.held(p.Name)
	}
	paths := config.MountPaths(ms, p.Workdir, d.unconfined)
	var ready []skills.Delivery
	for _, dl := range r.ds {
		if paths[dl.Skill.Name] == "" || d.unconfined {
			dl.Folder = ""
		}
		b, err := dl.Read()
		if err != nil {
			return nil, problems, fmt.Errorf("skill %q: %w", dl.Skill.Name, err)
		}
		text, err := config.ExpandMounts(string(b), paths, nil)
		if err != nil {
			problems = append(problems, fmt.Sprintf("agent %q: skill %q was not delivered: %v", p.Name, dl.Skill.Name, err))
			continue
		}
		dl.Content = []byte(text)
		ready = append(ready, dl)
	}
	return ready, problems, nil
}

// deliver delivers p's skills. sums identify what it delivered, by name; nil
// when nothing was changed, because the skills could not be looked up. The
// problems are what the operator should hear of, each about p.
func (d skillDeliverer) deliver(p core.Profile, running bool) (sums, text map[string]string, problems []string) {
	if p.Instructions == "" || p.Workdir == "" {
		// nowhere to list skills; such an agent carrying any was refused
		// when it was loaded
		return nil, nil, nil
	}
	if err := d.listMounts(p, running); err != nil {
		problems = append(problems, fmt.Sprintf("agent %q: its mounted folders are not listed in %s: %v", p.Name, p.Instructions, err))
	}
	r := d.resolve(p)
	if r.problem != "" {
		return nil, nil, append(problems, r.problem)
	}
	if len(r.missing) > 0 {
		problems = append(problems, fmt.Sprintf("agent %q: its tags carry skills in no source it looks in, so they were not delivered: %s", p.Name, strings.Join(r.missing, ", ")))
	}
	ds, warnings, err := d.prepare(p, r, running)
	problems = append(problems, warnings...)
	if err != nil {
		return nil, nil, append(problems, fmt.Sprintf("agent %q: %v", p.Name, err))
	}
	res, err := skills.Deliver(p.Workdir, p.Instructions, ds)
	if err != nil {
		return nil, nil, append(problems, fmt.Sprintf("agent %q: its skills could not be delivered: %v", p.Name, err))
	}
	text = map[string]string{}
	for _, dl := range ds {
		text[dl.Skill.Name] = string(dl.Content)
	}
	if res.Block != nil {
		problems = append(problems, fmt.Sprintf("agent %q: its skills were copied to %s, but %s was left as it was, so they are not listed there: %v", p.Name, skills.Dir, p.Instructions, res.Block))
	}
	if res.Changed {
		slog.Info("skills delivered", "agent", p.Name, "skills", len(ds))
	}
	return res.Sums, text, problems
}

// listMounts lists p's mounted folders, and its memory folder, in the mounts
// block of its instructions file, each relative to its working directory.
// At its start they are what its tags mount, as it starts only confined with
// them; while it runs, what is mounted in it, so a folder a tag it gained
// names waits for its next start here too.
func (d skillDeliverer) listMounts(p core.Profile, running bool) error {
	o := d.o()
	ms := o.Mounts(p.Tags)
	if d.unconfined {
		ms = nil
	}
	// Tags naming more than one memory folder do not start.
	memory, _ := o.MemoryFolder(p.Tags)
	if running && d.held != nil {
		ms, memory, _ = d.held(p.Name)
	}
	entries := make([]skills.MountEntry, 0, len(ms))
	for _, m := range ms {
		entries = append(entries, skills.MountEntry{Path: filepath.ToSlash(m.At), Write: m.Write, Concurrent: m.Concurrent})
	}
	wrote, err := skills.WriteMounts(p.Workdir, p.Instructions, skills.MountsBlock(entries, filepath.ToSlash(memory)))
	if wrote {
		slog.Info("mounts listed", "agent", p.Name, "mounts", len(ms))
	}
	return err
}

// skillRefresher keeps each agent's delivered skills current (ADR-0070 points
// 6 and 7): at its start, after a change to its tags, and at an interval for
// a change to a source. A running agent whose skills changed is sent one
// notice. A problem is told to the operator once, until it changes, and is
// a notice in the management UI while it holds.
type skillRefresher struct {
	d   skillDeliverer
	reg *registry.Registry
	// tell tells the operator.
	tell func(ctx context.Context, text string)
	// notice sends a running agent pao's labelled notice.
	notice func(ctx context.Context, agent, text string) error
	every  time.Duration
	// notices holds each agent's skill problems while they hold.
	notices *notice.Store

	mu   sync.Mutex
	text map[string]map[string]string
	last map[string]map[string]string
	told map[string]string
}

func newSkillRefresher(d skillDeliverer, reg *registry.Registry, every time.Duration, tell func(context.Context, string), notice func(context.Context, string, string) error) *skillRefresher {
	if d.unconfined {
		d.direct = &sync.Map{}
	}
	return &skillRefresher{d: d, reg: reg, tell: tell, notice: notice, every: every, text: map[string]map[string]string{}, last: map[string]map[string]string{}, told: map[string]string{}}
}

// atStart delivers p's skills as it starts. Its session reads them fresh, so
// it is sent no notice.
func (r *skillRefresher) atStart(ctx context.Context, p core.Profile) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.apply(ctx, p, false)
}

// refresh delivers the skills of the agent named, when it runs here. It looks
// the agent up under the lock forget takes, and an agent is marked stopped
// before it is forgotten, so a refresh never keeps state for an agent just
// forgotten.
func (r *skillRefresher) refresh(ctx context.Context, name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, state, ok := r.reg.Lookup(name)
	if !ok || state != core.Running {
		return
	}
	r.apply(ctx, p, true)
}

// forget drops what is kept of the agent named: the skills last delivered to
// it and the problems told of them. Its next start delivers afresh, and tells
// a problem that is still there again.
func (r *skillRefresher) forget(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.d.direct != nil {
		r.d.direct.Delete(name)
	}
	delete(r.text, name)
	delete(r.last, name)
	delete(r.told, name)
	r.notices.Clear(noticeAgentSkills + name)
}

// run refreshes every running agent at each interval, until ctx ends.
func (r *skillRefresher) run(ctx context.Context) {
	t := time.NewTicker(r.every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for _, a := range r.reg.All() {
			r.refresh(ctx, a.Profile.Name)
		}
	}
}

func (r *skillRefresher) apply(ctx context.Context, p core.Profile, running bool) {
	sums, text, problems := r.d.deliver(p, running)
	said := strings.Join(problems, "\n")
	if said != r.told[p.Name] {
		if said != "" {
			r.tell(ctx, said)
		}
		r.told[p.Name] = said
	}
	r.notices.Set(noticeAgentSkills+p.Name, said)
	if sums == nil && len(problems) > 0 {
		// nothing was changed, so what was delivered stands
		return
	}
	before, seen := r.last[p.Name]
	r.text[p.Name] = text
	r.last[p.Name] = sums
	if !running || !seen {
		return
	}
	if text := skillChanges(before, sums, p.Instructions); text != "" {
		if err := r.notice(ctx, p.Name, text); err != nil {
			slog.Warn("could not tell an agent its skills changed", "agent", p.Name, "error", err)
		}
	}
}

// skillChanges says what changed between two deliveries, "" for nothing.
func skillChanges(before, after map[string]string, instructions string) string {
	var added, removed, updated []string
	for _, n := range slices.Sorted(maps.Keys(after)) {
		switch b, ok := before[n]; {
		case !ok:
			added = append(added, n)
		case b != after[n]:
			updated = append(updated, n)
		}
	}
	for _, n := range slices.Sorted(maps.Keys(before)) {
		if _, ok := after[n]; !ok {
			removed = append(removed, n)
		}
	}
	var parts []string
	for _, c := range []struct {
		what  string
		names []string
	}{{"added", added}, {"updated", updated}, {"removed", removed}} {
		if len(c.names) > 0 {
			parts = append(parts, c.what+": "+strings.Join(c.names, ", "))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("Your skills changed (%s). The list in %s is current; read a skill's file again before you use it.", strings.Join(parts, "; "), instructions)
}

// state is what was last delivered to the agent named, as delivery's sums
// by name, and what the operator was last told of its skills; delivered is
// nil when nothing was delivered to it since pao started or it stopped.
func (r *skillRefresher) state(name string) (delivered, text map[string]string, told string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if sums, ok := r.last[name]; ok {
		delivered = maps.Clone(sums)
		if delivered == nil {
			delivered = map[string]string{}
		}
	}
	return delivered, r.text[name], r.told[name]
}
