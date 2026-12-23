package daemon

import (
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/hostexec"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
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

// gateSettings gives the gate the settings of the configuration in effect:
// its auto-allowed risks, its ask timeout, and the node's and the tags'
// danger groups (ADR-0120 point 5).
func gateSettings(live *config.Live) func() gate.Settings { return perConfig(live, settingsOf) }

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

// sshHostsIn are the hosts an agent's ssh reaches, by the tags it carries
// now and the configuration in effect.
func sshHostsIn(o orchestrator, carried func(agent string) []string) func(agent string) []string {
	return func(agent string) []string { return o().SSHHosts(carried(agent)) }
}

// memoryIn is the memory folder tags give, by the configuration in effect.
func memoryIn(o orchestrator) func(tags []string) (string, error) {
	return func(tags []string) (string, error) { return o().MemoryFolder(tags) }
}

// taskAdminIn says whether a tag is a task-admin tag in the configuration in
// effect.
func taskAdminIn(o orchestrator) func(tag string) bool {
	return func(tag string) bool { return o().TaskAdmin(tag) }
}
