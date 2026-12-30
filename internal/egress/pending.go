package egress

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// MountChange is a change to what is mounted in a running confined agent that
// waits for its next start: its mounts are set when it starts and never change
// while it runs (ADR-0144).
type MountChange struct {
	// Kind is "add", "remove" or "mode".
	Kind string `json:"kind"`
	// Tags are the tags the change comes from: those that gave the folder,
	// for one taken away, and those that give it, for one added or changed.
	Tags []string `json:"tags"`
	// Gone says the tags were taken from the agent; otherwise the change is
	// the tags' own, from an edit to the configuration.
	Gone bool `json:"gone,omitempty"`
	// Folder is the folder; At is where in the agent's home it goes or is.
	Folder string `json:"folder"`
	At     string `json:"at"`
	// Write is the mode the folder has after the restart; for one taken
	// away, the mode it has until then.
	Write bool `json:"write"`
}

// Message is the line the operator is told of c in agent (ADR-0144).
func (c MountChange) Message(agent string) string {
	tag := tagWord(c.Tags)
	switch c.Kind {
	case "add":
		return fmt.Sprintf("%s adds %s at %s. %s is running, so the folder appears after its next restart.", tag, c.Folder, c.At, agent)
	case "mode":
		was, now := "read-only", "read-write"
		if !c.Write {
			was, now = now, was
		}
		if c.Gone {
			return fmt.Sprintf("%s removed. %s keeps %s at %s %s until its next restart, then has it %s.", wasWere(tag, c.Tags), agent, c.Folder, c.At, was, now)
		}
		return fmt.Sprintf("%s now mounts %s at %s %s. %s is running, so it keeps it %s until its next restart.", tag, c.Folder, c.At, now, agent, was)
	default:
		if c.Gone {
			return fmt.Sprintf("%s removed. %s keeps %s at %s until its next restart.", wasWere(tag, c.Tags), agent, c.Folder, c.At)
		}
		return fmt.Sprintf("%s no longer mounts %s. %s keeps it at %s until its next restart.", tag, c.Folder, agent, c.At)
	}
}

func tagWord(tags []string) string {
	if len(tags) == 1 {
		return "Tag " + tags[0]
	}
	return "Tags " + strings.Join(tags, ", ")
}

func wasWere(tag string, tags []string) string {
	if len(tags) == 1 {
		return tag + " was"
	}
	return tag + " were"
}

// pending are the changes to agent's mounts that its tags, as they now are,
// would make at its next start: what they give against what is mounted in it.
// An agent not confined here, or one with no record of what is mounted in
// it, has none known. The caller holds the plane's lock.
func (t *tagMounts) pending(agent string, tags []string) []MountChange {
	old, ok := t.held[agent]
	if !ok || t.unsure[agent] {
		return nil
	}
	now := map[string]config.Mount{}
	for _, m := range t.desired(agent, tags) {
		now[m.Folder] = m
	}
	gone := func(ts []string) []string {
		var out []string
		for _, x := range ts {
			if !slices.Contains(tags, x) {
				out = append(out, x)
			}
		}
		return out
	}
	var out []MountChange
	for _, m := range old {
		n, still := now[m.Folder]
		delete(now, m.Folder)
		switch {
		case !still || n.At != m.At:
			g := gone(m.Tags)
			c := MountChange{Kind: "remove", Tags: m.Tags, Gone: len(g) > 0, Folder: m.Folder, At: m.At, Write: m.Write}
			if c.Gone {
				c.Tags = g
			}
			out = append(out, c)
			if still {
				out = append(out, MountChange{Kind: "add", Tags: n.Tags, Folder: n.Folder, At: n.At, Write: n.Write})
			}
		case m.Write != n.Write:
			c := MountChange{Kind: "mode", Tags: n.Tags, Folder: m.Folder, At: m.At, Write: n.Write}
			if g := gone(m.Tags); len(g) > 0 && !n.Write {
				c.Tags, c.Gone = g, true
			}
			out = append(out, c)
		}
	}
	for _, f := range slices.Sorted(func(yield func(string) bool) {
		for f := range now {
			if !yield(f) {
				return
			}
		}
	}) {
		n := now[f]
		out = append(out, MountChange{Kind: "add", Tags: n.Tags, Folder: n.Folder, At: n.At, Write: n.Write})
	}
	return out
}

