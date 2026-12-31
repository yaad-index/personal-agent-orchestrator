package apitypes

// StandingJSON is one standing binding (ADR-0029 points 3 and 8): a destination,
// by name, following one of an agent's streams.
type StandingJSON struct {
	Agent string `json:"agent"`
	// Stream is "stdout" or "stderr"; empty is stdout.
	Stream string `json:"stream,omitempty"`
	// To is the destination: group:<name>, private:<subject>[@<channel>] or
	// channel:local.
	To string `json:"to"`
	// Level is a stdout binding's level, a number or "log"; empty is the node's.
	Level string `json:"level,omitempty"`
	// Prefix is shown in place of the agent's name, on a stdout binding.
	Prefix string `json:"prefix,omitempty"`
	// From says where the binding was set, "config" or "runtime". It is set in a
	// listing and ignored in a request.
	From string `json:"from,omitempty"`
	// Channels are the channels a stdout binding's destination reaches now, by
	// name, none when it names no conversation. They are set in a listing and
	// ignored in a request.
	Channels []string `json:"channels,omitempty"`
}

// StandingListJSON is a listing of standing bindings.
type StandingListJSON struct {
	Bindings []StandingJSON `json:"bindings"`
}
