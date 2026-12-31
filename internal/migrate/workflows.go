package migrate

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// BaseTools are the built-in tools a basic profile grants. A former-workflow
// profile's tools beyond these move to a tag's launch_tools (#914).
var BaseTools = []string{"Bash", "Read"}

const workflowMapFile = "workflow-map.json"

// WorkflowOptions say what to reduce and how.
type WorkflowOptions struct {
	// Config is the orchestrator config of the node.
	Config string
	// Names gives the basic profile of a former-workflow profile a name other
	// than the one derived from its backend, model and account.
	Names map[string]string
	// Apply writes the migration. Without it the migration is only planned.
	Apply bool
	// Now is the clock; empty is time.Now.
	Now func() time.Time
}

// Reduction is what becomes of one former-workflow profile: a basic profile,
// plus a tag and a skill that carry what the profile carried.
type Reduction struct {
	// Profile is the former-workflow profile.
	Profile string `json:"profile"`
	// Basic is the provider-model-account profile it becomes.
	Basic string `json:"basic"`
	// Action is create, reuse (the basic profile already sets the same) or
	// collision (a profile of that name sets something else, and is left alone).
	Action string `json:"action"`
	// Tag carries the workflow: the tools beyond the basic ones, the sandbox
	// mode and the skill.
	Tag         string   `json:"tag"`
	LaunchTools []string `json:"launch_tools,omitempty"`
	Sandbox     string   `json:"sandbox,omitempty"`
	// Skill carries the profile's instructions; empty when it had none.
	Skill string `json:"skill,omitempty"`
}

// WorkflowReport is the plan, or what was done.
type WorkflowReport struct {
	Reductions []Reduction `json:"reductions"`
	// Rewrites are the triggers and tasks that named a reduced profile, now
	// naming its basic profile and carrying its tag.
	Rewrites []Rewrite `json:"rewrites"`
	Problems []string  `json:"problems,omitempty"`
	Notes    []string  `json:"notes,omitempty"`
	Backup   string    `json:"backup,omitempty"`
	Applied  bool      `json:"applied"`
}

type reducePlan struct {
	opts WorkflowOptions
	rep  *WorkflowReport
	cfg  *config.Config
	// what to write: profile files, skill files, and the new tags
	creates []fileWrite
	retire  []string // former profile files to remove
	skills  []fileWrite
	tags    map[string]config.Bundle
	// skill index entries to add
	entries  []skills.Skill
	triggers []trigger.Trigger
	tasks    []task.Entry
	byFormer map[string]Reduction
}

var unsafeName = regexp.MustCompile(`[^a-z0-9_-]+`)

// Workflows reduces the node's former-workflow profiles to provider-model
// pairs (#914): each such profile's instructions become a skill, its extra
// built-in tools and its sandbox a tag, and the profile a basic profile shared
// with every other that sets the same. Triggers and tasks still to run that
// named a reduced profile are rewritten to the basic profile and the tag.
func Workflows(opts WorkflowOptions) (*WorkflowReport, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	cfg, err := config.Load(opts.Config)
	if err != nil {
		return nil, err
	}
	p := &reducePlan{opts: opts, rep: &WorkflowReport{}, cfg: cfg, tags: map[string]config.Bundle{}, byFormer: map[string]Reduction{}}
	if err := p.plan(); err != nil {
		return p.rep, err
	}
	if err := p.rewrite(); err != nil {
		return p.rep, err
	}
	switch {
	case len(p.rep.Problems) > 0 && opts.Apply:
		return p.rep, ErrBlocked
	case opts.Apply && len(p.rep.Reductions) > 0:
		if err := p.apply(); err != nil {
			return p.rep, err
		}
	}
	return p.rep, nil
}

func (p *reducePlan) problem(format string, a ...any) {
	p.rep.Problems = append(p.rep.Problems, fmt.Sprintf(format, a...))
}

// reduced is a profile with what a workflow added taken off it.
type reduced struct {
	basic   core.Profile
	tools   []string
	sandbox string
	text    string
}

