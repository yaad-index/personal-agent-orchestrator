package config

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

// A tag is a capability bundle, defined once in configuration (ADR-0065 point
// 1): the tools it carries and the deny and ask rules that ship with them. A
// tag nothing defines is an empty bundle: it carries nothing, so it confers
// nothing (fail closed), and is still a tag for tasks, grants and identity.

// Bundle is one tag's definition.
type Bundle struct {
	// Loopback permits local listeners in a confined shell.
	Loopback bool `yaml:"loopback"`
	// Env holds non-secret variables for the agent session.
	Env map[string]string `yaml:"env"`
	// Tools are the pao-side names of the tools the tag carries: an upstream
	// server's tool as "<server>__<tool>", or the exec tool, which listed here
	// reaches no host (ADR-0074 point 7).
	Tools []string `yaml:"tools"`
	// Hooks subscribes carriers to configured streams.
	Hooks TagHooks `yaml:"hooks,omitempty"`
	// Exec is the tag's command scope (ADR-0074 point 2): the hosts carrying
	// the tag reaches with the exec tool, and the commands it may run there.
	// A tag with one carries the exec tool.
	Exec *action.Scope `yaml:"exec"`
	// Policy is the older form of a tag's rules, a deny or an ask on one of
	// its tools. A tag now carries danger groups instead (ADR-0114), and a tag still
	// carrying it is refused at load.
	Policy []BundleRule `yaml:"policy"`
	// Groups are the tag's danger groups by name (ADR-0114 point 1), each
	// with a level, naming the tag's own tools, calls of them by their input,
	// and programs. Each binds what it names for every caller, whichever tag
	// gave the tool (ADR-0065 point 4). A tag's group names are its own: one
	// never stands for a node's or a shipped group of the same name, so a
	// tag only ever raises a level (ADR-0114 point 3).
	Groups map[string]DangerGroup `yaml:"groups"`
	// Skills are the names of the skills the tag carries, each looked up in
	// the skills sources of the agent carrying it (ADR-0070 point 2).
	Skills []string `yaml:"skills"`
	// TaskAdmin makes the tag a task-admin tag (ADR-0071): an agent carrying
	// it lists and reads the tasks the operator may see, and may cancel one
	// that is not over. A task may not carry it.
	TaskAdmin bool `yaml:"task_admin"`
	// Node makes the tag one that manages the node itself (ADR-0137 point
	// 1): NodeAdminTag lets an agent carrying it ask to change the node's
	// configuration and to restart and update it, NodeRootTag that and the
	// node's keys too. Empty carries neither.
	Node string `yaml:"node"`
	// AdminOnly restricts this tag to agents owned by admins.
	AdminOnly bool `yaml:"admin_only,omitempty"`
	// Mode is the permission mode the tag carries (ADR-0094 point 1): an
	// agent carrying it runs in the most restrictive of the modes its file and
	// its tags set (point 5). Empty carries none.
	Mode core.Mode `yaml:"mode"`
	// SSH lists the hosts a confined agent's own ssh reaches, each
	// address[:port], 22 by default, with the node key used there (ADR-0104
	// point 5, ADR-0163). It is apart from Exec's hosts: an exec tag does not
	// widen to a shell.
	SSH []SSHHost `yaml:"ssh"`
	// Mounts are the folders a confined agent carrying the tag sees, each
	// inside its home, in the mode the tag gives (ADR-0112, ADR-0121 point
	// 5). Every confined agent sees a mounted folder's own path empty.
	Mounts []TagMount `yaml:"mounts"`
	// LaunchTools are built-in tools of the backend, added to the launch_tools
	// of the profile an agent carrying the tag is launched from (#914). They
	// only add: a tag never takes a tool away.
	LaunchTools []string `yaml:"launch_tools"`
	// Sandbox is the backend's sandbox mode for an agent launched carrying the
	// tag, where its backend has one (#914). When several tags set one, the
	// least permissive wins. Empty sets none.
	Sandbox string `yaml:"sandbox"`
	// Requires are the tags an agent carrying this one must carry too, for
	// it to be whole (#613): a tag whose skill needs a credential, a mount
	// or a base skill another tag gives. Each is a defined tag, and no tag
	// requires itself, directly or through others. An agent that carries
	// the tag without one of them is refused at spawn, and a trigger whose
	// task would start one is noted at config check. It is a declaration and
	// a check: a required tag is never added for the agent.
	Requires []string `yaml:"requires"`
}

