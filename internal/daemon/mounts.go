package daemon

import (
	"fmt"
	"log/slog"
	"slices"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// mountPlane is what of the egress plane the mounts view reads and cleans.
type mountPlane interface {
	PendingMounts(agent string, tags []string) []egress.MountChange
	AnnounceMounts(agent string, tags []string) []string
	Mounted() []egress.HeldMount
	Leftovers(idle []core.Profile, live func(string) bool) []egress.Leftover
	Clean(ls []egress.Leftover) ([]egress.Leftover, error)
}

// mountView shows the folders tags mount into the agents, the changes that
// wait for an agent's next start, and what mounts left behind, and cleans
// that up (ADR-0142).
type mountView struct {
	reg   *registry.Registry
	plane mountPlane
}

// announce says, to the log, each change waiting in a running agent that
// was not said before, and returns the lines (ADR-0142).
func (v mountView) announce() []string {
	var lines []string
	for _, a := range v.reg.All() {
		if a.State != core.Running {
			continue
		}
		name := a.Profile.Name
		for _, line := range v.plane.AnnounceMounts(name, a.Profile.Tags) {
			slog.Info("tag mounts: a change waits for the agent's next restart", "agent", name, "change", line)
			lines = append(lines, line)
		}
	}
	return lines
}

// ofAgent are the folders mounted in a running agent and the lines of the
// changes waiting in it.
func (v mountView) ofAgent(agent string) ([]local.HeldMountJSON, []string) {
	m := v.held(agent)
	var lines []string
	for _, p := range m.Pending {
		lines = append(lines, p.Message)
	}
	return m.Mounts, lines
}

func (v mountView) live(agent string) bool {
	_, st, ok := v.reg.Lookup(agent)
	return ok && st != core.Stopped
}

func (v mountView) leftovers() []egress.Leftover {
	var idle []core.Profile
	for _, a := range v.reg.All() {
		if a.State == core.Stopped {
			idle = append(idle, a.Profile)
		}
	}
	return v.plane.Leftovers(idle, v.live)
}

// Mounts lists every mount, the changes waiting and the leftovers; agent,
// when set, keeps to that agent's.
func (v mountView) Mounts(agent string) local.MountsJSON {
	out := v.held(agent)
	for _, l := range v.leftovers() {
		if agent != "" && l.Agent != agent {
			continue
		}
		out.Leftovers = append(out.Leftovers, leftoverJSON(l))
	}
	return out
}

// held is what is mounted and what waits, without the leftovers.
func (v mountView) held(agent string) local.MountsJSON {
	out := local.MountsJSON{Mounts: []local.HeldMountJSON{}, Pending: []local.PendingMountJSON{}, Leftovers: []local.LeftoverJSON{}}
	for _, m := range v.plane.Mounted() {
		if agent != "" && m.Agent != agent {
			continue
		}
		mode := "ro"
		if m.Write {
			mode = "rw"
		}
		out.Mounts = append(out.Mounts, local.HeldMountJSON{Agent: m.Agent, Tags: m.Tags, Folder: m.Folder, At: m.At, Path: m.Path, Mode: mode})
	}
	for _, a := range v.reg.All() {
		if a.State != core.Running || (agent != "" && a.Profile.Name != agent) {
			continue
		}
		for _, c := range v.plane.PendingMounts(a.Profile.Name, a.Profile.Tags) {
			out.Pending = append(out.Pending, local.PendingMountJSON{Agent: a.Profile.Name, Kind: c.Kind, Tags: c.Tags, Folder: c.Folder, At: c.At, Message: c.Message(a.Profile.Name)})
		}
	}
	return out
}

// CleanMounts removes those of approved, the leftovers the operator was
// shown, that are leftovers still, and returns what it removed and why any
// could not be. One that is no longer a leftover is left alone and said; one
// that became a leftover since is not approved, so it is not removed.
func (v mountView) CleanMounts(approved []local.LeftoverJSON) (local.MountCleanJSON, error) {
	out := local.MountCleanJSON{Removed: []local.LeftoverJSON{}}
	now := v.leftovers()
	var ls []egress.Leftover
	for _, a := range approved {
		i := slices.IndexFunc(now, func(l egress.Leftover) bool { return leftoverJSON(l) == a })
		if i < 0 {
			out.Errors = append(out.Errors, fmt.Sprintf("%s of %s is no longer a leftover, so it is left alone", a.Kind, a.Agent))
			continue
		}
		ls = append(ls, now[i])
	}
	if len(ls) == 0 {
		return out, nil
	}
	done, err := v.plane.Clean(ls)
	for _, l := range done {
		slog.Info("tag mounts: a leftover was cleaned up", "agent", l.Agent, "kind", l.Kind, "folder", l.Folder, "path", l.Path)
		out.Removed = append(out.Removed, leftoverJSON(l))
	}
	if err != nil {
		out.Errors = append(out.Errors, err.Error())
	}
	return out, nil
}

func leftoverJSON(l egress.Leftover) local.LeftoverJSON {
	return local.LeftoverJSON{Kind: l.Kind, Agent: l.Agent, Folder: l.Folder, Path: l.Path}
}

// startupLeftovers reports what mounts left behind when pao starts.
func (v mountView) startupLeftovers() []egress.Leftover {
	ls := v.leftovers()
	for _, l := range ls {
		slog.Warn("tag mounts: a leftover no live agent owns; pao mounts clean removes it", "agent", l.Agent, "kind", l.Kind, "folder", l.Folder, "path", l.Path)
	}
	return ls
}
