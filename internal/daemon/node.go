package daemon

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// nodeInfo is what the node is and the agents it holds, for the management
// UI's node page.
func (nb nodeBackends) nodeInfo(node, version string, reg *registry.Registry, store *task.Store, mode func(string) (apitypes.AgentModeJSON, bool), defaults func() core.Tools, thresholds func() registry.Thresholds, mounts func(agent string) ([]apitypes.HeldMountJSON, []string)) func() apitypes.NodeJSON {
	build := nodeBuild(version)
	return func() apitypes.NodeJSON {
		now, th := time.Now(), cmp.Or(thresholdsOf(thresholds), registry.DefaultThresholds)
		out := apitypes.NodeJSON{Node: node, Build: build, Agents: []apitypes.NodeAgentJSON{}}
		for _, a := range reg.All() {
			tags := slices.Clone(a.Profile.Tags)
			if tags == nil {
				tags = []string{}
			}
			na := apitypes.NodeAgentJSON{
				Name: a.Profile.Name, Tags: tags, Backend: a.Profile.Backend,
				Flag: string(a.Flag(now, th)), LastActivity: a.LastActivity,
				State: a.State.String(), User: a.Profile.User, Stale: a.Stale,
				Profile: a.Info.Profile, LaunchedBy: a.Info.Launcher, Answers: a.Info.Answers, OneOff: a.Info.OneOff,
			}
			if dir := a.Profile.Workdir; filepath.IsAbs(dir) && strings.IndexFunc(dir, unicode.IsControl) == -1 {
				na.Workdir = dir
			}
			na.LoginIssue = nb.Drivers().LoginIssue(a.Profile)
			na.BuiltinTools = nb.builtinTools(a.Profile, defaults())
			if m, ok := mode(a.Profile.Name); ok {
				na.Mode, na.ModeSet, na.ModeFrom, na.ModeUnconfined = m.Mode, m.Set, m.From, m.Unconfined
			}
			if mounts != nil && a.State == core.Running {
				na.Mounts, na.PendingMounts = mounts(a.Profile.Name)
			}
			out.Agents = append(out.Agents, na)
		}
		attachCurrentTasks(out.Agents, store)
		slices.SortFunc(out.Agents, func(x, y apitypes.NodeAgentJSON) int { return strings.Compare(x.Name, y.Name) })
		return out
	}
}

// attachCurrentTasks reads the open queue once for the whole overview.
func attachCurrentTasks(agents []apitypes.NodeAgentJSON, store *task.Store) {
	running := make(map[string]*apitypes.NodeAgentJSON)
	for i := range agents {
		a := &agents[i]
		if a.State == core.Running.String() {
			running[a.Name] = a
		}
	}
	if len(running) == 0 {
		return
	}
	entries, err := store.In(task.FolderOpen)
	if err != nil {
		slog.Warn("agent overview: some tasks could not be read", "error", err)
	}
	for _, entry := range entries {
		t := entry.Task
		a := running[t.Assignee]
		if a == nil || t.Released || t.Removed {
			continue
		}
		switch t.Status {
		case task.Assigned, task.Running, task.Blocked:
			a.CurrentTask = &apitypes.AgentTaskJSON{ID: t.ID, Title: t.Title, Status: string(t.Status)}
		}
	}
}

// nodeBuild uses the same release tags as the node updates page.
func nodeBuild(version string) string {
	if update.ValidTag(version) {
		return version
	}
	return buildRevision()
}

// buildRevision is the commit this binary was built from, marked when the tree
// had changes, or "unknown" when the build did not record one.
func buildRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	var rev, modified string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			modified = s.Value
		}
	}
	if rev == "" {
		return "unknown"
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if modified == "true" {
		rev += "-dirty"
	}
	return rev
}

// questionsOf is the approval questions waiting on the node, for the UI.
func questionsOf(p *gate.Pending) func() []apitypes.QuestionJSON {
	return func() []apitypes.QuestionJSON {
		out := []apitypes.QuestionJSON{}
		for _, w := range p.ListFor(access.Operator) {
			out = append(out, apitypes.QuestionJSON{ID: w.ID, Agent: w.Agent, Tool: w.Tool, Text: w.Text, Asked: w.Asked, Binaries: w.Binaries})
		}
		return out
	}
}

// launchProfileFailuresOf is the profile files the node leaves out, for the UI to name
// beside the profiles, each by its path under the profiles directory.
func launchProfileFailuresOf(dir string, m *temp.Manager) func() ([]apitypes.LaunchProfileFailureJSON, error) {
	return func() ([]apitypes.LaunchProfileFailureJSON, error) {
		out := []apitypes.LaunchProfileFailureJSON{}
		if m == nil || m.LaunchProfiles == nil {
			return out, nil
		}
		set, err := m.LaunchProfiles()
		if err != nil {
			return nil, err
		}
		for _, f := range set.Failed() {
			file := f.Path
			if rel, err := filepath.Rel(dir, file); err == nil {
				file = rel
			}
			// the file is its own column
			why := strings.TrimPrefix(f.Err.Error(), f.Path+": ")
			out = append(out, apitypes.LaunchProfileFailureJSON{File: file, Error: why})
		}
		return out, nil
	}
}