// EnvOf returns one raw assignment per name. The lexicographically
// last tag wins, independent of the order in which tags were granted.
func (o Orchestrator) EnvOf(tags []string) []string {
	values := make(map[string]string)
	for _, tag := range slices.Sorted(slices.Values(tags)) {
		maps.Copy(values, o.Tags[tag].Env)
	}
	var env []string
	for _, name := range slices.Sorted(maps.Keys(values)) {
		env = append(env, name+"="+values[name])
	}
	return env
}

// MountPaths indexes the absolute paths visible to the agent by mount target.
func MountPaths(ms []Mount, workdir string, unconfined bool) map[string]string {
	paths := make(map[string]string, len(ms))
	for _, m := range ms {
		if unconfined {
			paths[m.At] = m.Folder
		} else {
			paths[m.At] = filepath.Join(workdir, m.At)
		}
	}
	return paths
}

// ExpandMounts resolves only mount references, in one pass so a path
// containing another reference stays literal. A doubled dollar quotes the prefix.
func ExpandMounts(value string, paths map[string]string, used map[string]bool) (string, error) {
	const prefix = "${mount:"
	var out strings.Builder
	for {
		before, rest, found := strings.Cut(value, prefix)
		if !found {
			out.WriteString(value)
			return out.String(), nil
		}
		if literal, escaped := strings.CutSuffix(before, "$"); escaped {
			out.WriteString(literal)
			out.WriteString(prefix)
			value = rest
			continue
		}
		out.WriteString(before)
		at, tail, closed := strings.Cut(rest, "}")
		if !closed {
			out.WriteString(prefix)
			out.WriteString(rest)
			return out.String(), nil
		}
		path, ok := paths[at]
		if !ok {
			return "", fmt.Errorf("unknown mount %q", at)
		}
		if used != nil {
			used[at] = true
		}
		out.WriteString(path)
		value = tail
	}
}

// Loopback reports whether any carried tag opts into local binding.
func (o Orchestrator) Loopback(tags []string) bool {
	return slices.ContainsFunc(tags, func(tag string) bool { return o.Tags[tag].Loopback })
}

