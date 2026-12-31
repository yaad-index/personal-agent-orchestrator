package apitypes

// AgentSessionJSON is where an agent's terminal is on this node: the tmux
// server's socket name and the agent's session on it.
type AgentSessionJSON struct {
	Socket  string `json:"socket"`
	Session string `json:"session"`
	// Pane is the window and pane selector. Older nodes omit it.
	Pane string `json:"pane,omitempty"`
}