// launchProfilesOf is the profiles an agent can be spawned from, for the UI.
func (nb nodeBackends) launchProfilesOf(m *temp.Manager, defaults func() core.Tools) func() ([]apitypes.LaunchProfileJSON, error) {
	return func() ([]apitypes.LaunchProfileJSON, error) {
		if m == nil || m.LaunchProfiles == nil {
			return []apitypes.LaunchProfileJSON{}, nil
		}
		set, err := m.LaunchProfiles()
		if err != nil {
			return nil, err
		}
		return nb.profilesJSON(set, defaults), nil
	}
}

// launchCatalogOf is the profiles an agent can be spawned from and which of
// them who may launch from, both from one load of the profiles
// (catalog.Service.Profiles).
func (nb nodeBackends) launchCatalogOf(m *temp.Manager, defaults func() core.Tools) func(who access.Subject) ([]apitypes.LaunchProfileJSON, func(string) bool, error) {
	return func(who access.Subject) ([]apitypes.LaunchProfileJSON, func(string) bool, error) {
		if m == nil || m.LaunchProfiles == nil {
			return []apitypes.LaunchProfileJSON{}, nil, nil
		}
		set, err := m.LaunchProfiles()
		if err != nil {
			return nil, nil, err
		}
		return nb.profilesJSON(set, defaults), m.LaunchableIn(who, set), nil
	}
}

// profilesJSON is each profile of set as the UI shows it.
func (nb nodeBackends) profilesJSON(set *launch.Set, defaults func() core.Tools) []apitypes.LaunchProfileJSON {
	out := []apitypes.LaunchProfileJSON{}
	for _, n := range set.Names() {
		r, _ := set.Get(n)
		out = append(out, apitypes.LaunchProfileJSON{Name: n, Description: r.Description, Backend: r.Backend, Model: r.Model, Account: r.Account, Instructions: r.Instructions, ShareLogin: r.ShareLogin, BuiltinTools: nb.builtinTools(r.Profile, defaults())})
	}
	return out
}

// taggedBy says what carries name as a tag other than as that person's owner
// tag: a local agent that does not belong to them, or a profile, whose agents
// belong to no one; "" for nothing.
func taggedBy(reg *registry.Registry, m *temp.Manager) func(name string) string {
	return func(name string) string {
		for _, a := range reg.All() {
			if a.Profile.User != name && slices.Contains(a.Profile.Tags, name) {
				return fmt.Sprintf("agent %q", a.Profile.Name)
			}
		}
		return ""
	}
}

// channelsOf is the node's channels for the UI: the local channel and each
// configured one, by name and kind, with its groups and named topics by name. Each field is
// copied by name, so nothing else of a channel's configuration reaches it.
// tagsOf includes registered tags even before an agent carries them.
// Keep other known names available for editing existing assignments.
func (nb nodeBackends) tagsOf(reg *registry.Registry, orch orchestrator, gs *grants.Store) func() ([]apitypes.TagJSON, error) {
	return func() ([]apitypes.TagJSON, error) {
		carried := map[string]bool{}
		known := map[string]bool{}
		registered := orch().Tags
		for tag := range registered {
			known[tag] = true
		}
		for _, a := range reg.All() {
			for _, t := range a.Profile.Tags {
				known[t] = true
				carried[t] = true
			}
		}
		if gs != nil {
			for _, e := range gs.Document().Grants {
				if e.Tag != "" {
					known[e.Tag] = true
				}
			}
		}
		out := make([]apitypes.TagJSON, 0, len(known))
		for t := range known {
			// The operator holds every tag (ADR-0068 point 4): it may give any
			// of them, whatever it reaches.
			_, declared := registered[t]
			out = append(out, apitypes.TagJSON{Name: t, Held: true, Registered: declared, Carried: carried[t]})
		}
		slices.SortFunc(out, func(a, b apitypes.TagJSON) int { return strings.Compare(a.Name, b.Name) })
		return out, nil
	}
}

func channelsOf(providers []config.Provider, chans []config.Channel) []apitypes.ChannelJSON {
	out := []apitypes.ChannelJSON{{Name: local.Source, Kind: local.Source, Groups: []string{}}}
	for _, c := range chans {
		ch := apitypes.ChannelJSON{Name: c.Name, Kind: config.KindOf(providers, c), Groups: []string{}}
		for _, g := range c.Groups {
			// a group's named topics are destinations of their own
			ch.Groups = append(ch.Groups, g.Names()...)
		}
		out = append(out, ch)
	}
	return out
}

