package apitypes

// WatchLineJSON is one line of a watch: an entry of an agent's output, rendered.
type WatchLineJSON struct {
	// Time is RFC 3339, empty when the entry has none.
	Time string `json:"time,omitempty"`
	Text string `json:"text"`
	// History is true for the recent past sent first, false for output that arrived
	// after the watch began.
	History bool `json:"history,omitempty"`
}
