package adminapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

// PromptsAPI lists the menu questions waiting and answers one.
type PromptsAPI interface {
	Prompts(by reach.Caller) []apitypes.PromptQuestionJSON
	// Choose answers a question: choice is an option's number, "leave" or
	// "stop". Its error is what came of the answer.
	Choose(ctx context.Context, by reach.Caller, id, choice string) error
}

// WithPrompts serves GET /v1/prompts and POST /v1/prompts/{id}.
func WithPrompts(a PromptsAPI) Option { return func(s *Server) { s.prompts = a } }

func (s *Server) registerPrompts(mux routeRegistrar) {
	if s.prompts == nil {
		return
	}
	mux.HandleFunc("GET /v1/prompts", s.auth(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.prompts.Prompts(reach.Admin))
	}))
	mux.HandleFunc("POST /v1/prompts/{id}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Choice string `json:"choice"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "the body is {\"choice\": <option number>|\"leave\"|\"stop\"}")
			return
		}
		if err := s.prompts.Choose(r.Context(), reach.Admin, r.PathValue("id"), body.Choice); err != nil {
			writeError(w, tempStatus(err), err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}
