package apitypes

// AgentModeJSON is an agent's permission mode (ADR-0094 point 6): the one
// set on the agent and the one in effect, which its tags may make narrower,
// or, with none set, decide.
type AgentModeJSON struct {
	// Set is the agent's own mode; empty for none, which is ask.
	Set string `json:"set"`
	// Mode is the mode in effect: the narrowest of Set and its tags' (point 5).
	Mode string `json:"mode"`
	// From are the tags the mode in effect is taken from where it is not the
	// agent's own; none where it is.
	From []string `json:"from,omitempty"`
	// Unconfined is set where Mode is auto or skip but the agent's session was not
	// started confined, so it is asked as in ask mode (ADR-0097 point 4).
	Unconfined bool `json:"unconfined,omitempty"`
}

// ModeChangeJSON sets an agent's mode: ask, auto, skip or plan.
type ModeChangeJSON struct {
	Mode string `json:"mode"`
}
