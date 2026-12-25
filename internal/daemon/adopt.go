package daemon

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

// sessionLabel distinguishes successive agents with the same name. Only
// a digest goes into the tmux environment. Changes to ordinary startup
// options still take effect at the next explicit restart (ADR-0051).
func sessionLabel(p core.Profile, marks ...string) string {
	fields := []string{p.Name, p.User, p.Backend, p.Workdir, p.Account, p.WorkspaceID}
	if p.LoginOwner != "" {
		fields = append(fields, p.LoginOwner)
	}
	fields = append(fields, marks...)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(fields, "\x00"))))
}

// adoption is what pao found running when it started: the agents it took back
// and the sessions it has no record of (ADR-0051 point 2).
type adoption struct {
	// adopted are the agents taken back as they were: configured ones, and
	// temporary ones pao keeps a record of (ADR-0093).
	adopted []string
	// temps are the adopted agents that are temporary.
	temps []string
	// tokenless are adopted agents whose token could not be restored: their calls
	// to pao are refused until they are restarted.
	tokenless []string
	// unknown are sessions of agents pao has no record of, left running.
	unknown []string
	// why says, for each unknown session, why it was not taken back.
	why map[string]string
	// cutOff are adopted agents started confined whose network could not be
	// served again: they reach nothing until they are restarted.
	cutOff []string
	// stale are adopted agents whose link to pao's tools was a session only
	// the old process held: every adopted agent, as pao keeps no session
	// across a restart (ADR-0051 point 4).
	stale []string
}

// adopter takes back the agents whose sessions outlived the last run of pao,
// without starting them again: the configured agents, and the temporary agents
// pao keeps a record of.
type adopter struct {
	ready    func(core.Profile) bool
	sessions func(ctx context.Context) ([]string, error)
	// temps registers a recorded temporary agent again; ok is false for a
	// name with no record. Nil knows no temporary agent.
	temps interface {
		Restore(name string) (p core.Profile, ok bool, err error)
	}
	tokens interface{ Restore(agent, token string) }
	files  egress.AgentTokenFiles
	follow interface{ Follow(p core.Profile) }
	// resolve derives the transcript path an agent is followed at; nil keeps
	// the profile's own. An agent whose path cannot be resolved is left
	// running, as one pao cannot read.
	resolve func(core.Profile) (core.Profile, error)
	running func(agent string) error
	// egress serves again the network of an agent started confined; nil
	// serves none.
	egress interface {
		Adopt(p core.Profile) (bool, error)
	}
}

func (a adopter) adopt(ctx context.Context, profiles []core.Profile) (adoption, error) {
	live, err := a.sessions(ctx)
	if err != nil {
		return adoption{}, err
	}
	var out adoption
	for _, name := range live {
		var p core.Profile
		if i := slices.IndexFunc(profiles, func(p core.Profile) bool { return p.Name == name }); i >= 0 {
			p = profiles[i]
		} else {
			tp, ok, err := a.restore(name)
			if err != nil {
				// A recorded agent that cannot be taken back is left
				// running, as one pao has no record of.
				slog.Warn("a temporary agent could not be taken back, so its session is left running", "agent", name, "error", err)
			}
			if !ok {
				out.leave(name, temp.ReasonNoRecord)
				continue
			}
			p = tp
			out.temps = append(out.temps, name)
		}
		if a.resolve != nil {
			rp, err := a.resolve(p)
			if err != nil {
				slog.Warn("transcript path could not be resolved, leaving the session running without adoption", "agent", name, "error", err)
				out.leave(name, temp.ReasonNotVerified)
				continue
			}
			p = rp
		}
		if a.ready != nil && !a.ready(p) {
			slog.Warn("session readiness could not be verified, leaving it running without adoption", "agent", name)
			out.leave(name, temp.ReasonNotVerified)
			continue
		}
		if tok, err := a.files.Read(name); err == nil {
			a.tokens.Restore(name, tok)
		} else {
			out.tokenless = append(out.tokenless, name)
		}
		if a.egress != nil {
			if _, err := a.egress.Adopt(p); err != nil {
				slog.Warn("an agent started confined was taken back, but its network could not be served again", "agent", name, "error", err)
				out.cutOff = append(out.cutOff, name)
			}
		}
		a.follow.Follow(p)
		if err := a.running(name); err != nil {
			return out, fmt.Errorf("adopt %q: %w", name, err)
		}
		out.adopted = append(out.adopted, name)
		out.stale = append(out.stale, name)
	}
	slices.Sort(out.adopted)
	slices.Sort(out.temps)
	slices.Sort(out.tokenless)
	slices.Sort(out.unknown)
	slices.Sort(out.cutOff)
	slices.Sort(out.stale)
	return out, nil
}

func (a adopter) restore(name string) (core.Profile, bool, error) {
	if a.temps == nil {
		return core.Profile{}, false, nil
	}
	return a.temps.Restore(name)
}

// keep is the agents whose token files stay: the adopted agents that hold one.
func (o adoption) keep() map[string]bool {
	keep := map[string]bool{}
	for _, a := range o.adopted {
		if !slices.Contains(o.tokenless, a) {
			keep[a] = true
		}
	}
	return keep
}

// notice is what the operator is told about the start, or "" when nothing was
// taken back or found.
func (o adoption) notice() string {
	var parts []string
	if len(o.stale) > 0 {
		parts = append(parts, fmt.Sprintf("Taken back after the restart, but its link to pao's tools was held by the old process, so a harness that does not open a new one reaches none of them until it is restarted: %s. Each is marked stale in pao agents --all until it is restarted or reaches pao again.", strings.Join(o.stale, ", ")))
	}
	if len(o.tokenless) > 0 {
		parts = append(parts, fmt.Sprintf("Taken back after the restart without its token, so its calls to pao are refused until it is restarted: %s.", strings.Join(o.tokenless, ", ")))
	}
	if len(o.cutOff) > 0 {
		parts = append(parts, fmt.Sprintf("Taken back after the restart, but its network could not be served again, so it reaches nothing, its model included, until it is restarted: %s.", strings.Join(o.cutOff, ", ")))
	}
	if len(o.unknown) > 0 {
		parts = append(parts, fmt.Sprintf("Running sessions pao could not take back, left running but listed under \"Left by a restart\" on the Agents page, where each can be ended (a temporary agent from an older pao, one that could not be taken back, or a configured agent whose session could not be verified as current is one): %s. A temporary agent is ended with pao kill <name>, which harvests it; a configured agent with pao kill --no-collect <name>, which keeps its working directory in place.", strings.Join(o.unknown, ", ")))
	}
	return strings.Join(parts, "\n")
}

func (o adoption) log() {
	if len(o.adopted) > 0 {
		slog.Info("took back agents still running from before", "agents", o.adopted, "temporary", o.temps)
	}
	if len(o.tokenless) > 0 {
		slog.Warn("agents taken back without their token", "agents", o.tokenless)
	}
	if len(o.stale) > 0 {
		slog.Warn("agents taken back whose link to pao's tools may be stale until they are restarted", "agents", o.stale)
	}
	if len(o.unknown) > 0 {
		slog.Warn("running sessions pao has no record of, left running", "agents", o.unknown)
	}
}

// leave records a session left running, with why it was not taken back.
func (o *adoption) leave(name, reason string) {
	o.unknown = append(o.unknown, name)
	if o.why == nil {
		o.why = map[string]string{}
	}
	o.why[name] = reason
}
