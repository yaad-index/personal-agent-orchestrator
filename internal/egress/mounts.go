package egress

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workfile"
)

// nsPidFile is where, in an agent's egress directory, its confinement writes
// the pid of its namespaces' first process.
const nsPidFile = "ns.pid"

func namespacePID(dir string) (int, error) {
	raw, err := os.ReadFile(filepath.Join(dir, nsPidFile))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(raw)))
}

// heldFile is where, in an agent's egress directory, the folders mounted in
// its namespaces are recorded, so that a pao started again while it runs
// knows what is mounted rather than what its tags now say.
const heldFile = "mounts.json"

// tagMounts are the folders tags mount into the confined agents that carry
// them (ADR-0112), and who holds each read-write.
type tagMounts struct {
	envOf         func([]string) []string
	profileMounts func(core.Profile) []config.Mount
	users         map[string]string
	// of gives the mounts a set of tags gives; folders are every folder any
	// tag mounts, hidden from a confined agent that carries no tag naming it.
	Of      func(tags []string) []config.Mount
	Folders func() []string
	// writer holds, by folder, the agent holding it read-write alone
	// (point 3); held holds each confined agent's mounts.
	writer map[string]string
	held   map[string][]config.Mount
	// home holds each confined agent's home, which its folders are mounted
	// inside (ADR-0121 point 5).
	home map[string]string
	// shown holds, by agent and then by folder, where a folder is also shown
	// in the home the agent's sandbox hides, so that a path written from that
	// home reaches it.
	shown map[string]map[string]string
	// unsure holds the agents taken back with no record of what is mounted
	// in them: they hold what their tags say, so no other agent takes a
	// folder they may hold, but what they hold is not told to them.
	unsure map[string]bool
	// memory holds each confined agent's memory folder, relative to its
	// home, as its session was started with (ADR-0116): a tag gained later
	// gives it none until its next start. memoryOf gives the one tags give.
	memory   map[string]string
	memoryOf func(tags []string) string
	// told holds, by agent, the lines of the changes waiting in it that the
	// operator was told of, so each is said once (ADR-0144).
	told map[string][]string
	// made holds, by agent, the mount points pao made for it and has not
	// removed, running or not; loaded says it was read from the ledger,
	// which keeps it across pao's restarts. Only these are ever removed: an
	// empty folder pao found there is the agent's.
	made   map[string][]madePoint
	loaded bool
}

// madeFile is where, in pao's state, the mount points pao made are recorded.
// It is beside the agents' egress directories, not in one, so that it
// outlives an agent's directory being pruned.
const madeFile = "mount-points.json"

// madePoint is a mount point pao made, and the folder it was made for.
// Dev and Ino are the device and inode of the folder pao made: a folder at
// At that is not that one, as one moved away and another made in its
// place, is not pao's, and is never removed.
type madePoint struct {
	At     string `json:"at"`
	Folder string `json:"folder"`
	Dev    uint64 `json:"dev"`
	Ino    uint64 `json:"ino"`
}

// is reports whether the folder at p.At is the one pao made there: the same
// device and inode. A point recorded without them is never one.
func (p madePoint) is() bool {
	dev, ino, ok := dirID(p.At)
	return ok && p.Ino != 0 && dev == p.Dev && ino == p.Ino
}

// NewTagMounts tracks held folders and reads current grants on each change.
func NewTagMounts(o func() config.Orchestrator) *tagMounts {
	return &tagMounts{
		envOf:   func(tags []string) []string { return o().EnvOf(tags) },
		users:   map[string]string{},
		Of:      func(tags []string) []config.Mount { return o().Mounts(tags) },
		Folders: func() []string { return o().MountFolders() },
		writer:  map[string]string{}, held: map[string][]config.Mount{}, home: map[string]string{},
		unsure: map[string]bool{}, memory: map[string]string{}, shown: map[string]map[string]string{}, told: map[string][]string{},
		made: map[string][]madePoint{},
		memoryOf: func(tags []string) string {
			// Tags naming more than one memory folder do not start.
			m, _ := o().MemoryFolder(tags)
			return m
		}}
}