// reduce splits d into a basic profile and what moves to a tag and a skill.
// ok is false for a profile that carries none of that.
func reduce(d launch.Definition, drivers backend.Table) (r reduced, ok bool) {
	b := d.Profile
	b.Name, b.Tags, b.Description = "", nil, ""
	var keep []string
	for _, t := range d.LaunchTools {
		if slices.Contains(BaseTools, t) {
			keep = append(keep, t)
		} else {
			r.tools = append(r.tools, t)
		}
	}
	if len(d.LaunchTools) > 0 {
		// a basic profile grants the same tools whatever the workflow
		keep = slices.Clone(BaseTools)
	}
	b.LaunchTools = keep
	if sb, has := drivers[d.Backend].(backend.Sandboxer); has {
		mode, rest := sb.SandboxIn(d.Startup.Command)
		r.sandbox, b.Startup.Command = mode, rest
	}
	if d.Instructions != "" {
		if text := strings.TrimSpace(d.Fresh.Files[d.Instructions]); text != "" {
			r.text = d.Fresh.Files[d.Instructions]
			// the file stays, empty: skills are delivered into it
			files := maps.Clone(d.Fresh.Files)
			files[d.Instructions] = ""
			b.Fresh.Files = files
		}
	}
	r.basic = b
	return r, len(r.tools) > 0 || r.sandbox != "" || r.text != ""
}

// basicName is the name of the basic profile of a backend, model and account.
func basicName(d launch.Definition) string {
	parts := []string{d.Backend}
	if d.Model != "" {
		parts = append(parts, d.Model)
	}
	if d.Account != "" {
		parts = append(parts, d.Account)
	}
	return strings.Trim(unsafeName.ReplaceAllString(strings.ToLower(strings.Join(parts, "-")), "-"), "-_")
}

