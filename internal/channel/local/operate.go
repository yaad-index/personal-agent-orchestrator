package local

import (
	"context"
	"net/http"
	"time"
)

// QuestionJSON is an approval question waiting for the operator's answer
// (ADR-0004). It is answered at POST /v1/decisions.
type QuestionJSON struct {
	ID    string    `json:"id"`
	Agent string    `json:"agent"`
	Tool  string    `json:"tool"`
	Text  string    `json:"text"`
	Asked time.Time `json:"asked"`
}

// RecipeJSON is a recipe a temporary agent can be spawned from (ADR-0006).
type RecipeJSON struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
}

// TagJSON is a tag the node knows, as the UI offers it: one an agent or recipe
// here carries, or a grant names.
type TagJSON struct {
	Name string `json:"name"`
	// Held is whether the operator holds it: a task or trigger the operator
	// owns may carry it. The operator holds every tag (ADR-0068 point 4).
	Held bool `json:"held"`
	// Carried is whether an agent or recipe here carries it, so a task tagged
	// with it alone has something to run it.
	Carried bool `json:"carried"`
}

// BundleJSON is a tag as a capability bundle (ADR-0065): the tools it
// carries and their rules, and what here carries it. A tag nothing defines is
// listed too, with no tools: it is empty.
type BundleJSON struct {
	Name string `json:"name"`
	// Declared says the tag is defined in the configuration's tag registry.
	Declared bool       `json:"declared"`
	Tools    []string   `json:"tools"`
	Rules    []RuleJSON `json:"rules"`
	// Agents and Recipes carry the tag; Tasks are the open tasks that require it.
	Agents  []string      `json:"agents"`
	Recipes []string      `json:"recipes"`
	Tasks   []TaskRefJSON `json:"tasks"`
}

// RuleJSON is one of a bundle's deny or ask rules.
type RuleJSON struct {
	Tool   string `json:"tool"`
	Match  string `json:"match,omitempty"`
	Effect string `json:"effect"`
}

// TaskRefJSON names a task.
type TaskRefJSON struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// ChannelJSON is one of the node's channels, by name and kind, with the
// groups and named topics it serves by name: what a destination or a default
// names, as group:<name>. It never
// carries a credential, the variable that holds one, an adapter option or a
// group's platform id.
type ChannelJSON struct {
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	Groups []string `json:"groups"`
}

// WithQuestions serves the approval questions waiting on this node at
// GET /v1/questions, oldest first.
func WithQuestions(list func() []QuestionJSON) Option { return func(s *Server) { s.questions = list } }

// WithChannels serves the node's channels at GET /v1/channels.
func WithChannels(list []ChannelJSON) Option { return func(s *Server) { s.channels = list } }

// WithRecipes serves the recipes a temporary agent can be spawned from at
// GET /v1/recipes.
func WithRecipes(list func() ([]RecipeJSON, error)) Option {
	return func(s *Server) { s.recipes = list }
}

// WithTags serves the tags the node knows at GET /v1/tags, for the UI to offer
// in place of free text.
func WithTags(list func() ([]TagJSON, error)) Option {
	return func(s *Server) { s.tags = list }
}

// WithBundles serves the tags as bundles at GET /v1/bundles, for the UI's
// Tags page.
func WithBundles(list func(ctx context.Context) ([]BundleJSON, error)) Option {
	return func(s *Server) { s.bundles = list }
}

func (s *Server) registerOperate(mux *http.ServeMux) {
	if s.questions != nil {
		mux.HandleFunc("GET /v1/questions", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, s.questions())
		}))
	}
	if s.channels != nil {
		mux.HandleFunc("GET /v1/channels", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, s.channels)
		}))
	}
	if s.recipes != nil {
		mux.HandleFunc("GET /v1/recipes", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			list, err := s.recipes()
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, list)
		}))
	}
	if s.tags != nil {
		mux.HandleFunc("GET /v1/tags", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			list, err := s.tags()
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, list)
		}))
	}
	if s.bundles != nil {
		mux.HandleFunc("GET /v1/bundles", s.auth(func(w http.ResponseWriter, r *http.Request) {
			list, err := s.bundles(r.Context())
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, list)
		}))
	}
}

// Tags lists the tags the node knows.
func (c *Client) Tags(ctx context.Context) ([]TagJSON, error) {
	var out []TagJSON
	err := c.do(ctx, http.MethodGet, "/v1/tags", nil, http.StatusOK, &out)
	return out, err
}

// Questions lists the approval questions waiting on the node.
func (c *Client) Questions(ctx context.Context) ([]QuestionJSON, error) {
	var out []QuestionJSON
	err := c.do(ctx, http.MethodGet, "/v1/questions", nil, http.StatusOK, &out)
	return out, err
}

// Recipes lists the recipes a temporary agent can be spawned from.
func (c *Client) Recipes(ctx context.Context) ([]RecipeJSON, error) {
	var out []RecipeJSON
	err := c.do(ctx, http.MethodGet, "/v1/recipes", nil, http.StatusOK, &out)
	return out, err
}

// Channels lists the node's channels.
func (c *Client) Channels(ctx context.Context) ([]ChannelJSON, error) {
	var out []ChannelJSON
	err := c.do(ctx, http.MethodGet, "/v1/channels", nil, http.StatusOK, &out)
	return out, err
}

// Bundles lists the tags as bundles.
func (c *Client) Bundles(ctx context.Context) ([]BundleJSON, error) {
	var out []BundleJSON
	err := c.do(ctx, http.MethodGet, "/v1/bundles", nil, http.StatusOK, &out)
	return out, err
}