// bundlesOf lists the tags as bundles for the Tags page (ADR-0065): every tag
// the registry defines or something here carries, each with its tools and
// rules as configured, where each tool comes from, the skills it carries, who
// holds it, and the local agents, profiles and open tasks carrying it, read
// afresh.
func (nb nodeBackends) bundlesOf(orch orchestrator, reg *registry.Registry, m *temp.Manager, gs *grants.Store, ids subjectLister, tasks func(ctx context.Context) ([]task.Entry, error)) func(context.Context) ([]apitypes.BundleJSON, error) {
	return func(ctx context.Context) ([]apitypes.BundleJSON, error) {
		o := orch()
		by := map[string]*apitypes.BundleJSON{}
		get := func(name string) *apitypes.BundleJSON {
			b, ok := by[name]
			if !ok {
				b = &apitypes.BundleJSON{Name: name, Tools: []string{}, Groups: []apitypes.TagGroupJSON{}, Agents: []string{}, Tasks: []apitypes.TaskRefJSON{},
					ToolInfo: []apitypes.ToolInfoJSON{}, Skills: []apitypes.SkillRefJSON{}, Granted: []apitypes.TagGrantJSON{}, Users: []string{}, Mounts: []apitypes.MountJSON{},
					Secrets: []apitypes.SecretGrantJSON{}, SSH: []string{}, LaunchTools: []string{}, Requires: []string{}, RequiredBy: []string{}, Unattended: slices.Contains(o.UnattendedTags, name)}
				by[name] = b
			}
			return b
		}
		for _, secret := range o.Secrets {
			for _, tag := range secret.Tags {
				b := get(tag)
				b.SecretNames = append(b.SecretNames, secret.Name)
				if !slices.ContainsFunc(b.Secrets, func(g apitypes.SecretGrantJSON) bool { return g.Name == secret.Name }) {
					g := apitypes.SecretGrantJSON{Name: secret.Name}
					if secret.Inject != nil {
						g.InjectHosts = slices.Clone(secret.Inject.Hosts)
						g.InjectEnv = secret.Inject.Env
					}
					b.Secrets = append(b.Secrets, g)
				}
			}
		}
		offered := toolInfo(o)
		var index skills.Index
		var indexErr error
		if o.Skills != "" {
			index, indexErr = skills.Load(o.Skills)
		}
		for name, def := range o.Tags {
			b := get(name)
			b.Declared = true
			b.EnvNames = slices.Sorted(maps.Keys(def.Env))
			b.SSH = append(b.SSH, def.SSH...)
			b.LaunchTools = append(b.LaunchTools, def.LaunchTools...)
			b.Requires = append(b.Requires, def.Requires...)
			for _, r := range def.Requires {
				// a required tag is defined, or the configuration is refused
				rb := get(r)
				rb.RequiredBy = append(rb.RequiredBy, name)
			}
			b.Mode = string(def.Mode)
			b.Sandbox = def.Sandbox
			b.Loopback = def.Loopback
			b.TaskAdmin = def.TaskAdmin
			b.Node = def.Node
			b.AdminOnly = def.IsAdminOnly()
			if h := def.Hooks.Logs; h != nil {
				b.Hooks = []string{"Logs · " + h.Scope + " · " + h.Level + " and above"}
			}
			b.Tools = append(b.Tools, def.Tools...)
			for _, t := range def.Tools {
				// a configuration naming a tool nothing offers is refused at load
				b.ToolInfo = append(b.ToolInfo, offered[t])
			}
			for _, g := range slices.Sorted(maps.Keys(def.Groups)) {
				b.Groups = append(b.Groups, tagGroup(g, def.Groups[g]))
			}
			for _, n := range def.Skills {
				ref := apitypes.SkillRefJSON{Name: n}
				switch {
				case o.Skills == "":
					ref.Missing = true
				case indexErr == nil:
					if s, ok := index.Get(n); ok {
						ref.Description = s.Description
					} else {
						ref.Missing = true
					}
				}
				b.Skills = append(b.Skills, ref)
			}
			for _, m := range def.Mounts {
				b.Mounts = append(b.Mounts, apitypes.MountJSON{Folder: m.Folder, Mode: m.Mode, Concurrent: m.Concurrent, At: m.Target(), Memory: m.MemoryPath()})
			}
			if len(def.Skills) > 0 {
				switch {
				case o.Skills == "":
					b.SkillsError = "the node keeps no skills source (skills: in the configuration)"
				case indexErr != nil:
					b.SkillsError = indexErr.Error()
				}
			}
		}
		for _, g := range o.ExecTags() {
			b := get(g)
			if !slices.Contains(b.Tools, action.ExecTool) {
				b.Tools = append(b.Tools, action.ExecTool)
				b.ToolInfo = append(b.ToolInfo, apitypes.ToolInfoJSON{Name: action.ExecTool, Command: true})
			}
			sc := o.Tags[g].Exec
			b.Exec = &apitypes.ExecJSON{Hosts: slices.Clone(sc.Hosts), Allow: orEmpty(sc.Allow), Deny: orEmpty(sc.Deny)}
		}
		if gs != nil {
			for _, e := range gs.Document().Grants {
				if e.Tag != "" && e.Subject != access.Operator.String() {
					get(e.Tag).Granted = append(get(e.Tag).Granted, apitypes.TagGrantJSON{Subject: e.Subject, Kind: e.Kind})
				}
			}
		}
		if ids != nil {
			subs, err := ids.Subjects()
			if err != nil {
				slog.Warn("tags: the people could not be read, so the tags they hold are not shown", "error", err)
			}
			for _, sub := range subs {
				for _, t := range sub.Tags {
					get(t).Users = append(get(t).Users, sub.Name)
				}
			}
		}
		for _, a := range reg.All() {
			for _, t := range a.Profile.Tags {
				get(t).Agents = append(get(t).Agents, a.Profile.Name)
			}
		}
		if tasks != nil {
			es, err := tasks(ctx)
			if err != nil {
				slog.Warn("tags: some tasks could not be read", "error", err)
			}
			for _, e := range es {
				if e.Folder != task.FolderOpen {
					continue
				}
				for _, t := range e.Task.Tags {
					get(t).Tasks = append(get(t).Tasks, apitypes.TaskRefJSON{ID: e.Task.ID, Title: e.Task.Title})
				}
			}
		}
		out := make([]apitypes.BundleJSON, 0, len(by))
		for _, b := range by {
			sort.Strings(b.SecretNames)
			b.SecretNames = slices.Compact(b.SecretNames)
			slices.SortFunc(b.Secrets, func(x, y apitypes.SecretGrantJSON) int { return strings.Compare(x.Name, y.Name) })
			sort.Strings(b.Agents)
			sort.Strings(b.RequiredBy)
			sort.Strings(b.Users)
			slices.SortFunc(b.Granted, func(x, y apitypes.TagGrantJSON) int {
				return cmp.Or(strings.Compare(x.Subject, y.Subject), strings.Compare(x.Kind, y.Kind))
			})
			out = append(out, *b)
		}
		slices.SortFunc(out, func(a, b apitypes.BundleJSON) int { return strings.Compare(a.Name, b.Name) })
		return out, nil
	}
}

