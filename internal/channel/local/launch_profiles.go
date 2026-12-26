package local

import (
	"context"
	"net/http"
	"net/url"
)

// LaunchProfileDetailJSON is one profile as the LaunchProfiles page shows it: the template
// its agents run on, the tags they carry and what each tag grants, the tool
// set, where their workdir comes from, and the temporary agents on this node
// spawned from it now.
type LaunchProfileDetailJSON struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// File is the profile's file, relative to the launchProfiles directory.
	File    string `json:"file"`
	Backend string `json:"backend"`
	// Account is the account a spawn draws on: the profile's own, or else its
	// template's.
	Account string `json:"account,omitempty"`
	// Command is the startup command as written, its placeholders unexpanded.
	Command string `json:"command"`
	// Format is the transcript format; Transcript is its path as written, ""
	// when the backend locates it from the workdir.
	Format     string `json:"format"`
	Transcript string `json:"transcript,omitempty"`
	// Tools is the profile's tool set, as the startup command gets it in
	// {tools}.
	Tools   []string                 `json:"tools"`
	Tags    []LaunchProfileTagJSON   `json:"tags"`
	Workdir LaunchProfileWorkdirJSON `json:"workdir"`
	Agents  []string                 `json:"agents"`
}

// LaunchProfileTagJSON is a tag a profile's agents carry, with the tools and skills
// its bundle gives. Bundle is false when no bundle is configured for it.
type LaunchProfileTagJSON struct {
	Name   string   `json:"name"`
	Bundle bool     `json:"bundle"`
	Tools  []string `json:"tools"`
	Skills []string `json:"skills"`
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

// WithRecipe serves one profile at GET /v1/launch-profiles/{name}. get returns an
// error wrapping ErrNotFound for a profile the node does not have.
func WithLaunchProfile(get func(name string) (LaunchProfileDetailJSON, error)) Option {
	return func(s *Server) { s.launchProfile = get }
}

func (s *Server) registerLaunchProfile(mux *http.ServeMux) {
	if s.launchProfile == nil {
		return
	}
	mux.HandleFunc("GET /v1/launch-profiles/{name}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		v, err := s.launchProfile(r.PathValue("name"))
		if err != nil {
			writeError(w, profileStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, v)
	}))
}

// Profile reads one profile.
func (c *Client) LaunchProfile(ctx context.Context, name string) (LaunchProfileDetailJSON, error) {
	var out LaunchProfileDetailJSON
	err := c.do(ctx, http.MethodGet, "/v1/launch-profiles/"+url.PathEscape(name), nil, http.StatusOK, &out)
	return out, err
}