func (p *reducePlan) plan() error {
	orch := p.cfg.Orchestrator
	loader := config.Loader{}
	set, err := launch.LoadDirWithLoader(orch.ProfilesDir, loader)
	if err != nil {
		return err
	}
	for _, f := range set.Failed() {
		p.rep.Notes = append(p.rep.Notes, fmt.Sprintf("%s is not a valid profile and is left as it is: %v", f.Path, f.Err))
	}
	names := set.Names()
	type pending struct {
		d launch.Definition
		r reduced
	}
	var todo []pending
	for _, n := range names {
		d, _ := set.Get(n)
		if r, ok := reduce(d, loader.Drivers()); ok {
			todo = append(todo, pending{d, r})
		}
	}
	if len(todo) == 0 {
		return nil
	}
	var index skills.Index
	if orch.Skills != "" {
		if index, err = skills.Load(orch.Skills); err != nil {
			if _, serr := os.Stat(filepath.Join(orch.Skills, skills.IndexFile)); serr == nil {
				return err
			}
			index = skills.Index{Dir: orch.Skills}
		}
	}
	// the profile names that will exist: a tag never takes one, as the launch
	// attaches a tag of the profile's name
	taken := map[string]bool{}
	for _, n := range names {
		taken[n] = true
	}
	planned := map[string]map[string]any{} // basic name to its settings
	owner := map[string]string{}
	for _, t := range todo {
		d, r := t.d, t.r
		basic := cmp.Or(p.opts.Names[d.Name], basicName(d))
		red := Reduction{Profile: d.Name, Basic: basic, Action: "create", LaunchTools: r.tools, Sandbox: r.sandbox}
		_, settings, err := render(r.basic)
		if err != nil {
			p.problem("profile %q: %v", d.Name, err)
			continue
		}
		data, _, _ := render(r.basic)
		file := filepath.Join(orch.ProfilesDir, basic+".yaml")
		switch {
		case !validName(basic):
			p.problem("profile %q: basic profile name %q must be lowercase letters, digits, '-' or '_'", d.Name, basic)
			red.Action = "collision"
		case planned[basic] != nil:
			if reflectEqual(planned[basic], settings) {
				red.Action = "reuse"
			} else {
				p.problem("profile %q: basic profile %q is already the destination of %q with other settings; choose another with --name %s=<profile>", d.Name, basic, owner[basic], d.Name)
				red.Action = "collision"
			}
		case taken[basic] && basic != d.Name:
			// a profile of that name is already there
			same, err := sameSettings(set.Path(basic), settings)
			switch {
			case err != nil:
				p.problem("profile %q: read %s: %v", d.Name, set.Path(basic), err)
				red.Action = "collision"
			case same:
				red.Action = "reuse"
			default:
				p.problem("profile %q: profile %q exists and sets something else, and is not overwritten; choose another name with --name %s=<profile>", d.Name, basic, d.Name)
				red.Action = "collision"
			}
		case basic == d.Name:
			// reduced in place: the file is rewritten, with the original kept
			p.retire = append(p.retire, set.Path(d.Name))
			p.creates = append(p.creates, fileWrite{file, data})
		default:
			p.creates = append(p.creates, fileWrite{file, data})
		}
		if red.Action == "collision" {
			p.rep.Reductions = append(p.rep.Reductions, red)
			continue
		}
		if planned[basic] == nil {
			planned[basic], owner[basic] = settings, d.Name
		}
		taken[basic] = true
		if basic != d.Name {
			p.retire = append(p.retire, set.Path(d.Name))
		}
		p.rep.Reductions = append(p.rep.Reductions, red)
		p.byFormer[d.Name] = red
	}
	// tags and skills come after every basic name is known
	after := map[string]bool{}
	for _, n := range names {
		after[n] = true
	}
	for _, f := range p.retire {
		delete(after, strings.TrimSuffix(filepath.Base(f), ".yaml"))
	}
	for _, w := range p.creates {
		after[strings.TrimSuffix(filepath.Base(w.path), ".yaml")] = true
	}
	usedTags := map[string]bool{}
	for i := range p.rep.Reductions {
		red := &p.rep.Reductions[i]
		if red.Action == "collision" {
			continue
		}
		d, _ := set.Get(red.Profile)
		r, _ := reduce(d, loader.Drivers())
		// a launch attaches a tag of the profile's name, so the workflow tag
		// never takes the name of a profile that will exist
		// nor the tag an earlier reduction of this plan already took
		tag := red.Profile
		if after[tag] || usedTags[tag] {
			tag += "-workflow"
		}
		for n := 2; after[tag] || usedTags[tag]; n++ {
			tag = fmt.Sprintf("%s-workflow-%d", red.Profile, n)
		}
		usedTags[tag] = true
		red.Tag = tag
		p.byFormer[red.Profile] = *red
		b := config.Bundle{LaunchTools: r.tools, Sandbox: r.sandbox}
		if r.text != "" {
			name := strings.ReplaceAll(red.Profile, "_", "-")
			if !skills.ValidName(name) {
				p.problem("profile %q: no valid skill name can be made from it", red.Profile)
				continue
			}
			if _, exists := index.Get(name); exists {
				p.problem("profile %q: the skills source already has a skill %q; rename one of them first", red.Profile, name)
				continue
			}
			if orch.Skills == "" {
				p.problem("profile %q has instructions to move to a skill, and the node has no skills source: set skills: in the config", red.Profile)
				continue
			}
			desc := strings.TrimSpace(cmp.Or(d.Description, "Instructions of the former "+red.Profile+" profile"))
			desc = strings.Join(strings.Fields(desc), " ")
			if len(desc) > skills.MaxDescription {
				desc = desc[:skills.MaxDescription]
			}
			file := name + ".md"
			p.skills = append(p.skills, fileWrite{filepath.Join(orch.Skills, file), []byte(r.text)})
			p.entries = append(p.entries, skills.Skill{Name: name, File: file, Description: desc})
			red.Skill = name
			b.Skills = []string{name}
		}
		if have, ok := orch.Tags[tag]; ok {
			if !reflectEqual(bundleMap(have), bundleMap(b)) {
				p.problem("profile %q: the tags registry already defines %q as something else; the workflow tag is not overwritten", red.Profile, tag)
			}
			continue
		}
		p.tags[tag] = b
	}
	for _, red := range p.rep.Reductions {
		if red.Action == "collision" {
			continue
		}
		if d, ok := set.Get(red.Profile); ok && len(d.LaunchTools) > 0 {
			for _, t := range BaseTools {
				if !slices.Contains(d.LaunchTools, t) {
					p.rep.Notes = append(p.rep.Notes, fmt.Sprintf("profile %q did not grant %s; its basic profile %q does, as every basic profile grants %s", red.Profile, t, red.Basic, strings.Join(BaseTools, " and ")))
				}
			}
		}
	}
	if len(p.entries) > 0 {
		for _, e := range p.entries {
			if _, err := os.Stat(filepath.Join(orch.Skills, e.File)); err == nil {
				p.problem("skill file %s already exists and is not overwritten", filepath.Join(orch.Skills, e.File))
			}
		}
	}
	return nil
}

