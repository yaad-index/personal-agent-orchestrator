package local

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// TriggersAPI is the operator's control of triggers (ADR-0060): what they are,
// making and removing them, firing one by hand and resuming a paused one.
type TriggersAPI interface {
	List(ctx context.Context) ([]trigger.Trigger, error)
	Get(ctx context.Context, name string) (trigger.Trigger, error)
	// Set makes or replaces a trigger owned by the operator, with the key a
	// new call trigger is given, the one time it is shown.
	Set(ctx context.Context, t trigger.Trigger) (SetTriggerJSON, error)
	// RotateKey gives a call trigger a new key, the one time it is shown.
	RotateKey(ctx context.Context, name string) (string, error)
	// Call fires a call trigger whose key the caller holds.
	Call(ctx context.Context, name, key string, in trigger.FireInput) (task.Task, error)
	Remove(ctx context.Context, name string) error
	// Fire fires a trigger by hand, with an optional payload for its task to
	// read, and returns the task it made.
	Fire(ctx context.Context, name string, in trigger.FireInput) (task.Task, error)
	Resume(ctx context.Context, name string) (trigger.Trigger, error)
	// Accept accepts a trigger an agent set unseen, as it stands, so the
	// tasks it fires start accepted (ADR-0073 point 5).
	Accept(ctx context.Context, name string) (trigger.Trigger, error)
	// Unschedule removes a trigger's schedule and nothing else, so it stays
	// as accepted, or not, as it was.
	Unschedule(ctx context.Context, name string) (trigger.Trigger, error)
}

// SetTriggerJSON is a trigger as set, and the key a new call trigger was
// given: the one time it is shown, never stored or shown again.
type SetTriggerJSON struct {
	Trigger trigger.Trigger `json:"trigger"`
	Key     string          `json:"key,omitempty"`
}

// KeyJSON is a call trigger's new key, shown once.
type KeyJSON struct {
	Key string `json:"key"`
}

// CalledJSON answers a call that fired a trigger: the task it made.
type CalledJSON struct {
	Task string `json:"task"`
}

// FireJSON is a request to fire a trigger by hand.
type FireJSON = trigger.FireInput

// WithTriggers serves the trigger routes.
func WithTriggers(a TriggersAPI) Option { return func(s *Server) { s.triggers = a } }

func (s *Server) registerTriggers(mux *http.ServeMux) {
	if s.triggers == nil {
		return
	}
	mux.HandleFunc("GET /v1/triggers", s.auth(func(w http.ResponseWriter, r *http.Request) {
		out, err := s.triggers.List(r.Context())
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
		t, err := s.triggers.Get(r.Context(), r.PathValue("name"))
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
		out, err := s.triggers.Set(r.Context(), t)
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("DELETE /v1/triggers/{name}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		if err := s.triggers.Remove(r.Context(), r.PathValue("name")); err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /v1/triggers/{name}/fire", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req FireJSON
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "a fire request is a JSON object")
			return
		}
		t, err := s.triggers.Fire(r.Context(), r.PathValue("name"), req)
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, t)
	}))
	mux.HandleFunc("POST /v1/triggers/{name}/key", s.auth(func(w http.ResponseWriter, r *http.Request) {
		key, err := s.triggers.RotateKey(r.Context(), r.PathValue("name"))
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, KeyJSON{Key: key})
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
		writeJSON(w, http.StatusAccepted, CalledJSON{Task: t.ID})
	})
	mux.HandleFunc("POST /v1/triggers/{name}/resume", s.auth(func(w http.ResponseWriter, r *http.Request) {
		t, err := s.triggers.Resume(r.Context(), r.PathValue("name"))
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, t)
	}))
	mux.HandleFunc("POST /v1/triggers/{name}/accept", s.auth(func(w http.ResponseWriter, r *http.Request) {
		t, err := s.triggers.Accept(r.Context(), r.PathValue("name"))
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, t)
	}))
	mux.HandleFunc("POST /v1/triggers/{name}/unschedule", s.auth(func(w http.ResponseWriter, r *http.Request) {
		t, err := s.triggers.Unschedule(r.Context(), r.PathValue("name"))
		if err != nil {
			writeError(w, triggerStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, t)
	}))
}

func triggerStatus(err error) int {
	switch {
	case errors.Is(err, trigger.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, trigger.ErrPaused), errors.Is(err, trigger.ErrUnauthorized):
		return http.StatusConflict
	case errors.Is(err, ErrBadRequest), errors.Is(err, trigger.ErrInvalid), errors.Is(err, trigger.ErrForbidden), errors.Is(err, task.ErrBadRequest):
		return http.StatusBadRequest
	default:
		return tempStatus(err)
	}
}

// Triggers lists the triggers.
func (c *Client) Triggers(ctx context.Context) ([]trigger.Trigger, error) {
	var out []trigger.Trigger
	err := c.do(ctx, http.MethodGet, "/v1/triggers", nil, http.StatusOK, &out)
	return out, err
}

// Trigger reads one trigger.
func (c *Client) Trigger(ctx context.Context, name string) (trigger.Trigger, error) {
	var out trigger.Trigger
	err := c.do(ctx, http.MethodGet, "/v1/triggers/"+url.PathEscape(name), nil, http.StatusOK, &out)
	return out, err
}

// SetTrigger makes or replaces a trigger, and returns the key a new call
// trigger was given.
func (c *Client) SetTrigger(ctx context.Context, t trigger.Trigger) (SetTriggerJSON, error) {
	var out SetTriggerJSON
	err := c.do(ctx, http.MethodPut, "/v1/triggers/"+url.PathEscape(t.Name), t, http.StatusOK, &out)
	return out, err
}

// RotateTriggerKey gives a call trigger a new key.
func (c *Client) RotateTriggerKey(ctx context.Context, name string) (string, error) {
	var out KeyJSON
	err := c.do(ctx, http.MethodPost, "/v1/triggers/"+url.PathEscape(name)+"/key", nil, http.StatusOK, &out)
	return out.Key, err
}

// RemoveTrigger removes a trigger.
func (c *Client) RemoveTrigger(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/triggers/"+url.PathEscape(name), nil, http.StatusNoContent, nil)
}

// FireTrigger fires a trigger by hand and returns the task it made.
func (c *Client) FireTrigger(ctx context.Context, name string, in trigger.FireInput) (task.Task, error) {
	var out task.Task
	err := c.do(ctx, http.MethodPost, "/v1/triggers/"+url.PathEscape(name)+"/fire", in, http.StatusOK, &out)
	return out, err
}

// ResumeTrigger resumes a paused trigger.
func (c *Client) ResumeTrigger(ctx context.Context, name string) (trigger.Trigger, error) {
	var out trigger.Trigger
	err := c.do(ctx, http.MethodPost, "/v1/triggers/"+url.PathEscape(name)+"/resume", nil, http.StatusOK, &out)
	return out, err
}

// AcceptTrigger accepts a trigger an agent set unseen, as it stands.
func (c *Client) AcceptTrigger(ctx context.Context, name string) (trigger.Trigger, error) {
	var out trigger.Trigger
	err := c.do(ctx, http.MethodPost, "/v1/triggers/"+url.PathEscape(name)+"/accept", nil, http.StatusOK, &out)
	return out, err
}

// UnscheduleTrigger removes a trigger's schedule and nothing else.
func (c *Client) UnscheduleTrigger(ctx context.Context, name string) (trigger.Trigger, error) {
	var out trigger.Trigger
	err := c.do(ctx, http.MethodPost, "/v1/triggers/"+url.PathEscape(name)+"/unschedule", nil, http.StatusOK, &out)
	return out, err
}
