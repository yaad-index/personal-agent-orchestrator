package apitypes

// CaveatJSON is one thing pao does not enforce, as the management UI's
// caveats page lists it: a short title, what it means in one sentence, and
// what the operator can do about it.
type CaveatJSON struct {
	// Key names the caveat; it is the same wherever the caveat applies.
	Key   string `json:"key"`
	Title string `json:"title"`
	// Means is what the caveat means, in one plain sentence.
	Means string `json:"means"`
	// Remedy is what the operator can do about it.
	Remedy string `json:"remedy"`
}

// AgentCaveatsJSON is the caveats that hold for one of the node's agents now.
type AgentCaveatsJSON struct {
	Agent   string       `json:"agent"`
	Caveats []CaveatJSON `json:"caveats"`
}

// CaveatsJSON is what pao does not enforce on this node: the caveats that
// hold for every agent, and those of each agent that has one now. An agent
// with none is not listed.
type CaveatsJSON struct {
	Node   []CaveatJSON       `json:"node"`
	Agents []AgentCaveatsJSON `json:"agents"`
}