func (t *tagMounts) forProfile(p core.Profile) []config.Mount {
	if t.profileMounts != nil {
		return t.profileMounts(p)
	}
	return t.Of(p.Tags)
}

func (t *tagMounts) desired(agent string, tags []string) []config.Mount {
	return t.forProfile(core.Profile{Name: agent, User: t.users[agent], Tags: tags})
}

// mountTags names the tags of ms.
func mountTags(ms []config.Mount) string {
	var out []string
	for _, m := range ms {
		for _, t := range m.Tags {
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	return strings.Join(out, ", ")
}

// launchEnv uses the same destinations as the bind plan. Outside the
// sandbox only explicitly shared writable folders can be used directly.
func (t *tagMounts) launchEnv(p core.Profile, ms []config.Mount, off bool) ([]string, error) {
	paths := config.MountPaths(ms, p.Workdir, off)
	used := map[string]bool{}
	env := t.envOf(p.Tags)
	for i, assignment := range env {
		key, value, _ := strings.Cut(assignment, "=")
		expanded, err := config.ExpandMounts(value, paths, used)
		if err != nil {
			return nil, fmt.Errorf("agent %q env %s: %w", p.Name, key, err)
		}
		env[i] = key + "=" + expanded
	}
	if off {
		for _, m := range ms {
			if m.SkillFolder {
				continue
			}
			if !used[m.At] || !m.Write || !m.Concurrent || t.memoryOf(p.Tags) != "" {
				return nil, refuseUnconfined(p, ms)
			}
		}
	}
	return env, nil
}

// refuseUnconfined is why an agent that will not be confined may not start
// carrying a mount tag (point 5): it has no namespace of its own to mount
// into, so neither the mode nor single-writer could hold.
func refuseUnconfined(p core.Profile, ms []config.Mount) error {
	if len(ms) == 0 {
		return nil
	}
	return fmt.Errorf("agent %q carries %s, which mounts folders only into a sandboxed agent, and this node runs every agent outside the sandbox: drop the tag", p.Name, mountTags(ms))
}

// claim takes agent's read-write folders held alone, or none of them: a
// folder another agent holds read-write alone, or that agent would hold so
// while another holds it at all, is refused, naming who (point 3). The caller
// holds the plane's lock. home is the agent's home, its folders' place.
func (t *tagMounts) claim(agent, home string, ms []config.Mount) error {
	for _, m := range ms {
		if !m.Write {
			continue
		}
		if w, ok := t.writer[m.Folder]; ok && w != agent {
			return fmt.Errorf("%w, and one agent at a time holds it read-write: agent %q waits until it lets go", &core.MountHeld{Folder: m.Folder, Holder: w}, agent)
		}
		if m.Concurrent {
			continue
		}
		// By name, so the holder an error names is the same every time.
		for _, other := range slices.Sorted(maps.Keys(t.held)) {
			if other == agent {
				continue
			}
			for _, om := range t.held[other] {
				if om.Folder == m.Folder && om.Write {
					return fmt.Errorf("%w, so agent %q cannot hold it read-write alone", &core.MountHeld{Folder: m.Folder, Holder: other}, agent)
				}
			}
		}
	}
	for _, m := range ms {
		if m.Write && !m.Concurrent {
			t.writer[m.Folder] = agent
		}
	}
	t.held[agent] = ms
	t.home[agent] = home
	return nil
}

// release lets go of everything agent holds. The caller holds the plane's
// lock.
func (t *tagMounts) release(agent string) {
	delete(t.held, agent)
	delete(t.users, agent)
	delete(t.home, agent)
	delete(t.unsure, agent)
	delete(t.memory, agent)
	delete(t.shown, agent)
	delete(t.told, agent)
	for f, w := range t.writer {
		if w == agent {
			delete(t.writer, f)
		}
	}
}

// apply puts what a confined agent sees of the tags' folders into its spec:
// every folder hidden at its own path, and its own mounted inside its home,
// read-write or read-only (ADR-0112 points 1, 2 and 7, ADR-0121 point 5).
// The place each goes is made in the home, empty; one already holding
// something is refused, as a mount over it would hide what is there. Those
// pao made, not found, are recorded as agent's in the ledger, so that only
// they are removed when they are no longer needed. The caller holds the
// plane's lock.
func (t *tagMounts) apply(spec *confine.Spec, agent, home, ledger string, ms []config.Mount) error {
	spec.Mask = append(spec.Mask, t.Folders()...)
	if len(ms) > 0 && !filepath.IsAbs(home) {
		return fmt.Errorf("it carries %s, whose folders are mounted inside an agent's home, and it has no home to mount them in", mountTags(ms))
	}
	t.load(ledger)
	var made []madePoint
	defer func() {
		if len(made) > 0 {
			t.made[agent] = append(t.made[agent], made...)
			t.save(ledger)
		}
	}()
	for _, m := range ms {
		at := mountPoint(home, m)
		fresh, err := makeMountPoint(at)
		if fresh {
			// One whose identity cannot be told is not recorded: pao would
			// never know it again as the folder it made, so never remove it.
			if dev, ino, ok := dirID(at); ok {
				made = append(made, madePoint{At: at, Folder: m.Folder, Dev: dev, Ino: ino})
			}
		}
		if err != nil {
			return fmt.Errorf("folder %s, which %s mounts, goes at %s: %w", m.Folder, strings.Join(m.Tags, ", "), at, err)
		}
		if err := os.MkdirAll(m.Folder, 0o700); err != nil {
			return fmt.Errorf("prepare mount source for %s: %w", strings.Join(m.Tags, ", "), err)
		}
		spec.Places = append(spec.Places, confine.Place{From: m.Folder, At: at, Write: m.Write})
	}
	return nil
}

// load reads the ledger of the mount points pao made, once. A ledger that
// cannot be read makes none known, so none is removed. The caller holds the
// plane's lock.
func (t *tagMounts) load(ledger string) {
	if t.loaded || ledger == "" {
		return
	}
	t.loaded = true
	b, err := os.ReadFile(ledger)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("tag mounts: the record of the mount points pao made cannot be read, so none is removed", "path", ledger, "error", err)
		}
		return
	}
	var made map[string][]madePoint
	if err := json.Unmarshal(b, &made); err != nil {
		slog.Warn("tag mounts: the record of the mount points pao made cannot be read, so none is removed", "path", ledger, "error", err)
		return
	}
	for a, ps := range made {
		for _, p := range ps {
			if !slices.Contains(t.made[a], p) {
				t.made[a] = append(t.made[a], p)
			}
		}
	}
}