func bundleMap(b config.Bundle) map[string]any {
	out, _ := yaml.Marshal(b)
	var m map[string]any
	_ = yaml.Unmarshal(out, &m)
	m, _ = prune(m).(map[string]any)
	return m
}

func reflectEqual(a, b map[string]any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// rewrite points the triggers and the tasks still to run that name a reduced
// profile at its basic profile, with its tag added.
func (p *reducePlan) rewrite() error {
	if len(p.byFormer) == 0 {
		return nil
	}
	state := p.cfg.Orchestrator.StateDir
	files, _ := filepath.Glob(filepath.Join(state, "triggers", "*.json"))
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
		red, ok := p.byFormer[t.Task.Profile]
		if !ok || red.Action == "collision" {
			continue
		}
		t.Task.Profile = red.Basic
		t.Task.Tags = withTag(t.Task.Tags, red.Tag)
		if err := t.ValidateForMigration(); err != nil {
			p.problem("trigger/%s: would not be valid: %v", t.Name, err)
			continue
		}
		p.rep.Rewrites = append(p.rep.Rewrites, Rewrite{Kind: "trigger", ID: t.Name, Profile: red.Basic, Extra: []string{red.Tag}})
		p.triggers = append(p.triggers, t)
	}
	store := &task.Store{Root: filepath.Join(state, "tasks")}
	entries, err := store.List()
	if err != nil {
		p.problem("read tasks: %v", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Task.ID < entries[j].Task.ID })
	for _, e := range entries {
		t := e.Task
		red, ok := p.byFormer[t.Profile]
		if !ok || red.Action == "collision" || e.Folder == task.FolderArchive || t.Status.Terminal() {
			continue
		}
		if t.Status == task.Assigned || t.Status == task.Running {
			p.problem("task/%s: is %s; let active runs finish before the cutover", t.ID, t.Status)
			continue
		}
		t.Profile = red.Basic
		t.Tags = withTag(t.Tags, red.Tag)
		t.Log = append(t.Log, task.LogEntry{At: p.opts.Now().UTC(), By: "pao", Kind: task.EntryEdit, Field: task.FieldProfile, Text: red.Basic})
		if err := t.ValidateForMigration(); err != nil {
			p.problem("task/%s: would not be valid: %v", t.ID, err)
			continue
		}
		p.rep.Rewrites = append(p.rep.Rewrites, Rewrite{Kind: "task", ID: t.ID, Profile: red.Basic, Extra: []string{red.Tag}})
		p.tasks = append(p.tasks, task.Entry{Task: t, Folder: e.Folder})
	}
	return nil
}

func withTag(tags []string, tag string) []string {
	if slices.Contains(tags, tag) {
		return tags
	}
	return append(slices.Clone(tags), tag)
}

// withTags is the config text b with the tags added under its tags: key, the
// rest as written.
func withTags(b []byte, add map[string]config.Bundle) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the config is not a mapping")
	}
	root := doc.Content[0]
	var tags *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "tags" {
			tags = root.Content[i+1]
		}
	}
	if tags == nil || tags.Kind != yaml.MappingNode {
		if tags != nil && tags.Kind != yaml.MappingNode && tags.Tag != "!!null" {
			return nil, errors.New("tags: is not a mapping")
		}
		fresh := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		if tags != nil {
			*tags = *fresh
		} else {
			tags = fresh
			root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "tags"}, tags)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(add)) {
		var val yaml.Node
		if err := val.Encode(add[name]); err != nil {
			return nil, err
		}
		pruneNode(&val)
		tags.Content = append(tags.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}, &val)
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	return out.Bytes(), enc.Close()
}

// pruneNode drops from a mapping the keys whose value is empty.
func pruneNode(n *yaml.Node) {
	if n.Kind != yaml.MappingNode {
		return
	}
	var keep []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		v := n.Content[i+1]
		empty := (v.Kind == yaml.SequenceNode && len(v.Content) == 0) || (v.Kind == yaml.MappingNode && len(v.Content) == 0) ||
			(v.Kind == yaml.ScalarNode && (v.Value == "" || (v.Tag == "!!bool" && v.Value == "false") || v.Tag == "!!null"))
		if !empty {
			keep = append(keep, n.Content[i], v)
		}
	}
	n.Content = keep
}

