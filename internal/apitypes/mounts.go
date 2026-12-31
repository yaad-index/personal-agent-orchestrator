package apitypes

// HeldMountJSON is a folder mounted in a running agent.
type HeldMountJSON struct {
	Agent  string   `json:"agent"`
	Tags   []string `json:"tags"`
	Folder string   `json:"folder"`
	// At is where in the agent's home it is, relative to the home; Path is
	// where that is.
	At   string `json:"at"`
	Path string `json:"path"`
	// Mode is "rw" or "ro".
	Mode string `json:"mode"`
}

// PendingMountJSON is a change to a running agent's mounts that waits for its
// next restart (ADR-0144).
type PendingMountJSON struct {
	Agent string `json:"agent"`
	// Kind is "add", "remove" or "mode".
	Kind    string   `json:"kind"`
	Tags    []string `json:"tags"`
	Folder  string   `json:"folder"`
	At      string   `json:"at"`
	Message string   `json:"message"`
}

// LeftoverJSON is something a mount left behind that no live agent owns.
type LeftoverJSON struct {
	// Kind is "mount point", "record" or "hold".
	Kind   string `json:"kind"`
	Agent  string `json:"agent"`
	Folder string `json:"folder,omitempty"`
	Path   string `json:"path,omitempty"`
}

// MountsJSON is every mount, the changes waiting and the leftovers.
type MountsJSON struct {
	Mounts    []HeldMountJSON    `json:"mounts"`
	Pending   []PendingMountJSON `json:"pending"`
	Leftovers []LeftoverJSON     `json:"leftovers"`
}

// MountCleanRequestJSON is the leftovers the operator was shown and approved
// removing: a clean removes only those, and only while each still is one.
type MountCleanRequestJSON struct {
	Leftovers []LeftoverJSON `json:"leftovers"`
}

// MountCleanJSON is what a clean removed, and why anything could not be.
type MountCleanJSON struct {
	Removed []LeftoverJSON `json:"removed"`
	Errors  []string       `json:"errors,omitempty"`
}
