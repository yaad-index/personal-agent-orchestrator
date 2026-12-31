package apitypes

// StreamJSON binds an agent's output to a channel. An empty channel clears it.
type StreamJSON struct {
	Channel string `json:"channel"`
	// Level is the verbosity the output is rendered at; 0 keeps the node's own.
	Level int `json:"level,omitempty"`
}

// ViewJSON is a view control: pause, resume or backtrack.
type ViewJSON struct {
	Action string `json:"action"`
	// Level and Entries are for a backtrack: the level to show and how many entries.
	Level   int `json:"level,omitempty"`
	Entries int `json:"entries,omitempty"`
}
