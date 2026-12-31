package apitypes

// ReloadJSON is what a reload did (ADR-0120 point 6): the settings it put in
// effect, and the notes the configuration's check makes beside it.
type ReloadJSON struct {
	// Applied are the settings the reload changed; empty when the file changed
	// nothing.
	Applied []string `json:"applied"`
	// Notes are what the configuration's check says beside it.
	Notes []string `json:"notes"`
	// Mounts are the changes to running agents' mounts the reload made that
	// wait for each agent's next restart, a line each (ADR-0144).
	Mounts []string `json:"mounts,omitempty"`
}