// LaunchToolsOf are the built-in tools the tags add to a launch, sorted, each
// once.
func (o Orchestrator) LaunchToolsOf(tags []string) []string {
	seen := map[string]bool{}
	for _, t := range tags {
		for _, tool := range o.Tags[t].LaunchTools {
			seen[tool] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// SandboxOf is the sandbox mode the tags set: the least permissive of the modes
// they name, in the order modes lists, or "" when none names one.
func (o Orchestrator) SandboxOf(tags []string, modes []string) string {
	best := -1
	for _, t := range tags {
		if m := o.Tags[t].Sandbox; m != "" {
			if i := slices.Index(modes, m); best < 0 || (i >= 0 && i < best) {
				best = i
			}
		}
	}
	if best < 0 {
		return ""
	}
	return modes[best]
}

// checkLaunchTags validates literal environment settings, tools that are
// non-empty with no comma or line break (they join into a comma-separated
// list), and a sandbox mode of a backend in this build.
func (ld Loader) checkLaunchTags(path string, o Orchestrator) error {
	known := map[string]bool{}
	for _, d := range ld.Drivers() {
		if s, ok := d.(backend.Sandboxer); ok {
			for _, m := range s.SandboxModes() {
				known[m] = true
			}
		}
	}
	injected := make(map[string]bool)
	for _, secret := range o.Secrets {
		if secret.Inject != nil {
			injected[secret.Inject.Env] = true
		}
	}
	// Another tag may provide the mount. Check the actual grants at launch.
	targets := map[string]string{}
	for _, bundle := range o.Tags {
		for _, name := range bundle.Skills {
			targets[name] = name
		}
		for _, m := range bundle.Mounts {
			targets[m.Target()] = m.Target()
		}
	}
	for _, name := range slices.Sorted(maps.Keys(o.Tags)) {
		b := o.Tags[name]
		for _, key := range slices.Sorted(maps.Keys(b.Env)) {
			if err := proxy.CheckEnv(key); err != nil {
				return fmt.Errorf("%s: tags.%s.env: %w", path, name, err)
			}
			if strings.HasPrefix(key, "PAO_") || injected[key] {
				return fmt.Errorf("%s: tags.%s.env: %s is reserved for pao or secret injection", path, name, key)
			}
			if _, err := ExpandMounts(b.Env[key], targets, nil); err != nil {
				return fmt.Errorf("%s: tags.%s.env.%s: %w", path, name, key, err)
			}
			if strings.ContainsRune(b.Env[key], 0) {
				return fmt.Errorf("%s: tags.%s.env.%s: value contains NUL", path, name, key)
			}
		}
		for i, t := range b.LaunchTools {
			if t == "" || strings.ContainsAny(t, ",\n\r\x00") {
				return fmt.Errorf("%s: tags.%s.launch_tools[%d]: tool %q must be non-empty with no comma or line break", path, name, i, t)
			}
		}
		if b.Sandbox != "" && !known[b.Sandbox] {
			return fmt.Errorf("%s: tags.%s.sandbox: %q is not a sandbox mode of any backend (modes: %s)", path, name, b.Sandbox, strings.Join(slices.Sorted(maps.Keys(known)), ", "))
		}
	}
	return nil
}

// checkTagRequires refuses a tag that requires an empty or undefined tag,
// one tag twice, or itself, directly or through the tags it requires (#613).
func checkTagRequires(path string, o Orchestrator) error {
	for _, name := range slices.Sorted(maps.Keys(o.Tags)) {
		seen := map[string]bool{}
		for i, r := range o.Tags[name].Requires {
			switch {
			case r == "":
				return fmt.Errorf("%s: tags.%s.requires[%d]: a required tag must be named", path, name, i)
			case r == name:
				return fmt.Errorf("%s: tags.%s.requires: a tag cannot require itself", path, name)
			case seen[r]:
				return fmt.Errorf("%s: tags.%s.requires: tag %q is named twice", path, name, r)
			}
			if _, ok := o.Tags[r]; !ok {
				return fmt.Errorf("%s: tags.%s.requires: undefined tag %q in node configuration", path, name, r)
			}
			seen[r] = true
		}
	}
	// a cycle: depth-first, each tag's state 1 while on the path, 2 when done
	state := map[string]int{}
	var visit func(name string, path []string) []string
	visit = func(name string, at []string) []string {
		switch state[name] {
		case 1:
			return append(at[slices.Index(at, name):], name)
		case 2:
			return nil
		}
		state[name] = 1
		for _, r := range o.Tags[name].Requires {
			if c := visit(r, append(at, name)); c != nil {
				return c
			}
		}
		state[name] = 2
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(o.Tags)) {
		if c := visit(name, nil); c != nil {
			return fmt.Errorf("%s: tags.%s.requires: the tags require each other in a cycle (%s)", path, c[0], strings.Join(c, " requires "))
		}
	}
	return nil
}

// MissingRequired says, a line each, which tag among tags requires a tag
// not among them (#613), sorted; none when every requirement is met. Only
// the tags themselves count: a required tag is never added.
func (o Orchestrator) MissingRequired(tags []string) []string {
	var out []string
	for _, t := range slices.Compact(slices.Sorted(slices.Values(tags))) {
		for _, r := range o.Tags[t].Requires {
			if !slices.Contains(tags, r) {
				out = append(out, fmt.Sprintf("tag %q requires tag %q", t, r))
			}
		}
	}
	return out
}

// CheckTagsRequired refuses tags among which one requires a tag that is not
// there (#613): an agent carrying them would come up without what the tag
// needs. It is the check of an agent being spawned.
func (o Orchestrator) CheckTagsRequired(tags []string) error {
	if missing := o.MissingRequired(tags); len(missing) > 0 {
		return fmt.Errorf("its tags are incomplete: %s; add the required tags", strings.Join(missing, ", "))
	}
	return nil
}

// TagMount is a folder a tag mounts into the agents that carry it.
type TagMount struct {
	// Folder is the folder's absolute path. It is not under the config
	// file's directory, which is one of pao's own places.
	Folder string `yaml:"folder"`
	// Mode is MountReadOnly or MountReadWrite.
	Mode string `yaml:"mode"`
	// Concurrent lets more than one agent hold a read-write folder at once.
	// By default one agent holds it read-write at a time (ADR-0112 point 3).
	Concurrent bool `yaml:"concurrent"`
	// Memory names a folder within a read-write mount, relative to it, as
	// the auto-memory directory of every agent that carries the tag
	// (ADR-0116 point 1); "." is the mount itself. Empty names none.
	Memory string `yaml:"memory"`
	// At is where in an agent's home the folder is mounted, relative to the
	// home (ADR-0121 point 5). Empty is the folder's own name.
	At string `yaml:"at"`
}

// Target is where in an agent's home m is mounted, relative to the home.
func (m TagMount) Target() string {
	if m.At != "" {
		return filepath.Clean(m.At)
	}
	return filepath.Base(m.Folder)
}

// MemoryPath is where m's memory folder is, as an agent sees it, relative
// to the agent's home: within the mount, at its target. Empty when m names
// none.
func (m TagMount) MemoryPath() string {
	if m.Memory == "" {
		return ""
	}
	return filepath.Join(m.Target(), m.Memory)
}

// hostMemoryPath is m's memory folder on the host.
func (m TagMount) hostMemoryPath() string { return filepath.Join(m.Folder, m.Memory) }

// The modes a tag mounts a folder in.
const (
	MountReadOnly  = "ro"
	MountReadWrite = "rw"
)

// Mount is one folder an agent sees, from the union of its tags' mounts.
type Mount struct {
	// SkillFolder identifies a folder supplied by a skill bundle.
	SkillFolder bool `json:",omitempty"`
	Folder      string
	// At is where in the agent's home it is mounted, relative to the home:
	// every tag naming the folder names the same place (checked at load).
	At string
	// Write says it is mounted read-write: a tag the agent carries gives it so.
	Write bool
	// Concurrent says another agent may hold it read-write at the same time.
	Concurrent bool
	// Tags are the agent's tags that name the folder, sorted.
	Tags []string
}

// Mounts are the folders the tags give an agent carrying them, sorted by
// folder: each folder once, read-write if any of the tags mounts it so
// (ADR-0112 point 2), concurrent only if every tag that mounts it read-write
// allows that.
func (o Orchestrator) Mounts(tags []string) []Mount {
	by := map[string]*Mount{}
	strict := map[string]bool{}
	for _, t := range slices.Sorted(slices.Values(tags)) {
		for _, m := range o.Tags[t].Mounts {
			got := by[m.Folder]
			if got == nil {
				got = &Mount{Folder: m.Folder, At: m.Target()}
				by[m.Folder] = got
			}
			if !slices.Contains(got.Tags, t) {
				got.Tags = append(got.Tags, t)
			}
			if m.Mode == MountReadWrite {
				got.Write = true
				if !m.Concurrent {
					strict[m.Folder] = true
				}
			}
		}
	}
	out := make([]Mount, 0, len(by))
	for _, f := range slices.Sorted(maps.Keys(by)) {
		m := *by[f]
		m.Concurrent = m.Write && !strict[f]
		out = append(out, m)
	}
	return out
}

// FolderClash names a folder an agent carrying held holds read-write that an
// agent carrying wants could not also hold read-write: one of them holds it
// alone (ADR-0112 point 3).
func (o Orchestrator) FolderClash(held, wants []string) (string, bool) {
	mine := map[string]Mount{}
	for _, m := range o.Mounts(held) {
		mine[m.Folder] = m
	}
	for _, w := range o.Mounts(wants) {
		h, ok := mine[w.Folder]
		if ok && h.Write && w.Write && (!h.Concurrent || !w.Concurrent) {
			return w.Folder, true
		}
	}
	return "", false
}

// MemoryFolder is the memory folder an agent carrying tags is given,
// relative to its home (ADR-0116 points 1 and 2, ADR-0121 point 5), or empty when none of them names one. An
// agent takes one memory folder at most, so tags of which more than one names
// a memory folder are refused, naming them (point 4). Every place an agent's
// tags are formed or changed asks this: its load, a spawn, a dispatch's
// one-off, a runtime tag change, and its start.
func (o Orchestrator) MemoryFolder(tags []string) (string, error) {
	var by []string
	path := ""
	for _, t := range slices.Sorted(slices.Values(tags)) {
		if slices.Contains(by, t) {
			continue
		}
		for _, m := range o.Tags[t].Mounts {
			if m.Memory != "" {
				by, path = append(by, t), m.MemoryPath()
			}
		}
	}
	if len(by) > 1 {
		return "", fmt.Errorf("tags %s each name a memory folder, and an agent takes one memory folder at most: carry only one of them", strings.Join(by, ", "))
	}
	return path, nil
}

// MountFolders are every folder any tag mounts, sorted: each is hidden from a
// confined agent that carries no tag naming it.
func (o Orchestrator) MountFolders() []string {
	seen := map[string]bool{}
	for _, b := range o.Tags {
		for _, m := range b.Mounts {
			seen[m.Folder] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// checkMounts checks every tag's mounts: an absolute folder, a mode, concurrent only for read-write, no folder twice in
// one tag, one memory folder at most in a tag (ADR-0116 point 4), and no folder that holds, or is held in, one of pao's own places
// (ADR-0112 point 7): its state, its config, its templates and agents, and
// its secret files. A mount there would bind back into a confined agent what
// confinement hides from it.
func checkMounts(path string, o *Orchestrator) error {
	own := []string{o.StateDir, filepath.Dir(path), o.ProfilesDir}
	for _, s := range o.Secrets {
		if s.File != "" {
			own = append(own, s.File)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(o.Tags)) {
		b := o.Tags[name]
		seen := map[string]bool{}
		memory := -1
		for i := range b.Mounts {
			m := &b.Mounts[i]
			at := fmt.Sprintf("%s: tags.%s.mounts[%d]", path, name, i)
			if !filepath.IsAbs(m.Folder) {
				return fmt.Errorf("%s: folder must be an absolute path", at)
			}
			m.Folder = filepath.Clean(m.Folder)
			switch {
			case m.Folder == "/":
				return fmt.Errorf("%s: folder may not be the root", at)
			case m.Mode != MountReadOnly && m.Mode != MountReadWrite:
				return fmt.Errorf("%s: mode must be %s or %s", at, MountReadOnly, MountReadWrite)
			case m.Concurrent && m.Mode != MountReadWrite:
				return fmt.Errorf("%s: concurrent is for a read-write folder", at)
			case seen[m.Folder]:
				return fmt.Errorf("%s: folder %s is mounted twice by the tag", at, m.Folder)
			}
			seen[m.Folder] = true
			if err := checkMountTarget(m); err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
			if m.Memory != "" {
				if memory >= 0 {
					return fmt.Errorf("%s: the tag already names a memory folder, in mounts[%d], and an agent takes one memory folder at most", at, memory)
				}
				memory = i
				if err := checkMemory(m); err != nil {
					return fmt.Errorf("%s: %w", at, err)
				}
			}
			for _, p := range own {
				if p == "" {
					continue
				}
				p = filepath.Clean(p)
				// The people's operational folders are folders a tag may mount
				// read-only, though they are in pao's state (ADR-0148 point 5):
				// a place that holds them is no reason to refuse one, while
				// one that holds a place of pao's still is. Read-write is
				// refused: pao writes there with its own permissions, and an
				// agent that could swap a log or its lock for a symlink could
				// steer those writes out of the folder.
				if op := filepath.Clean(o.OperationalDir()); within(m.Folder, op) && within(op, p) && !within(p, m.Folder) {
					if m.Mode != MountReadOnly {
						return fmt.Errorf("%s: folder %s is in the operational folders, which a tag may mount read-only only (mode: %s)", at, m.Folder, MountReadOnly)
					}
					continue
				}
				if within(m.Folder, p) || within(p, m.Folder) {
					return fmt.Errorf("%s: folder %s overlaps %s, one of pao's own places, which no agent may be given", at, m.Folder, p)
				}
			}
		}
		o.Tags[name] = b
	}
	return checkTargets(path, o)
}

// OperationalDir is the folder holding each person's operational folder
// (ADR-0148): <state_dir>/operational.
func (o Orchestrator) OperationalDir() string {
	return filepath.Join(o.StateDir, "operational")
}

// checkMountTarget checks where in an agent's home a mount goes (ADR-0121 point
// 5): a folder relative to the home, below it, with no "..".
func checkMountTarget(m *TagMount) error {
	if m.At == "" {
		return nil
	}
	switch {
	case filepath.IsAbs(m.At):
		return fmt.Errorf("at %s must be a folder relative to the agent's home, where the folder is mounted", m.At)
	case slices.Contains(strings.Split(filepath.ToSlash(m.At), "/"), ".."):
		return fmt.Errorf("at %s may not hold \"..\": a mount goes inside the agent's home", m.At)
	case filepath.Clean(m.At) == ".":
		return fmt.Errorf("at %s is the home itself: a mount goes inside it", m.At)
	}
	m.At = filepath.Clean(m.At)
	return nil
}

// checkTargets checks the places every tag mounts its folders at, across
// the tags: one folder goes to one place in a home, whichever tag mounts it,
// and two folders never go to the same place or one inside the other, so no
// mount hides another whatever tags an agent carries.
func checkTargets(path string, o *Orchestrator) error {
	type where struct{ tag, folder, at string }
	var all []where
	for _, name := range slices.Sorted(maps.Keys(o.Tags)) {
		for _, m := range o.Tags[name].Mounts {
			all = append(all, where{name, m.Folder, m.Target()})
		}
	}
	for i, a := range all {
		for _, b := range all[i+1:] {
			switch {
			case a.folder == b.folder && a.at != b.at:
				return fmt.Errorf("%s: tags %s and %s mount folder %s at %s and %s: a folder is mounted at one place in a home, so give both the same at", path, a.tag, b.tag, a.folder, a.at, b.at)
			case a.folder != b.folder && (within(a.at, b.at) || within(b.at, a.at)):
				return fmt.Errorf("%s: tags %s and %s mount folders %s and %s at %s and %s, and one would hide the other in a home: give one of them another at", path, a.tag, b.tag, a.folder, b.folder, a.at, b.at)
			}
		}
	}
	return nil
}

// checkMemory checks a mount's memory folder (ADR-0116 points 3 and 5): on a
// read-write mount, a path relative to it with no "..", and, as far as it
// exists, not a link out of it.
func checkMemory(m *TagMount) error {
	switch {
	case m.Mode != MountReadWrite:
		return errors.New("memory is read and written, so it is named only on a read-write mount")
	case filepath.IsAbs(m.Memory):
		return fmt.Errorf("memory %s must be a folder relative to the mount", m.Memory)
	case slices.Contains(strings.Split(filepath.ToSlash(m.Memory), "/"), ".."):
		return fmt.Errorf("memory %s may not hold \"..\": it is a folder within the mount", m.Memory)
	}
	m.Memory = filepath.Clean(m.Memory)
	real, err := filepath.EvalSymlinks(m.Folder)
	if err != nil {
		// A mount whose folder is not there yet holds no link to follow.
		return nil
	}
	// The deepest part of the memory folder that exists is where a link out
	// of the mount would be.
	at := m.hostMemoryPath()
	for at != m.Folder {
		got, err := filepath.EvalSymlinks(at)
		if err == nil {
			if !within(got, real) {
				return fmt.Errorf("memory %s leads to %s, outside the mount", m.Memory, got)
			}
			return nil
		}
		at = filepath.Dir(at)
	}
	return nil
}

// within reports whether path is dir or under it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// BundleRule is a deny or an ask on one of the bundle's tools, the older form
// of a tag's rules.
type BundleRule struct {
	Tool string `yaml:"tool"`
	// Match is a regular expression over the call's canonical input, as a
	// rule in policy.json; empty matches every call.
	Match  string      `yaml:"match"`
	Effect gate.Effect `yaml:"effect"`
}

// ErrLegacyTagPolicy is a configuration whose tag still holds deny or ask
// rules.
var ErrLegacyTagPolicy = errors.New("a tag's deny and ask rules are now danger groups on the tag (ADR-0114), both red: asked in every mode; put a refusal that must hold outright in the node's policy file")

// ErrLegacyToolTags is a configuration that still gives an upstream tool its
// tags one tool at a time: a tool is now in the bundles that list it, and
var ErrLegacyToolTags = errors.New("tags are given to a tool by the bundles under tags: that list it, not on the tool (ADR-0065)")

// checkBundles checks the tag registry against the tools the node offers.
func checkBundles(o Orchestrator) error {
	known := map[string]bool{}
	for _, u := range o.MCPUpstreams {
		for t := range u.Tools {
			known[ToolName(u.Name, t)] = true
		}
	}
	if len(o.ExecTags()) > 0 {
		known[action.ExecTool] = true
	}
	for _, name := range slices.Sorted(maps.Keys(o.Tags)) {
		b := o.Tags[name]
		at := fmt.Sprintf("tags.%s", name)
		if !namePattern.MatchString(name) {
			return fmt.Errorf("%s: a tag must be lowercase letters, digits, '-' or '_'", at)
		}
		if h := b.Hooks.Logs; h != nil {
			if !slices.Contains([]string{"info", "warn", "error"}, h.Level) || (h.Scope != "node" && h.Scope != "user") {
				return fmt.Errorf("%s.hooks.logs requires level info, warn or error and scope user or node", at)
			}
		}
		if err := core.CheckMode(b.Mode); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		carried, listed := map[string]bool{}, map[string]bool{}
		if b.Exec != nil {
			if err := checkExecScope(*b.Exec, o.Hosts); err != nil {
				return fmt.Errorf("%s.exec: %w", at, err)
			}
			carried[action.ExecTool] = true
		}
		for _, t := range b.Tools {
			switch {
			case action.LegacyExec(t):
				return fmt.Errorf("%s: tool %q was removed for the one %s tool (ADR-0074 point 5): list %s, and give a tag an exec block naming its hosts", at, t, action.ExecTool, action.ExecTool)
			case t == action.ExecTool && !known[t]:
				return fmt.Errorf("%s: tool %q reaches no host: no tag has an exec block naming one", at, t)
			case !known[t]:
				return fmt.Errorf("%s: tool %q is no tool this node offers (an upstream server's \"<server>__<tool>\", or %s)", at, t, action.ExecTool)
			}
			if listed[t] {
				return fmt.Errorf("%s: tool %q is listed twice", at, t)
			}
			listed[t], carried[t] = true, true
		}
		named := map[string]bool{}
		for _, s := range b.Skills {
			if !skills.ValidName(s) {
				return fmt.Errorf("%s: skill %q must be lowercase letters, digits and hyphens, at most 64", at, s)
			}
			if named[s] {
				return fmt.Errorf("%s: skill %q is listed twice", at, s)
			}
			named[s] = true
		}
		if len(b.Policy) > 0 {
			return fmt.Errorf("%s.policy: %w", at, ErrLegacyTagPolicy)
		}
		for _, g := range slices.Sorted(maps.Keys(b.Groups)) {
			d := b.Groups[g]
			gat := fmt.Sprintf("%s.groups.%s", at, g)
			if !namePattern.MatchString(g) {
				return fmt.Errorf("%s: a group must be lowercase letters, digits, '-' or '_'", gat)
			}
			if err := d.check(); err != nil {
				return fmt.Errorf("%s: %w", gat, err)
			}
			// a tag's group names the tag's own tools, by name, as its rules
			// did: what it carries is what it may classify
			for i, t := range d.Tools {
				if !carried[t] {
					return fmt.Errorf("%s.tools[%d]: tool %q is not one of the tag's tools", gat, i, t)
				}
			}
			for i, m := range d.Matches {
				if !carried[m.Tool] {
					return fmt.Errorf("%s.matches[%d]: tool %q is not one of the tag's tools", gat, i, m.Tool)
				}
			}
		}
	}
	return checkSSHHosts(o)
}

// SSHHosts are the ssh hosts the tags name, each address:port, with the name
// of the node key used there (ADR-0104 point 5, ADR-0163). A valid
// configuration names one key for a host; should two differ, the host is left
// out, so no key is chosen for it.
func (o Orchestrator) SSHHosts(tags []string) map[string]string {
	out, clash := map[string]string{}, map[string]bool{}
	for _, t := range tags {
		for _, h := range o.Tags[t].SSH {
			hp, err := proxy.CheckSSHHost(h.Host)
			if err != nil || h.Key == "" {
				continue
			}
			if k, ok := out[hp]; ok && k != h.Key {
				clash[hp] = true
			}
			out[hp] = h.Key
		}
	}
	for hp := range clash {
		delete(out, hp)
	}
	return out
}

// TaskAdmin reports whether the tag's bundle marks it a task-admin tag
// (ADR-0071 point 1). A tag nothing defines is not one.
func (o Orchestrator) TaskAdmin(tag string) bool { return o.Tags[tag].TaskAdmin }

// UndefinedTag returns the first of tags the tags registry does not define,
// and whether there is one (ADR-0136). Only the registry defines a tag: an
// agent, a profile or a trigger that names one does not.
func (o Orchestrator) UndefinedTag(tags []string) (string, bool) {
	for _, tag := range tags {
		if _, ok := o.Tags[tag]; !ok {
			return tag, true
		}
	}
	return "", false
}

// BundlesOf are the tags whose bundles carry the tool, sorted.
func (o Orchestrator) BundlesOf(tool string) []string {
	var out []string
	for name, b := range o.Tags {
		if slices.Contains(b.Tools, tool) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// DangerGroups are the node's danger groups (Gate.DangerGroups) and every
// tag's after them, each tag's named "<tag>/<group>" and naming its tools as
// the gate names them, by toolAction (ADR-0114). A tag's group binds every
// caller, not only the agents carrying the tag (ADR-0065 point 4), and since
// no node group name holds a '/', it never replaces one: it only adds.
func (o Orchestrator) DangerGroups(toolAction func(string) string) []gate.Group {
	out := o.Gate.DangerGroups()
	for _, tag := range slices.Sorted(maps.Keys(o.Tags)) {
		groups := o.Tags[tag].Groups
		for _, g := range slices.Sorted(maps.Keys(groups)) {
			out = append(out, groups[g].group(TagGroupName(tag, g), toolAction))
		}
	}
	return out
}

// TagGroupName is how the gate names a tag's group: by its tag and its name.
func TagGroupName(tag, group string) string { return tag + "/" + group }

// giveToolsTheirTags sets each upstream tool's tags to the bundles that carry
// it, so access reads a tool's tags as before.
func giveToolsTheirTags(o *Orchestrator) {
	for i, u := range o.MCPUpstreams {
		for t, conf := range u.Tools {
			conf.Tags = o.BundlesOf(ToolName(u.Name, t))
			o.MCPUpstreams[i].Tools[t] = conf
		}
	}
}

// TagHooks defines the streams a tag subscribes to.
type TagHooks struct {
	Logs *LogHook `yaml:"logs,omitempty"`
}

// LogHook selects a log scope and minimum severity.
type LogHook struct {
	Level string `yaml:"level" json:"level"`
	Scope string `yaml:"scope" json:"scope"`
}

// IsAdminOnly counts any nonempty Node (admin or root), so the UI shows
// the badge for either tier even without the explicit flag.
func (b Bundle) IsAdminOnly() bool {
	return b.AdminOnly || b.Node != "" || (b.Hooks.Logs != nil && b.Hooks.Logs.Scope == "node")
}