// tagGroup is one of a tag's danger groups as the operator's surface reads
// it.
func tagGroup(name string, d config.DangerGroup) apitypes.TagGroupJSON {
	out := apitypes.TagGroupJSON{Name: name, Level: d.Level, Description: d.Description,
		Tools: orEmpty(d.Tools), Matches: []apitypes.ToolMatchJSON{}, Commands: orEmpty(d.Commands)}
	for _, m := range d.Matches {
		out.Matches = append(out.Matches, apitypes.ToolMatchJSON{Tool: m.Tool, Match: m.Match})
	}
	for _, f := range d.Flagged {
		spelled := f.Command
		for _, s := range f.Flags {
			spelled += " " + s[0]
		}
		out.Commands = append(out.Commands, spelled)
	}
	return out
}

// toolInfo is where each tool pao offers here comes from, by pao-side name:
// an MCP server's, with the risk its configuration gives it, or the exec
// tool.
func toolInfo(o config.Orchestrator) map[string]apitypes.ToolInfoJSON {
	out := map[string]apitypes.ToolInfoJSON{}
	for _, t := range upstream.Offered(o.MCPUpstreams) {
		out[t.Name] = apitypes.ToolInfoJSON{Name: t.Name, Server: t.Upstream, Risk: string(t.Risk)}
	}
	if len(o.ExecTags()) > 0 {
		out[action.ExecTool] = apitypes.ToolInfoJSON{Name: action.ExecTool, Command: true}
	}
	return out
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// builtinTools is what p has of its backend's built-in tools on this node,
// with the node's default form d; nil for a backend pao has no list of.
func (nb nodeBackends) builtinTools(p core.Profile, d core.Tools) *apitypes.BuiltinToolsJSON {
	b, ok := nb.Drivers().Builtins(p, d)
	if !ok {
		return nil
	}
	from := ""
	switch {
	case b.Form == "":
	case b.FromDefault:
		from = "default"
	default:
		from = "own"
	}
	return &apitypes.BuiltinToolsJSON{On: b.On, Off: b.Off, Limited: b.Limited, Kept: nonNil(b.Kept), Form: b.Form, From: from, Version: b.Version}
}
