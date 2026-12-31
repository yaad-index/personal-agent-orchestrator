package migrate

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// ErrBlocked is returned by an applied migration that found problems. Nothing
// was written.
var ErrBlocked = errors.New("migration blocked: resolve the problems and run it again")

// Options say what to migrate and how.
type Options struct {
	// Config is the orchestrator config of the node.
	Config string
	// LegacyDir is where the sources are; empty is where the node had them.
	LegacyDir string
	// Names gives a source's profile a name other than the source's.
	Names map[string]string
	// Assign chooses the profile of a trigger ("trigger/<name>") or a task
	// ("task/<id>") that matching by tags left with several or none.
	Assign map[string]string
	// Apply writes the migration. Without it the migration is only planned.
	Apply bool
	// Now is the clock; empty is time.Now.
	Now func() time.Time
}

// Conversion is what becomes of one source.
type Conversion struct {
	Source  string   `json:"source"`
	Profile string   `json:"profile"`
	File    string   `json:"file"`
	Tags    []string `json:"tags"`
	// Action is create (a new profile file), reuse (the profile of that name
	// already sets the same) or collision (it sets something else, and is left
	// alone).
	Action string `json:"action"`
}

// Rewrite is what becomes of a trigger or a task that named no profile.
type Rewrite struct {
	// Kind is trigger or task, ID its name or id.
	Kind string `json:"kind"`
	ID   string `json:"id"`
	// Profile is the profile it gets; empty where a choice is needed.
	Profile string `json:"profile,omitempty"`
	// Candidates are the profiles the sources that carried its tags became.
	Candidates []string `json:"candidates,omitempty"`
	// Extra are tags the source it was matched to carried, which it used to be
	// given implicitly and is not given now. Review them before granting.
	Extra []string `json:"extra,omitempty"`
}

// Report is the plan, or what was done.
type Report struct {
	Conversions []Conversion `json:"conversions"`
	Rewrites    []Rewrite    `json:"rewrites"`
	// Harvests counts the harvest manifests by what became of them.
	Harvests struct {
		Attributed   int `json:"attributed"`
		Unattributed int `json:"unattributed"`
	} `json:"harvests"`
	// Problems stop the migration. Notes do not.
	Problems []string `json:"problems,omitempty"`
	Notes    []string `json:"notes,omitempty"`
	// Backup is where the originals were kept, once applied.
	Backup  string `json:"backup,omitempty"`
	Applied bool   `json:"applied"`
}

type fileWrite struct {
	path string
	data []byte
}

type plan struct {
	opts   Options
	rep    *Report
	cfg    *config.Config
	recDir string
	// profile files to create
	creates []fileWrite
	// the trigger and task writes, which go through their stores
	triggers []trigger.Trigger
	tasks    []task.Entry
	manifest []fileWrite
	// bySource is the conversion map: source to its profile
	bySource map[string]string
	sources  map[string]source
	profiles map[string]bool
}

// Run plans the migration of the node whose config is opts.Config and, with
// opts.Apply and no problem found, carries it out.
func Run(opts Options) (*Report, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	cfg, recDir, err := config.Loader{}.LoadLegacy(opts.Config)
	if err != nil {
		return nil, err
	}
	if opts.LegacyDir != "" {
		recDir = opts.LegacyDir
	}
	p := &plan{opts: opts, rep: &Report{}, cfg: cfg, recDir: recDir, bySource: map[string]string{}, sources: map[string]source{}, profiles: map[string]bool{}}
	if err := p.convert(); err != nil {
		return p.rep, err
	}
	if err := p.rewriteTriggers(); err != nil {
		return p.rep, err
	}
	if err := p.rewriteTasks(); err != nil {
		return p.rep, err
	}
	if err := p.reindex(); err != nil {
		return p.rep, err
	}
	if len(p.rep.Problems) == 0 && opts.Apply {
		if err := p.apply(); err != nil {
			return p.rep, err
		}
	} else if len(p.rep.Problems) > 0 && opts.Apply {
		return p.rep, ErrBlocked
	}
	return p.rep, nil
}

func (p *plan) problem(format string, a ...any) {
	p.rep.Problems = append(p.rep.Problems, fmt.Sprintf(format, a...))
}
func (p *plan) note(format string, a ...any) {
	p.rep.Notes = append(p.rep.Notes, fmt.Sprintf(format, a...))
}

