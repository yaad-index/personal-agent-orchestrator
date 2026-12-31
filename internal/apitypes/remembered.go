package apitypes

import (
	"encoding/json"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
)

// RememberedJSON is an approval the operator asked the gate to remember: the
// tool, and either the input it allows, as a regular expression, or the one
// command it allows.
type RememberedJSON struct {
	Tool  string `json:"tool"`
	Match string `json:"match,omitempty"`
	// Input is the exact input Match allows, when Match allows exactly one;
	// an approval remembers the input it was given, so it nearly always does.
	Input   string          `json:"input,omitempty"`
	Command *action.Command `json:"command,omitempty"`
	// Scope is how much of Command it allows: empty for exactly it, "any"
	// for it with any arguments (ADR-0091).
	Scope string `json:"scope,omitempty"`
}

// RememberedListJSON is the remembered approvals, in the order the gate checks
// them.
type RememberedListJSON struct {
	Rules []RememberedJSON `json:"rules"`
}

// ForgetJSON says whether taking an approval back changed anything.
type ForgetJSON struct {
	Changed bool `json:"changed"`
}

// RememberJSON is an approval to remember, as an "always" answer would: a tool
// with either the exact input it allows or the one command it allows, with
// that command's scope.
type RememberJSON struct {
	Tool    string          `json:"tool"`
	Input   json.RawMessage `json:"input,omitempty"`
	Command *action.Command `json:"command,omitempty"`
	Scope   string          `json:"scope,omitempty"`
}

// FenceJSON is one of the node's deny or ask rules: on which tool, over which
// input. Tool is the action name the gate judges a call under, as an approval
// names it. A tag carries danger groups, not rules (ADR-0114).
type FenceJSON struct {
	Tool   string `json:"tool"`
	Match  string `json:"match,omitempty"`
	Input  string `json:"input,omitempty"`
	Effect string `json:"effect"`
}

// FenceListJSON is every deny and ask rule the gate applies, from the policy
// file, in the order it checks them.
type FenceListJSON struct {
	Rules []FenceJSON `json:"rules"`
}
