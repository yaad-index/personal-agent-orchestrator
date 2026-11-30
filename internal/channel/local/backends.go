package local

import (
	"context"
	"net/http"
)

// BackendJSON is one backend in use on the node: the templates that run it,
// the agents running on it and the recipes that spawn onto it.
type BackendJSON struct {
	Name      string                `json:"name"`
	Templates []BackendTemplateJSON `json:"templates"`
	Agents    []BackendAgentJSON    `json:"agents"`
	Recipes   []string              `json:"recipes"`
}

// BackendTemplateJSON is a template of a backend, with its default account.
type BackendTemplateJSON struct {
	Name    string `json:"name"`
	Account string `json:"account,omitempty"`
}

// BackendAgentJSON is an agent on a backend: the template it runs on, if it
// is a configured agent here; the account it draws on; the node hosting it,
// when that is not this one; and for a temporary agent, its recipe.
type BackendAgentJSON struct {
	Name      string `json:"name"`
	Template  string `json:"template,omitempty"`
	Account   string `json:"account,omitempty"`
	Node      string `json:"node,omitempty"`
	Temporary bool   `json:"temporary"`
	Recipe    string `json:"recipe,omitempty"`
	State     string `json:"state"`
}

// WithBackends serves the backends in use at GET /v1/backends.
func WithBackends(list func() ([]BackendJSON, error)) Option {
	return func(s *Server) { s.backends = list }
}

func (s *Server) registerBackends(mux *http.ServeMux) {
	if s.backends == nil {
		return
	}
	mux.HandleFunc("GET /v1/backends", s.auth(func(w http.ResponseWriter, _ *http.Request) {
		list, err := s.backends()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, list)
	}))
}

// Backends lists the backends in use on the node.
func (c *Client) Backends(ctx context.Context) ([]BackendJSON, error) {
	var out []BackendJSON
	err := c.do(ctx, http.MethodGet, "/v1/backends", nil, http.StatusOK, &out)
	return out, err
}