func (p *reducePlan) apply() (err error) {
	state := p.cfg.Orchestrator.StateDir
	now := p.opts.Now().UTC()
	dir, err := newBackupDir(filepath.Join(state, "migration"), now)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return err
	}
	b := &backup{Time: now}
	save := func() error { return writeJSON(filepath.Join(dir, backupFile), b) }
	if err := writeJSON(filepath.Join(dir, workflowMapFile), p.rep.Reductions); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			if rerr := rollback(dir); rerr != nil {
				err = errors.Join(err, fmt.Errorf("rollback from %s: %w", dir, rerr))
			}
		}
	}()
	keep := func(path string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		cp := fmt.Sprintf("files/%d", len(b.Files))
		if err := writeWhole(filepath.Join(dir, cp), data); err != nil {
			return err
		}
		b.Files = append(b.Files, backedFile{Path: path, Copy: cp})
		return nil
	}
	cfgPath := p.opts.Config
	cfgText, err := os.ReadFile(cfgPath)
	if err != nil {
		return err
	}
	newCfg := cfgText
	if len(p.tags) > 0 {
		if newCfg, err = withTags(cfgText, p.tags); err != nil {
			return fmt.Errorf("add the workflow tags: %w", err)
		}
		if err := keep(cfgPath); err != nil {
			return err
		}
	}
	for _, f := range p.retire {
		if err := keep(f); err != nil {
			return err
		}
	}
	indexPath := filepath.Join(p.cfg.Orchestrator.Skills, skills.IndexFile)
	var newIndex []byte
	if len(p.entries) > 0 {
		old, rerr := os.ReadFile(indexPath)
		switch {
		case rerr == nil:
			if err := keep(indexPath); err != nil {
				return err
			}
		case !errors.Is(rerr, os.ErrNotExist):
			return rerr
		default:
			b.Created = append(b.Created, indexPath)
		}
		if newIndex, err = withSkills(old, p.entries); err != nil {
			return err
		}
	}
	for _, t := range p.triggers {
		if err := keep(filepath.Join(state, "triggers", t.Name+".json")); err != nil {
			return err
		}
	}
	for _, e := range p.tasks {
		path, err := taskPath(state, e)
		if err != nil {
			return err
		}
		if err := keep(path); err != nil {
			return err
		}
	}
	if err := save(); err != nil {
		return err
	}
	// a reduced-in-place profile is removed first, so its file can be written
	for _, f := range p.retire {
		if err := os.Remove(f); err != nil {
			return err
		}
	}
	for _, w := range p.creates {
		if _, err := os.Stat(w.path); err == nil {
			return fmt.Errorf("%s appeared since the plan was made; run it again", w.path)
		}
		if !slices.Contains(b.Created, w.path) {
			b.Created = append(b.Created, w.path)
		}
		if err := save(); err != nil {
			return err
		}
		if err := writeWhole(w.path, w.data); err != nil {
			return err
		}
	}
	for _, w := range p.skills {
		b.Created = append(b.Created, w.path)
		if err := save(); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(w.path), 0o755); err != nil {
			return err
		}
		if err := writeWhole(w.path, w.data); err != nil {
			return err
		}
	}
	if newIndex != nil {
		if err := writeWhole(indexPath, newIndex); err != nil {
			return err
		}
	}
	ts := &trigger.Store{Dir: filepath.Join(state, "triggers")}
	for _, t := range p.triggers {
		if err := ts.Put(t); err != nil {
			return err
		}
	}
	tk := &task.Store{Root: filepath.Join(state, "tasks")}
	for _, e := range p.tasks {
		if err := tk.Put(e.Folder, e.Task); err != nil {
			return err
		}
	}
	if len(p.tags) > 0 {
		if err := writeWhole(cfgPath, newCfg); err != nil {
			return err
		}
	}
	if err := save(); err != nil {
		return err
	}
	p.rep.Backup, p.rep.Applied = dir, true
	return nil
}

// withSkills is the skills index text old with entries added to its list.
func withSkills(old []byte, add []skills.Skill) ([]byte, error) {
	var doc struct {
		Skills []skills.Skill `yaml:"skills"`
	}
	if len(old) > 0 {
		if err := yaml.Unmarshal(old, &doc); err != nil {
			return nil, err
		}
	}
	doc.Skills = append(doc.Skills, add...)
	return yaml.Marshal(doc)
}
