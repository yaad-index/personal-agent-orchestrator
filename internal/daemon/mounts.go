package daemon

import (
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

// tagMounts are the folders tags mount into the confined agents that carry
// them (ADR-0112), and who holds each read-write.
type tagMounts struct {
	// of gives the mounts a set of tags gives; folders are every folder any
	// tag mounts, hidden from a confined agent that carries no tag naming it.
	of      func(tags []string) []config.Mount
	folders []string
	// writer holds, by folder, the agent holding it read-write alone
	// (point 3); held holds each confined agent's mounts.
	writer map[string]string
	held   map[string][]config.Mount
	// unmount and readOnly take a mount back inside the namespaces of a
	// running agent; nil uses confine's.
	unmount, readOnly func(pid int, path string) error
}

func newTagMounts(o config.Orchestrator) *tagMounts {
	return &tagMounts{of: o.Mounts, folders: o.MountFolders(), writer: map[string]string{}, held: map[string][]config.Mount{},
		unmount: confine.Unmount, readOnly: confine.RemountReadOnly}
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
	return fmt.Errorf("agent %q carries %s, which mounts folders only into a confined agent, and it would run unconfined: confine it or drop the tag", p.Name, mountTags(ms))
}

// claim takes agent's read-write folders held alone, or none of them: a
// folder another agent holds read-write alone, or that agent would hold so
// while another holds it at all, is refused, naming who (point 3). The caller
// holds the plane's lock.
func (t *tagMounts) claim(agent string, ms []config.Mount) error {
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
	return nil
}

// release lets go of everything agent holds. The caller holds the plane's
// lock.
func (t *tagMounts) release(agent string) {
	delete(t.held, agent)
	for f, w := range t.writer {
		if w == agent {
			delete(t.writer, f)
		}
	}
}

// apply puts what a confined agent sees of the tags' folders into its spec:
// every folder hidden, and its own put back at its own path, read-write or
// read-only (points 1, 2 and 7).
func (t *tagMounts) apply(spec *confine.Spec, ms []config.Mount) {
	spec.Mask = append(spec.Mask, t.folders...)
	for _, m := range ms {
		if m.Write {
			spec.Keep = append(spec.Keep, m.Folder)
		} else {
			spec.ReadOnly = append(spec.ReadOnly, m.Folder)
		}
	}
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
	for _, m := range t.of(tags) {
		now[m.Folder] = m
	}
	var keep []config.Mount
	var changes []func(pid int) error
	for _, m := range old {
		n, still := now[m.Folder]
		switch {
		case !still:
			folder := m.Folder
			changes = append(changes, func(pid int) error { return t.unmount(pid, folder) })
		case m.Write && !n.Write:
			folder := m.Folder
			changes = append(changes, func(pid int) error { return t.readOnly(pid, folder) })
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
	raw, err := os.ReadFile(filepath.Join(dir, nsPidFile))
	if err != nil {
		return fmt.Errorf("agent %q's namespace cannot be found to take its folders back: %w", agent, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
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
	t.release(agent)
	t.held[agent] = keep
	for _, m := range keep {
		if m.Write && !m.Concurrent {
			t.writer[m.Folder] = agent
		}
	}
	return nil
}
