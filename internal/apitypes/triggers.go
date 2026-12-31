package apitypes

import "github.com/yaad-index/personal-agent-orchestrator/internal/trigger"

// SetTriggerJSON retains Key to decode replies from older nodes.
type SetTriggerJSON struct {
	Trigger trigger.Trigger `json:"trigger"`
	Key     string          `json:"key,omitempty"`
}

// KeyJSON is a call trigger's new key, shown once.
type KeyJSON struct {
	Key string `json:"key"`
}

// CalledJSON answers a call that fired a trigger: the task it made.
type CalledJSON struct {
	Task string `json:"task"`
}

// FireJSON is a request to fire a trigger by hand.
type FireJSON = trigger.FireInput