// PendingMounts are the changes to the confined agent named that its tags,
// as tags gives them, wait to make at its next start (ADR-0144).
func (e *Plane) PendingMounts(agent string, tags []string) []MountChange {
	if e.mounts == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.mounts.pending(agent, tags)
}

// AnnounceMounts are the lines of the changes waiting in the confined agent
// named, as tags gives them, that it was not told of before in this session:
// each change is said once, when it first waits (ADR-0144).
func (e *Plane) AnnounceMounts(agent string, tags []string) []string {
	if e.mounts == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.mounts.held[agent]; !ok {
		return nil
	}
	var now, out []string
	for _, c := range e.mounts.pending(agent, tags) {
		line := c.Message(agent)
		now = append(now, line)
		if !slices.Contains(e.mounts.told[agent], line) {
			out = append(out, line)
		}
	}
	e.mounts.told[agent] = now
	return out
}

// HeldMount is a folder mounted in a running confined agent.
type HeldMount struct {
	Agent  string
	Folder string
	// At is where in its home it is, relative to the home; Path is where
	// that is.
	At   string
	Path string
	Tags []string
	// Write says it is mounted read-write.
	Write bool
}

// Mounted are the folders mounted in the confined agents here, by agent and
// then by folder. An agent with no record of what is mounted in it is not
// listed: what it holds is not known.
func (e *Plane) Mounted() []HeldMount {
	if e.mounts == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []HeldMount
	for _, a := range slices.Sorted(func(yield func(string) bool) {
		for a := range e.mounts.held {
			if !yield(a) {
				return
			}
		}
	}) {
		if e.mounts.unsure[a] {
			continue
		}
		for _, m := range e.mounts.held[a] {
			out = append(out, HeldMount{Agent: a, Folder: m.Folder, At: m.At, Path: mountPoint(e.mounts.home[a], m), Tags: slices.Clone(m.Tags), Write: m.Write})
		}
	}
	return out
}

// Leftover is something a mount left behind that no live agent owns.
type Leftover struct {
	// Kind is "mount point", an empty folder pao made in an agent's home for
	// a mount; "record", pao's record of what was mounted in an agent; or
	// "hold", a folder still held for an agent that no longer runs.
	Kind   string `json:"kind"`
	Agent  string `json:"agent"`
	Folder string `json:"folder,omitempty"`
	// Path is the mount point or the record; empty for a hold.
	Path string `json:"path,omitempty"`
}

// Leftovers are what mounts left behind that no live agent owns: an empty
// mount point pao made, as its ledger says, for an agent that holds no mounts
// now and, as live says, is not running; the record of what was mounted in
// an agent no longer confined here; and a folder held for an agent that is
// neither confined here nor running. An empty folder pao did not make is the
// agent's, and nothing a folder holds is a leftover.
func (e *Plane) Leftovers(live func(agent string) bool) []Leftover {
	if e.mounts == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []Leftover
	for _, a := range slices.Sorted(maps.Keys(e.mounts.held)) {
		if !live(a) && !e.confined[a] {
			for _, m := range e.mounts.held[a] {
				out = append(out, Leftover{Kind: "hold", Agent: a, Folder: m.Folder})
			}
		}
	}
	e.mounts.load(e.ledger())
	stale := false
	for _, a := range slices.Sorted(maps.Keys(e.mounts.made)) {
		if _, ok := e.mounts.held[a]; ok || live(a) {
			continue
		}
		var kept []madePoint
		for _, p := range e.mounts.made[a] {
			// A folder there now that is not the one pao made, or none, is
			// not pao's: its record is retired.
			if !p.is() {
				stale = true
				continue
			}
			kept = append(kept, p)
			if emptyDir(p.At) && !e.mounts.claimed("", p.At) {
				out = append(out, Leftover{Kind: "mount point", Agent: a, Folder: p.Folder, Path: p.At})
			}
		}
		e.mounts.made[a] = kept
	}
	if stale {
		e.mounts.save(e.ledger())
	}
	if ents, err := os.ReadDir(e.drv.Dir); err == nil {
		for _, ent := range ents {
			if _, ok := e.mounts.held[ent.Name()]; ok || !ent.IsDir() {
				continue
			}
			rec := filepath.Join(e.drv.Dir, ent.Name(), heldFile)
			if _, err := os.Lstat(rec); err == nil {
				out = append(out, Leftover{Kind: "record", Agent: ent.Name(), Path: rec})
			}
		}
	}
	return out
}

