package apitypes

// DefaultJSON is one channel's default agent (ADR-0023 point 5).
type DefaultJSON struct {
	Channel string `json:"channel,omitempty"`
	Agent   string `json:"agent"`
	Mirror  bool   `json:"mirror,omitempty"`
}

// DefaultsJSON is every channel's default agent, and the version of the stored
// document they come from.
type DefaultsJSON struct {
	Version  uint64        `json:"version"`
	Defaults []DefaultJSON `json:"defaults"`
}

// DefaultChangeJSON is what setting or clearing a default did: the agent the
// channel had before, and the channel the agent stopped being the default of.
type DefaultChangeJSON struct {
	Channel  string `json:"channel"`
	Agent    string `json:"agent,omitempty"`
	Previous string `json:"previous,omitempty"`
	Left     string `json:"left,omitempty"`
}
