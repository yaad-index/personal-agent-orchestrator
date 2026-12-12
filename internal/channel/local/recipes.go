package local

import (
	"context"
	"net/http"
	"net/url"
)

// RecipeDetailJSON is one recipe as the Recipes page shows it: the template
// its agents run on, the tags they carry and what each tag grants, the tool
// set, where their workdir comes from, and the temporary agents on this node
// spawned from it now.
type RecipeDetailJSON struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// File is the recipe's file, relative to the recipes directory.
	File    string `json:"file"`
	Backend string `json:"backend"`
	// Account is the account a spawn draws on: the recipe's own, or else its
	// template's.
	Account string `json:"account,omitempty"`
	// Command is the startup command as written, its placeholders unexpanded.
	Command string `json:"command"`
	// Format is the transcript format; Transcript is its path as written, ""
	// when the backend locates it from the workdir.
	Format     string `json:"format"`
	Transcript string `json:"transcript,omitempty"`
	// Tools is the recipe's tool set, as the startup command gets it in
	// {tools}.
	Tools   []string          `json:"tools"`
	Tags    []RecipeTagJSON   `json:"tags"`
	Workdir RecipeWorkdirJSON `json:"workdir"`
	Agents  []string          `json:"agents"`
}

// RecipeTagJSON is a tag a recipe's agents carry, with the tools and skills
// its bundle gives. Bundle is false when no bundle is configured for it.
type RecipeTagJSON struct {
	Name   string   `json:"name"`
	Bundle bool     `json:"bundle"`
	Tools  []string `json:"tools"`
	Skills []string `json:"skills"`
}

// RecipeWorkdirJSON is where a spawned agent's workdir comes from: a git
// clone, or the names of the files pushed into it. Their contents are not
// served.
type RecipeWorkdirJSON struct {
	Git   *RecipeGitJSON `json:"git,omitempty"`
	Files []string       `json:"files"`
}

// RecipeGitJSON is a recipe's git source. Any user or password in the URL is
// replaced before it is served.
type RecipeGitJSON struct {
	URL string `json:"url"`
	Ref string `json:"ref,omitempty"`
	// Dir is the directory inside the working directory it is cloned into.
	Dir string `json:"dir,omitempty"`
}

// WithRecipe serves one recipe at GET /v1/recipes/{name}. get returns an
// error wrapping ErrNotFound for a recipe the node does not have.
func WithRecipe(get func(name string) (RecipeDetailJSON, error)) Option {
	return func(s *Server) { s.recipe = get }
}

func (s *Server) registerRecipe(mux *http.ServeMux) {
	if s.recipe == nil {
		return
	}
	mux.HandleFunc("GET /v1/recipes/{name}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		v, err := s.recipe(r.PathValue("name"))
		if err != nil {
			writeError(w, profileStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, v)
	}))
}

// Recipe reads one recipe.
func (c *Client) Recipe(ctx context.Context, name string) (RecipeDetailJSON, error) {
	var out RecipeDetailJSON
	err := c.do(ctx, http.MethodGet, "/v1/recipes/"+url.PathEscape(name), nil, http.StatusOK, &out)
	return out, err
}
