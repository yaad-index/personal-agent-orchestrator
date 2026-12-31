package local

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// PromptsAPI lists the menu questions waiting and answers one.
type PromptsAPI interface {
	List() []apitypes.PromptQuestionJSON
	// Choose answers a question: choice is an option's number, "leave" or
	// "stop". Its error is what came of the answer.
	Choose(ctx context.Context, id, choice string) error
}

// WithPrompts serves GET /v1/prompts and POST /v1/prompts/{id}.
func WithPrompts(a PromptsAPI) Option { return func(s *Server) { s.prompts = a } }

func (s *Server) registerPrompts(mux *http.ServeMux) {
	if s.prompts == nil {
		return
	}
	mux.HandleFunc("GET /v1/prompts", s.auth(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.prompts.List())
	}))
	mux.HandleFunc("POST /v1/prompts/{id}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Choice string `json:"choice"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "the body is {\"choice\": <option number>|\"leave\"|\"stop\"}")
			return
		}
		if err := s.prompts.Choose(r.Context(), r.PathValue("id"), body.Choice); err != nil {
			writeError(w, tempStatus(err), err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}

// Prompts lists the menu questions waiting on this node.
func (c *Client) Prompts(ctx context.Context) ([]apitypes.PromptQuestionJSON, error) {
	var out []apitypes.PromptQuestionJSON
	err := c.do(ctx, http.MethodGet, "/v1/prompts", nil, http.StatusOK, &out)
	return out, err
}

// Choose answers a menu question.
func (c *Client) Choose(ctx context.Context, id, choice string) error {
	return c.do(ctx, http.MethodPost, "/v1/prompts/"+url.PathEscape(id), map[string]string{"choice": choice}, http.StatusNoContent, nil)
}
