package apitypes

// AgentTagsJSON is what an agent carries after a change of its tags, and a
// line for each change to its mounts that waits for its next restart
// (ADR-0144).
type AgentTagsJSON struct {
	Tags   []string `json:"tags"`
	Mounts []string `json:"mounts,omitempty"`
}
