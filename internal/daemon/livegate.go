package daemon

import (
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/hostexec"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// orchestrator gives the node-level configuration in effect, read at each
// call, so what reads it sees a reload (ADR-0120 point 4).
type orchestrator func() config.Orchestrator

// perConfig is made from the configuration in effect, again only when a
// reload has put a new one in effect: what is made is never changed, so a
// caller that took it keeps that version to its end.
func perConfig[T any](live *config.Live, make func(config.Orchestrator) T) func() T {
	var (
		mu   sync.Mutex
		from *config.Config
		made T
	)
	return func() T {
		cfg := live.Current()
		mu.Lock()
		defer mu.Unlock()
		if cfg != from {
			from, made = cfg, make(cfg.Orchestrator)
		}
		return made
	}
}

// tempThresholds gives what flags an agent idle or unused, from the
// configuration in effect.
func tempThresholds(o orchestrator) func() registry.Thresholds {
	return func() registry.Thresholds {
		t := o().Temp
		return registry.Thresholds{UnusedAfter: t.UnusedAfter, IdleAfter: t.IdleAfter}
	}
}

// thresholdsOf reads th, the thresholds in effect; nil reads none.
func thresholdsOf(th func() registry.Thresholds) registry.Thresholds {
	if th == nil {
		return registry.Thresholds{}
	}
	return th()
}

// fixed is an orchestrator that is always o: one configuration, read as
// the live one is.
func fixed(o config.Orchestrator) orchestrator { return func() config.Orchestrator { return o } }

// version is what one gate decision and one exec run take from one
// configuration, so neither mixes two (ADR-0120 point 4).
type version struct {
	gate gate.Settings
	exec execVersion
}

// versionParts are what a version is made with beside the configuration.
type versionParts struct {
	reg      *registry.Registry
	auth     access.Authorizer
	taskTags func(agent string) ([]string, bool)
	// inEffect narrows a mode by the agent's confinement; nil for none.
	inEffect func(func(agent string) core.Mode) func(agent string) core.Mode
	standing *standingLink
	secrets  map[string]string
}

func (p versionParts) of(o config.Orchestrator) version {
	sc := newScopes(o, p.auth, p.taskTags)
	mode := modeOf(p.reg, fixed(o))
	if p.inEffect != nil {
		mode = p.inEffect(mode)
	}
	s := settingsOf(o)
	s.Mode, s.Grants, s.Standing = mode, sc, standingFor(o, p.standing, p.standing.pauseRun)
	return version{gate: s, exec: execVersion{o: o, scopes: sc, keys: grantKeys(o, p.secrets)}}
}

// settingsOf are the gate's settings of a configuration: its auto-allowed
// risks, its ask timeout, and the node's and the tags' danger groups
// (ADR-0120 point 5).
func settingsOf(o config.Orchestrator) gate.Settings {
	auto := make(map[gate.Risk]bool, len(o.Gate.AutoAllow))
	for _, r := range o.Gate.AutoAllow {
		auto[gate.Risk(r)] = true
	}
	return gate.Settings{AutoAllow: auto, AskTimeout: o.Gate.AskTimeout, Groups: o.DangerGroups(mcpsrv.ProxiedAction)}
}

// execCaps gives the exec runner the caps of the configuration in effect.
func execCaps(live *config.Live) func() hostexec.Caps {
	return func() hostexec.Caps {
		c := live.Orchestrator().Gate.Exec
		return hostexec.Caps{Timeout: c.Timeout, MaxOutput: c.MaxOutput, Concurrent: c.Concurrent}
	}
}

// sshHostsIn are the hosts an agent's ssh reaches, each with its key's name,
// by the tags it carries now and the configuration in effect.
func sshHostsIn(o orchestrator, carried func(agent string) []string) func(agent string) map[string]string {
	return func(agent string) map[string]string { return o().SSHHosts(carried(agent)) }
}

// memoryIn is the memory folder tags give, by the configuration in effect.
func memoryIn(o orchestrator) func(tags []string) (string, error) {
	return func(tags []string) (string, error) { return o().MemoryFolder(tags) }
}

// requiredIn refuses tags missing a tag one of them requires, in the
// configuration in effect (#613).
func requiredIn(o orchestrator) func(tags []string) error {
	return func(tags []string) error { return o().CheckTagsRequired(tags) }
}

// taskAdminIn says whether a tag is a task-admin tag in the configuration in
// effect.
func taskAdminIn(o orchestrator) func(tag string) bool {
	return func(tag string) bool { return o().TaskAdmin(tag) }
}
