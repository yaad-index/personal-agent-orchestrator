package daemon

import (
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/hostexec"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
)

// gateSettings gives the gate the settings of the configuration in effect:
// its auto-allowed risks, its ask timeout, and the node's and the tags'
// danger groups (ADR-0120 point 5). They are made again only when a reload
// has put a new configuration in effect.
func gateSettings(live *config.Live) func() gate.Settings {
	var (
		mu   sync.Mutex
		from *config.Config
		made gate.Settings
	)
	return func() gate.Settings {
		cfg := live.Current()
		mu.Lock()
		defer mu.Unlock()
		if cfg != from {
			from, made = cfg, settingsOf(cfg.Orchestrator)
		}
		return made
	}
}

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
