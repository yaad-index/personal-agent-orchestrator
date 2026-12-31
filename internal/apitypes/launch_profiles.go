package apitypes

// LaunchProfileDetailJSON describes runtime settings and the fresh workdir source.
type LaunchProfileDetailJSON struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// File is the profile's file, relative to the launchProfiles directory.
	File         string `json:"file"`
	Backend      string `json:"backend"`
	Model        string `json:"model,omitempty"`
	Account      string `json:"account,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	ShareLogin   bool   `json:"share_login,omitempty"`
	// Command is the startup command as written, its placeholders unexpanded.
	Command string `json:"command"`
	// Format is the transcript format; Transcript is its path as written, ""
	// when the backend locates it from the workdir.
	Format     string `json:"format"`
	Transcript string `json:"transcript,omitempty"`
	// Tools is the profile's tool set, as the startup command gets it in
	// {tools}.
	Tools []string `json:"tools"`

	Workdir LaunchProfileWorkdirJSON `json:"workdir"`
	Agents  []string                 `json:"agents"`
}

// LaunchProfileWorkdirJSON is where a spawned agent's workdir comes from: a git
// clone, or the names of the files pushed into it. Their contents are not
// served.
type LaunchProfileWorkdirJSON struct {
	Git   *LaunchProfileGitJSON `json:"git,omitempty"`
	Files []string              `json:"files"`
}

// LaunchProfileGitJSON is a profile's git source. Any user or password in the URL is
// replaced before it is served.
type LaunchProfileGitJSON struct {
	URL string `json:"url"`
	Ref string `json:"ref,omitempty"`
	// Dir is the directory inside the working directory it is cloned into.
	Dir string `json:"dir,omitempty"`
}
