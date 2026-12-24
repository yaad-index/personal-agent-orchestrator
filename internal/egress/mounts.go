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
	// unmount and readOnly take a mount back inside the namespaces of a
	// running agent; nil uses confine's.
	unmount, readOnly func(pid int, path string) error
}

// NewTagMounts tracks held folders and reads current grants on each change.
func NewTagMounts(o func() config.Orchestrator) *tagMounts {
	return &tagMounts{
		Of:      func(tags []string) []config.Mount { return o().Mounts(tags) },
		Folders: func() []string { return o().MountFolders() },
		writer:  map[string]string{}, held: map[string][]config.Mount{}, home: map[string]string{},
		unsure: map[string]bool{}, memory: map[string]string{}, shown: map[string]map[string]string{}, unmount: confine.Unmount, readOnly: confine.RemountReadOnly,
		memoryOf: func(tags []string) string {
			// Tags naming more than one memory folder do not start.
			m, _ := o().MemoryFolder(tags)
			return m
		}}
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

// refuseUnconfined is why an agent that will not be confined may not start
// carrying a mount tag (point 5): it has no namespace of its own to mount
// into, so neither the mode nor single-writer could hold.
func refuseUnconfined(p core.Profile, ms []config.Mount) error {
	if len(ms) == 0 {
		return nil
	}
	return fmt.Errorf("agent %q carries %s, which mounts folders only into a sandboxed agent, and it would run unconfined: drop unconfined or the tag", p.Name, mountTags(ms))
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
			return fmt.Errorf("folder %s is held read-write by agent %q, and one agent at a time holds it read-write: agent %q waits until it lets go", m.Folder, w, agent)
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
					return fmt.Errorf("folder %s is held read-write by agent %q, so agent %q cannot hold it read-write alone", m.Folder, other, agent)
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
	delete(t.home, agent)
	delete(t.unsure, agent)
	delete(t.memory, agent)
	delete(t.shown, agent)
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
// something is refused, as a mount over it would hide what is there.
func (t *tagMounts) apply(spec *confine.Spec, home string, ms []config.Mount) error {
	spec.Mask = append(spec.Mask, t.Folders()...)
	if len(ms) > 0 && !filepath.IsAbs(home) {
		return fmt.Errorf("it carries %s, whose folders are mounted inside an agent's home, and it has no home to mount them in", mountTags(ms))
	}
	for _, m := range ms {
		at := mountPoint(home, m)
		if err := makeMountPoint(at); err != nil {
			return fmt.Errorf("folder %s, which %s mounts, goes at %s: %w", m.Folder, strings.Join(m.Tags, ", "), at, err)
		}
		spec.Places = append(spec.Places, confine.Place{From: m.Folder, At: at, Write: m.Write})
	}
	return nil
}

// showInHidden also shows each of ms in hidden, the home the agent's sandbox
// hides behind a small empty mount, at the path its tag names under it. A
// path written from that home, such as ~/<at>, then reaches the folder, and
// is not written into the empty mount that hides the home, which has no room
// (#629). A folder whose place there is, holds or lies inside something else
// the agent sees is shown only in its own home. The caller holds the plane's
// lock.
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

// points are the places m is mounted in agent: inside its own home, and
// where it is also shown in the home its sandbox hides, if it is.
func (t *tagMounts) points(agent string, m config.Mount) []string {
	out := []string{mountPoint(t.home[agent], m)}
	if at, ok := t.shown[agent][m.Folder]; ok {
		out = append([]string{at}, out...)
	}
	return out
}

// mountPoint is where in home m is mounted.
func mountPoint(home string, m config.Mount) string {
	return filepath.Join(filepath.Clean(home), m.At)
}

// makeMountPoint makes at an empty folder, or finds it one. Anything else
// there is refused, never removed: it is the agent's.
func makeMountPoint(at string) error {
	if st, err := os.Lstat(at); err == nil && !st.IsDir() {
		return errors.New("something that is not a folder is there, and a mount would hide it: move it")
	}
	if err := os.MkdirAll(at, 0o700); err != nil {
		return err
	}
	f, err := os.Open(at)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if names, _ := f.Readdirnames(1); len(names) > 0 {
		return errors.New("the agent's own files are there, and a mount would hide them: move them")
	}
	return nil
}

// retag takes back, at once, what a running confined agent no longer holds
// now that it carries tags: a folder none of them names is unmounted, and one
// they give only read-only is made so (point 6). A folder a tag it gained
// names is mounted at its next start. dir is its egress directory. The caller
// holds the plane's lock.
func (t *tagMounts) retag(agent, dir string, tags []string) error {
	old, ok := t.held[agent]
	if !ok {
		return nil
	}
	now := map[string]config.Mount{}
	for _, m := range t.Of(tags) {
		now[m.Folder] = m
	}
	var keep []config.Mount
	var changes []func(pid int) error
	for _, m := range old {
		n, still := now[m.Folder]
		switch {
		case !still:
			for _, at := range t.points(agent, m) {
				changes = append(changes, func(pid int) error { return t.unmount(pid, at) })
			}
		case m.Write && !n.Write:
			for _, at := range t.points(agent, m) {
				changes = append(changes, func(pid int) error { return t.readOnly(pid, at) })
			}
			m.Write, m.Concurrent, m.Tags = false, false, n.Tags
			keep = append(keep, m)
		default:
			m.Tags = n.Tags
			keep = append(keep, m)
		}
		delete(now, m.Folder)
	}
	for f := range now {
		slog.Info("tag mounts: a folder a tag the agent gained names is mounted at its next start", "agent", agent, "folder", f)
	}
	if len(changes) == 0 {
		return nil
	}
	pid, err := namespacePID(dir)
	if err != nil {
		return fmt.Errorf("agent %q's namespace cannot be found to take its folders back: %w", agent, err)
	}
	var errs []error
	for _, c := range changes {
		errs = append(errs, c(pid))
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	home, unsure, memory, shown := t.home[agent], t.unsure[agent], t.memory[agent], t.shown[agent]
	t.release(agent)
	t.held[agent] = keep
	t.home[agent] = home
	kept := map[string]string{}
	for _, m := range keep {
		if at, ok := shown[m.Folder]; ok {
			kept[m.Folder] = at
		}
	}
	if len(kept) > 0 {
		t.shown[agent] = kept
	}
	if !memoryKept(memory, keep) {
		memory = ""
	}
	if memory != "" {
		t.memory[agent] = memory
	}
	if unsure {
		// What is mounted in it is still not known: a record would make it
		// known to a pao started again.
		t.unsure[agent] = true
		_ = os.Remove(filepath.Join(dir, heldFile))
	} else {
		recordHeld(agent, dir, held{Mounts: keep, Memory: memory, Shown: t.shown[agent]})
	}
	for _, m := range keep {
		if m.Write && !m.Concurrent {
			t.writer[m.Folder] = agent
		}
	}
	return nil
}

// memoryKept reports whether memory, relative to the home, is within one of
// ms mounted read-write: a memory folder whose mount was taken back, or made
// read-only, is no longer one.
func memoryKept(memory string, ms []config.Mount) bool {
	if memory == "" {
		return false
	}
	for _, m := range ms {
		if m.Write && (memory == m.At || strings.HasPrefix(memory, m.At+string(filepath.Separator))) {
			return true
		}
	}
	return false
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

// recordHeld records what is now mounted in agent after a change. A record
// that cannot be written is removed, so that a pao started again does not
// take a folder taken back as still mounted.
func recordHeld(agent, dir string, h held) {
	err := writeHeld(dir, h)
	if err == nil {
		return
	}
	slog.Warn("tag mounts: what is mounted in an agent cannot be recorded; if pao starts again while it runs, its folders are not told to it until it starts again", "agent", agent, "error", err)
	_ = os.Remove(filepath.Join(dir, heldFile))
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