// save writes the ledger of the mount points pao made. One not written is
// one pao does not remove later: what it leaves is an empty folder. The
// caller holds the plane's lock.
func (t *tagMounts) save(ledger string) {
	if ledger == "" {
		return
	}
	for a, ps := range t.made {
		if len(ps) == 0 {
			delete(t.made, a)
		}
	}
	b, err := json.Marshal(t.made)
	if err == nil {
		tmp := ledger + ".tmp"
		if err = os.WriteFile(tmp, b, 0o600); err == nil {
			err = os.Rename(tmp, ledger)
		}
	}
	if err != nil {
		slog.Warn("tag mounts: the record of the mount points pao made cannot be written", "path", ledger, "error", err)
	}
}

// showInHidden also exposes the tag folder at ~/<at> in the private
// session home, unless it overlaps an existing mount. The caller holds
// the plane's lock.
func (t *tagMounts) showInHidden(spec *confine.Spec, agent, hidden string, ms []config.Mount) {
	hidden = filepath.Clean(hidden)
	seen := slices.Concat(spec.Keep, spec.ReadOnly, spec.Hide)
	for _, pl := range spec.Places {
		seen = append(seen, pl.At)
	}
	shown := map[string]string{}
	for _, m := range ms {
		at := mountPoint(hidden, m)
		if at == hidden || slices.ContainsFunc(seen, func(p string) bool { return under(p, at) || under(at, p) }) {
			slog.Info("tag mounts: a folder is shown only in the agent's own home, as its place in the hidden home holds something else it sees", "agent", agent, "folder", m.Folder, "at", at)
			continue
		}
		spec.Places = append(spec.Places, confine.Place{From: m.Folder, At: at, Write: m.Write})
		shown[m.Folder] = at
		seen = append(seen, at)
	}
	if len(shown) > 0 {
		t.shown[agent] = shown
	}
}

