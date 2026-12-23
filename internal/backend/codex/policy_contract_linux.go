//go:build contract && spike

package codex

import (
	"encoding/json"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// ContractPolicy exposes only the renderer and verifier for the native
// recipe trial. It does not enable recipe admission or operator trust.
func ContractPolicy(p core.Profile, l backend.Launch) (*backend.SystemPolicy, func(json.RawMessage, string) bool, error) {
	g, err := launchGate(p, l)
	if err != nil {
		return nil, nil, err
	}
	return &backend.SystemPolicy{Path: "/etc/codex/requirements.toml", Data: g.policy()}, g.matches, nil
}
