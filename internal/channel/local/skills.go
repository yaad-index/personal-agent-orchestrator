package local

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// WithSkills serves the node's skills at GET /v1/skills.
func WithSkills(view func(ctx context.Context) (apitypes.SkillsJSON, error)) Option {
	return func(s *Server) { s.skills = view }
}

func (s *Server) registerSkills(mux *http.ServeMux) {
	if s.skills == nil {
		return
	}
	mux.HandleFunc("GET /v1/skills", s.auth(func(w http.ResponseWriter, r *http.Request) {
		v, err := s.skills(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, v)
	}))
}

// Skills reads the node's skills.
func (c *Client) Skills(ctx context.Context) (apitypes.SkillsJSON, error) {
	var out apitypes.SkillsJSON
	err := c.do(ctx, http.MethodGet, "/v1/skills", nil, http.StatusOK, &out)
	return out, err
}
