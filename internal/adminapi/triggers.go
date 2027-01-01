package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// TriggersAPI is the operator's control of triggers (ADR-0060): what they are,
// making and removing them, firing one by hand and resuming a paused one.
type TriggersAPI interface {
	List(ctx context.Context, who access.Subject) ([]trigger.Trigger, error)
	Get(ctx context.Context, who access.Subject, name string) (trigger.Trigger, error)
	// Set writes the operator template. Only RotateKey issues a key.
	Set(ctx context.Context, who access.Subject, t trigger.Trigger) (apitypes.SetTriggerJSON, error)
	// RotateKey gives a call trigger a new key, the one time it is shown.
	RotateKey(ctx context.Context, who access.Subject, name string) (string, error)
	// Call fires a call trigger whose key the caller holds.
	Call(ctx context.Context, name, key string, in trigger.FireInput) (task.Task, error)
	Remove(ctx context.Context, who access.Subject, name string) error
	// Fire fires a trigger by hand, with an optional payload for its task to
	// read, and returns the task it made.
	Fire(ctx context.Context, who access.Subject, name string, in trigger.FireInput) (task.Task, error)
	Resume(ctx context.Context, who access.Subject, name string) (trigger.Trigger, error)
	// Accept accepts a trigger an agent set unseen, as it stands, so the
	// tasks it fires start accepted (ADR-0073 point 5).
	Accept(ctx context.Context, who access.Subject, name string) (trigger.Trigger, error)
	// Unschedule removes a trigger's schedule and nothing else, so it stays
	// as accepted, or not, as it was.
	Unschedule(ctx context.Context, who access.Subject, name string) (trigger.Trigger, error)
}

// WithTriggers serves the trigger routes.
func WithTriggers(a TriggersAPI) Option { return func(s *Server) { s.triggers = a } }

func (s *Server) registerTriggers(mux routeRegistrar) {
	if s.triggers == nil {
		return
	}
	mux.HandleFunc("GET /v1/triggers", s.auth(func(w http.ResponseWriter, r *http.Request) {
		out, err := s.triggers.List(r.Context(), access.Operator)
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		if out == nil {
			out = []trigger.Trigger{}
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("GET /v1/triggers/{name}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		t, err := s.triggers.Get(r.Context(), access.Operator, r.PathValue("name"))
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, t)
	}))
	mux.HandleFunc("PUT /v1/triggers/{name}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var t trigger.Trigger
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<17)).Decode(&t); err != nil {
			writeError(w, http.StatusBadRequest, "the body must be a trigger")
			return
		}
		if t.Name != r.PathValue("name") {
			writeError(w, http.StatusBadRequest, "the trigger's name is the one in the path")
			return
		}
		out, err := s.triggers.Set(r.Context(), access.Operator, t)
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("DELETE /v1/triggers/{name}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		if err := s.triggers.Remove(r.Context(), access.Operator, r.PathValue("name")); err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /v1/triggers/{name}/fire", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req apitypes.FireJSON
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "a fire request is a JSON object")
			return
		}
		t, err := s.triggers.Fire(r.Context(), access.Operator, r.PathValue("name"), req)
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, t)
	}))
	mux.HandleFunc("POST /v1/triggers/{name}/key", s.auth(func(w http.ResponseWriter, r *http.Request) {
		key, err := s.triggers.RotateKey(r.Context(), access.Operator, r.PathValue("name"))
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, apitypes.KeyJSON{Key: key})
	}))
	// A call trigger's own key, not the operator's token, lets an outside
	// system fire it, and that one trigger alone (ADR-0060 point 2). The body
	// is the payload, as text.
	mux.HandleFunc("POST /v1/signal/{name}", func(w http.ResponseWriter, r *http.Request) {
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || key == "" {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, trigger.MaxPayload))
		if err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("a payload is at most %d bytes", trigger.MaxPayload))
			return
		}
		t, err := s.triggers.Call(r.Context(), r.PathValue("name"), key, trigger.FireInput{Target: r.URL.Query().Get("target"), Title: r.URL.Query().Get("title"), Payload: string(body)})
		if errors.Is(err, trigger.ErrBadKey) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, apitypes.CalledJSON{Task: t.ID})
	})
	mux.HandleFunc("POST /v1/triggers/{name}/resume", s.auth(func(w http.ResponseWriter, r *http.Request) {
		t, err := s.triggers.Resume(r.Context(), access.Operator, r.PathValue("name"))
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, t)
	}))
	mux.HandleFunc("POST /v1/triggers/{name}/accept", s.auth(func(w http.ResponseWriter, r *http.Request) {
		t, err := s.triggers.Accept(r.Context(), access.Operator, r.PathValue("name"))
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, t)
	}))
	mux.HandleFunc("POST /v1/triggers/{name}/unschedule", s.auth(func(w http.ResponseWriter, r *http.Request) {
		t, err := s.triggers.Unschedule(r.Context(), access.Operator, r.PathValue("name"))
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, t)
	}))
}

func triggerStatus(err error) int {
	switch {
	case errors.Is(err, trigger.ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, trigger.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, trigger.ErrPaused), errors.Is(err, trigger.ErrUnauthorized):
		return http.StatusConflict
	case errors.Is(err, apitypes.ErrBadRequest), errors.Is(err, trigger.ErrInvalid), errors.Is(err, task.ErrBadRequest):
		return http.StatusBadRequest
	default:
		return tempStatus(err)
	}
}