// convert plans the profile of each source: the conversion map.
func (p *plan) convert() error {
	profDir := p.cfg.Orchestrator.ProfilesDir
	files, err := sourceFiles(p.recDir)
	if err != nil {
		return err
	}
	// what profiles there are already
	existing, _ := filepath.Glob(filepath.Join(profDir, "*.yaml"))
	for _, f := range existing {
		p.profiles[strings.TrimSuffix(filepath.Base(f), ".yaml")] = true
	}
	claimed := map[string]string{} // profile name to the source that took it
	for _, f := range files {
		r, err := readSource(f)
		if err != nil {
			p.problem("%v", err)
			continue
		}
		p.sources[r.Name] = r
	}
	for _, name := range slices.Sorted(mapsKeys(p.opts.Names)) {
		if _, ok := p.sources[name]; !ok {
			p.problem("--name %s=%s: no source %q", name, p.opts.Names[name], name)
		}
	}
	for _, name := range slices.Sorted(mapsKeys(p.sources)) {
		r := p.sources[name]
		dest := cmp.Or(p.opts.Names[name], name)
		c := Conversion{Source: name, Profile: dest, File: filepath.Join(profDir, dest+".yaml"), Tags: slices.Clone(r.Tags), Action: "create"}
		prof := r.profile()
		data, settings, err := render(prof)
		if err != nil {
			p.problem("source %q: %v", name, err)
			continue
		}
		switch {
		case !validName(dest):
			p.problem("source %q: profile name %q must be lowercase letters, digits, '-' or '_'", name, dest)
			c.Action = "collision"
		case claimed[dest] != "":
			p.problem("source %q: profile %q is already the destination of source %q; two sources' histories are not merged, choose another with --name %s=<profile>", name, dest, claimed[dest], name)
			c.Action = "collision"
		case p.profiles[dest]:
			same, err := sameSettings(c.File, settings)
			switch {
			case err != nil:
				p.problem("source %q: read %s: %v", name, c.File, err)
				c.Action = "collision"
			case same:
				c.Action = "reuse"
				claimed[dest] = name
			default:
				p.problem("source %q: profile %q exists and sets something else, and is not overwritten; choose another name with --name %s=<profile>", name, dest, name)
				c.Action = "collision"
			}
		default:
			claimed[dest] = name
			p.creates = append(p.creates, fileWrite{c.File, data})
		}
		if c.Action != "collision" {
			p.bySource[name] = dest
			p.profiles[dest] = true
		}
		p.rep.Conversions = append(p.rep.Conversions, c)
	}
	p.checkNew()
	return nil
}