// mountPoint is where in home m is mounted.
func mountPoint(home string, m config.Mount) string {
	return filepath.Join(filepath.Clean(home), m.At)
}

// makeMountPoint makes at an empty folder, or finds it one, and says
// whether it made it. Anything else there is refused, never removed: it is
// the agent's.
func makeMountPoint(at string) (bool, error) {
	st, err := os.Lstat(at)
	if err == nil && !st.IsDir() {
		return false, errors.New("something that is not a folder is there, and a mount would hide it: move it")
	}
	fresh := errors.Is(err, os.ErrNotExist)
	if fresh {
		if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
			return false, err
		}
		if err := os.Mkdir(at, 0o700); err != nil {
			if !errors.Is(err, os.ErrExist) {
				return false, err
			}
			fresh = false
		}
	}
	f, err := os.Open(at)
	if err != nil {
		return fresh, err
	}
	defer func() { _ = f.Close() }()
	if names, _ := f.Readdirnames(1); len(names) > 0 {
		return fresh, fmt.Errorf("the agent's own files are there, and a mount would hide them: move them (first entry %q)", names[0])
	}
	return fresh, nil
}

// held is what is mounted in an agent's namespaces, and its session's
// memory folder, as recorded for a pao started again.
type held struct {
	Mounts []config.Mount `json:"mounts"`
	Memory string         `json:"memory,omitempty"`
	// Shown is, by folder, where a folder is also shown in the home the
	// agent's sandbox hides.
	Shown map[string]string `json:"shown,omitempty"`
}

// writeHeld records in dir what is mounted in an agent's namespaces.
func writeHeld(dir string, h held) error {
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, heldFile), b, 0o600)
}

// readHeld reads the record writeHeld wrote, and whether there is one.
func readHeld(dir string) (held, bool) {
	b, err := os.ReadFile(filepath.Join(dir, heldFile))
	if err != nil {
		return held{}, false
	}
	var h held
	if err := json.Unmarshal(b, &h); err != nil {
		return held{}, false
	}
	return h, true
}

// OpenFileRoot opens an already authorized workdir or inbox for the daemon's
// file tools. Pin the namespace view before checking it so that even a
// concurrent symlink change cannot redirect a write under a bare mount point.
func (e *Plane) OpenFileRoot(agent, dir string) (*os.Root, error) {
	e.mu.Lock()
	if e.off {
		e.mu.Unlock()
		return os.OpenRoot(dir)
	}
	ms, known := e.mounts.held[agent]
	ms = slices.Clone(ms)
	ready := e.confined[agent] && known && !e.mounts.unsure[agent]
	base, inbox := e.drv.Dir, e.inbox
	e.mu.Unlock()
	if !ready {
		return nil, errors.New("agent mounts unknown, restart the agent")
	}
	if len(ms) == 0 {
		return os.OpenRoot(dir)
	}
	pid, err := namespacePID(filepath.Join(base, agent))
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(filepath.Join("/proc", strconv.Itoa(pid), "root", dir))
	if err != nil {
		return nil, err
	}
	resolved, ok := workfile.Real(filepath.Join(inbox, agent))
	if ok && resolved == dir {
		ms = nil
	}
	return checkedFileRoot(root, dir, ms)
}

func checkedFileRoot(root *os.Root, dir string, ms []config.Mount) (*os.Root, error) {
	// A stale PID or a namespace still being assembled is not enough.
	same := func(rel, host string) bool {
		got, err := root.Lstat(rel)
		if err != nil {
			return false
		}
		want, err := os.Stat(host)
		return err == nil && os.SameFile(got, want)
	}
	if !same(".", dir) {
		_ = root.Close()
		return nil, errors.New("agent file root changed")
	}

	for _, m := range ms {
		if !same(m.At, m.Folder) {
			_ = root.Close()
			return nil, fmt.Errorf("agent mount %q unavailable", m.At)
		}
	}
	return root, nil
}
