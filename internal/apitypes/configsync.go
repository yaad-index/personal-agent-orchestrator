package apitypes

// ConfigSyncStateJSON says whether the node's configuration folder is a git
// working tree it can sync (ADR-0135), and where it stands.
type ConfigSyncStateJSON struct {
	// Git says the folder is git-sourced; the rest is empty when it is not.
	Git bool `json:"git"`
	// Commit is the commit checked out.
	Commit string `json:"commit,omitempty"`
	// Branch is the branch checked out; empty when a rollback pinned the
	// folder to a commit.
	Branch string `json:"branch,omitempty"`
}

// ConfigSyncJSON is what a sync did: the commits the folder moved from and to,
// and what the node's reload made of the move.
type ConfigSyncJSON struct {
	// Previous is the commit the folder was at.
	Previous string `json:"previous"`
	// Current is the commit it is at now.
	Current string `json:"current"`
	// Changed says the folder moved; false is "already up to date".
	Changed bool `json:"changed"`
	// Branch is the branch followed.
	Branch string `json:"branch"`
	// Pushed says the folder's own commits the remote lacked were pushed
	// first.
	Pushed bool `json:"pushed"`
	// Applied are the settings the reload put in effect.
	Applied []string `json:"applied"`
	// Notes are what the configuration's check says beside it.
	Notes []string `json:"notes"`
	// RestartOnly are the changed settings only a restart puts in effect.
	// When there are any the node did not reload: it keeps its last
	// configuration until it restarts.
	RestartOnly []string `json:"restart_only"`
	// ReloadError says why the folder moved but the node did not reload; it
	// keeps its last good configuration.
	ReloadError string `json:"reload_error,omitempty"`
}