func validName(s string) bool {
	if s == "" || strings.HasPrefix(s, "-") || strings.HasPrefix(s, "_") {
		return false
	}
	for _, c := range s {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func mapsKeys[K comparable, V any](m map[K]V) func(func(K) bool) {
	return func(yield func(K) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// checkNew holds each profile to be created to the rules a profile in the
// profiles directory is held to, and to the node's accounts.
func (p *plan) checkNew() {
	if len(p.creates) == 0 {
		return
	}
	tmp, err := os.MkdirTemp("", "pao-migrate-")
	if err != nil {
		p.problem("check the new profiles: %v", err)
		return
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	accounts := map[string]bool{}
	for _, a := range p.cfg.Orchestrator.Accounts {
		accounts[a.Name] = true
	}
	for _, w := range p.creates {
		name := filepath.Base(w.path)
		f := filepath.Join(tmp, name)
		if err := os.WriteFile(f, w.data, 0o600); err != nil {
			p.problem("check %s: %v", name, err)
			continue
		}
		def, err := launch.Parse(f)
		if err != nil {
			p.problem("profile %s would not load: %v", strings.TrimSuffix(name, ".yaml"), err)
			continue
		}
		if a := def.Account; a != "" && !accounts[a] {
			p.problem("profile %s names account %q, which the node does not configure", def.Name, a)
		}
	}
}

// candidates are the profiles of the sources that carried every one of tags.
func (p *plan) candidates(tags []string) (profiles []string, extra map[string][]string) {
	extra = map[string][]string{}
	for _, name := range slices.Sorted(mapsKeys(p.sources)) {
		dest, ok := p.bySource[name]
		if !ok || !covers(p.sources[name].Tags, tags) {
			continue
		}
		if !slices.Contains(profiles, dest) {
			profiles = append(profiles, dest)
		}
		for _, t := range p.sources[name].Tags {
			if !slices.Contains(tags, t) && !slices.Contains(extra[dest], t) {
				extra[dest] = append(extra[dest], t)
			}
		}
	}
	sort.Strings(profiles)
	return profiles, extra
}

// choose gives the profile of an item with no profile of its own: the one
// profile its tags matched, or the operator's explicit choice.
func (p *plan) choose(kind, id string, tags []string, mustChoose bool) (Rewrite, bool) {
	key := kind + "/" + id
	cands, extra := p.candidates(tags)
	rw := Rewrite{Kind: kind, ID: id, Candidates: cands}
	if pick := p.opts.Assign[key]; pick != "" {
		if !p.profiles[pick] {
			p.problem("%s: --assign names profile %q, which does not exist", key, pick)
			return rw, false
		}
		rw.Profile = pick
	} else if len(cands) == 1 {
		rw.Profile = cands[0]
	} else {
		why := "no source carried its tags"
		if len(cands) > 1 {
			why = "several sources carried its tags: " + strings.Join(cands, ", ")
		}
		if mustChoose {
			p.problem("%s: %s; choose with --assign %s=<profile>", key, why, key)
		} else {
			p.note("%s: %s; choose a profile before activating it", key, why)
		}
		p.rep.Rewrites = append(p.rep.Rewrites, rw)
		return rw, false
	}
	rw.Extra = extra[rw.Profile]
	if len(rw.Extra) > 0 {
		p.note("%s: the source behind %s also gave it %s; it is not given now, add it after review", key, rw.Profile, strings.Join(rw.Extra, ", "))
	}
	p.rep.Rewrites = append(p.rep.Rewrites, rw)
	return rw, true
}

// checkTags rejects a tag the node's tags registry does not define, naming it,
// and the nearest tag it does.
func (p *plan) checkTags(key string, tags []string, strict bool) {
	for _, t := range tags {
		if _, ok := p.cfg.Orchestrator.Tags[t]; ok {
			continue
		}
		msg := fmt.Sprintf("%s: undefined tag %q in node configuration", key, t)
		if near := nearest(t, p.cfg.Orchestrator.Tags); near != "" {
			msg += fmt.Sprintf(" (did you mean %q?)", near)
		}
		if strict {
			p.problem("%s", msg)
		} else {
			p.note("%s", msg)
		}
	}
}

func nearest(t string, reg map[string]config.Bundle) string {
	best, bestD := "", 3
	for r := range reg {
		if d := distance(t, r); d < bestD || (d == bestD && r < best) {
			best, bestD = r, d
		}
	}
	return best
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// rewriteTriggers gives each trigger that makes a task the profile it names.
func (p *plan) rewriteTriggers() error {
	dir := filepath.Join(p.cfg.Orchestrator.StateDir, "triggers")
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	sort.Strings(files)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		var t trigger.Trigger
		if err := json.Unmarshal(b, &t); err != nil {
			p.problem("%s: %v", f, err)
			continue
		}
		key := "trigger/" + t.Name
		var legacy struct {
			Source string `json:"recipe"`
			Task   struct {
				Source string `json:"recipe"`
			} `json:"task"`
		}
		_ = json.Unmarshal(b, &legacy)
		origin, clash := legacy.Task.Source, legacy.Source
		if origin == "" {
			origin, clash = clash, ""
		}
		if clash != "" && clash != origin {
			p.problem("%s: names sources %q and %q; keep one of them before the cutover", key, origin, clash)
			continue
		}
		if t.Notify != "" && t.Task.Profile == "" && origin == "" {
			continue // a reminder runs no agent
		}
		if origin != "" {
			// an explicit origin is resolved through the conversion map, never
			// guessed from tags
			dest := p.bySource[origin]
			if dest == "" {
				p.problem("%s: names source %q, which is not converted; name a profile for it", key, origin)
				continue
			}
			if t.Task.Profile != "" && t.Task.Profile != dest {
				p.problem("%s: names source %q (profile %q) and profile %q", key, origin, dest, t.Task.Profile)
				continue
			}
			t.Task.Profile = dest
			if err := t.ValidateForMigration(); err != nil {
				p.problem("%s: would not be valid: %v", key, err)
				continue
			}
			p.checkTags(key, t.Task.Tags, true)
			p.rep.Rewrites = append(p.rep.Rewrites, Rewrite{Kind: "trigger", ID: t.Name, Profile: dest})
			p.triggers = append(p.triggers, t)
			continue
		}
		if t.Task.Profile != "" {
			p.checkProfile(key, t.Task.Profile)
			p.checkTags(key, t.Task.Tags, true)
			continue
		}
		rw, ok := p.choose("trigger", t.Name, t.Task.Tags, true)
		if !ok {
			continue
		}
		t.Task.Profile = rw.Profile
		if err := t.ValidateForMigration(); err != nil {
			p.problem("%s: would not be valid: %v", key, err)
			continue
		}
		p.checkTags(key, t.Task.Tags, true)
		p.triggers = append(p.triggers, t)
	}
	return nil
}

// checkProfile reports a profile an item names that does not exist, which is
// a source it still names when that is what the name is.
func (p *plan) checkProfile(key, name string) {
	if p.profiles[name] {
		return
	}
	if _, ok := p.sources[name]; ok {
		p.problem("%s: names source %q, not a profile; its profile is %q", key, name, cmp.Or(p.bySource[name], "(not converted)"))
		return
	}
	p.problem("%s: names profile %q, which does not exist", key, name)
}

// rewriteTasks gives each task still to run, and each task to copy from, the
// profile it names. A run in progress is left to finish first.
func (p *plan) rewriteTasks() error {
	store := &task.Store{Root: filepath.Join(p.cfg.Orchestrator.StateDir, "tasks")}
	entries, err := store.List()
	if err != nil {
		p.problem("read tasks: %v", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Task.ID < entries[j].Task.ID })
	for _, e := range entries {
		t := e.Task
		key := "task/" + t.ID
		if e.Folder == task.FolderArchive || t.Status.Terminal() {
			continue
		}
		if t.Status == task.Assigned || t.Status == task.Running {
			p.problem("%s: is %s; let active runs finish and harvest before the cutover", key, t.Status)
			continue
		}
		draft := t.Status == task.Draft
		if t.Profile != "" {
			p.checkProfile(key, t.Profile)
			p.checkTags(key, t.Tags, !draft)
			continue
		}
		rw, ok := p.choose("task", t.ID, t.Tags, !draft)
		if !ok {
			continue
		}
		p.checkTags(key, t.Tags, !draft)
		t.Profile = rw.Profile
		t.Log = append(t.Log, task.LogEntry{At: p.opts.Now().UTC(), By: "pao", Kind: task.EntryEdit, Field: task.FieldProfile, Text: rw.Profile})
		if err := t.ValidateForMigration(); err != nil {
			p.problem("%s: would not be valid: %v", key, err)
			continue
		}
		p.tasks = append(p.tasks, task.Entry{Task: t, Folder: e.Folder})
	}
	return nil
}

// reindex attributes the harvests to profiles with the conversion map: a
// manifest naming a source gets that source's profile, and one from before
// manifests named one is attributed by the generated-name rule. The source a
// manifest names stays as its original provenance. What cannot be attributed
// is left as it is.
func (p *plan) reindex() error {
	root := filepath.Join(p.cfg.Orchestrator.StateDir, "harvest")
	dirs, _ := filepath.Glob(filepath.Join(root, "*", "manifest.json"))
	sort.Strings(dirs)
	for _, f := range dirs {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		var m harvest.Manifest
		if err := json.Unmarshal(b, &m); err != nil {
			p.problem("%s: %v", f, err)
			continue
		}
		if m.Profile != "" {
			continue // already indexed by profile
		}
		dest := ""
		if m.LegacyOrigin != "" {
			dest = p.bySource[m.LegacyOrigin]
		} else {
			for name, d := range p.bySource {
				if harvest.GeneratedFrom(m.Agent, name) {
					if dest != "" && dest != d {
						dest = ""
						break
					}
					dest = d
				}
			}
		}
		if dest == "" {
			if m.LegacyOrigin == "" {
				p.rep.Harvests.Unattributed++
			}
			continue
		}
		m.Profile = dest
		out, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return err
		}
		p.manifest = append(p.manifest, fileWrite{f, out})
		p.rep.Harvests.Attributed++
	}
	return nil
}