// ledger is the file that records the mount points pao made.
func (e *Plane) ledger() string {
	if e.drv == nil || e.drv.Dir == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(filepath.Clean(e.drv.Dir)), madeFile)
}

// Clean removes ls, as Leftovers gave them: a mount point only while it is
// still the empty folder pao made, by device and inode, never what is in
// one; a record; a hold, let go. It
// returns those it removed, and why any could not be.
func (e *Plane) Clean(ls []Leftover) ([]Leftover, error) {
	if e.mounts == nil {
		return nil, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var done []Leftover
	var errs []error
	for _, l := range ls {
		switch l.Kind {
		case "hold":
			if _, ok := e.mounts.held[l.Agent]; ok && !e.confined[l.Agent] {
				e.mounts.release(l.Agent)
			}
			done = append(done, l)
		case "mount point":
			// A start may have claimed it since Leftovers: its mount point
			// is made empty under this lock and bound after, so an agent
			// that holds it, or any whose mount goes there, keeps it.
			if e.mounts.claimed(l.Agent, l.Path) {
				errs = append(errs, fmt.Errorf("%s now belongs to a starting agent, so it is left alone", l.Path))
				continue
			}
			e.mounts.load(e.ledger())
			i := slices.IndexFunc(e.mounts.made[l.Agent], func(p madePoint) bool { return p.At == l.Path })
			if i < 0 {
				errs = append(errs, fmt.Errorf("%s is not a mount point pao made, so it is left alone", l.Path))
				continue
			}
			if !e.mounts.made[l.Agent][i].is() {
				e.mounts.made[l.Agent] = slices.Delete(e.mounts.made[l.Agent], i, i+1)
				e.mounts.save(e.ledger())
				errs = append(errs, fmt.Errorf("%s is no longer the folder pao made there, so it is left alone", l.Path))
				continue
			}
			if !emptyDir(l.Path) {
				errs = append(errs, fmt.Errorf("%s is no longer an empty folder, so it is left alone", l.Path))
				continue
			}
			if err := removeDir(l.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
				continue
			}
			e.mounts.made[l.Agent] = slices.Delete(e.mounts.made[l.Agent], i, i+1)
			e.mounts.save(e.ledger())
			done = append(done, l)
		case "record":
			if _, ok := e.mounts.held[l.Agent]; ok || filepath.Base(l.Path) != heldFile || filepath.Dir(filepath.Dir(l.Path)) != filepath.Clean(e.drv.Dir) {
				continue
			}
			if err := os.Remove(l.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
				continue
			}
			done = append(done, l)
		}
	}
	return done, errors.Join(errs...)
}

// claimed reports whether agent holds mounts now, or path is where a mount
// some agent holds goes. The caller holds the plane's lock.
func (t *tagMounts) claimed(agent, path string) bool {
	if _, ok := t.held[agent]; ok {
		return true
	}
	path = filepath.Clean(path)
	for a, ms := range t.held {
		if !filepath.IsAbs(t.home[a]) {
			continue
		}
		for _, m := range ms {
			if mountPoint(t.home[a], m) == path {
				return true
			}
		}
	}
	return false
}

// emptyDir reports whether path is a folder, not a link, with nothing in it.
func emptyDir(path string) bool {
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	names, err := f.Readdirnames(1)
	return len(names) == 0 && errors.Is(err, io.EOF)
}

// releaseMounts lets go of everything agent holds and removes the mount
// points pao made for it, as its ledger says, each only while it is the
// very folder pao made, by device and inode, empty, and no other agent's
// mount goes at it. An empty folder pao found
// there is the agent's and is kept. A mount point with something in it is
// the agent's from then on, so it is no longer recorded. The bind itself
// ends with the agent's namespaces. The caller holds the plane's lock.
func (t *tagMounts) releaseMounts(agent, ledger string) {
	t.release(agent)
	t.load(ledger)
	ps := t.made[agent]
	if len(ps) == 0 {
		return
	}
	var kept []madePoint
	for _, p := range ps {
		switch {
		case t.claimed("", p.At):
			kept = append(kept, p)
		case !p.is():
			// Not the folder pao made there, or none: it is not pao's.
		case emptyDir(p.At):
			if err := removeDir(p.At); err != nil && !errors.Is(err, fs.ErrNotExist) {
				kept = append(kept, p)
			}
		}
	}
	t.made[agent] = kept
	t.save(ledger)
}
