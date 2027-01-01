package adminapi

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// LifecycleAPI lets the operator start, stop and restart agents.
type LifecycleAPI interface {
	// Start brings the agent up if it is not running. On ErrNotReady the agent
	// exists and was not ready in time.
	Start(ctx context.Context, who access.Subject, name string) error
	// Stop ends the agent's session; it starts again with its next message.
	Stop(ctx context.Context, who access.Subject, name string) error
	// Restart stops the agent and starts it again.
	Restart(ctx context.Context, who access.Subject, name string) error
}

// WithLifecycle serves the agent lifecycle routes.
func WithLifecycle(a LifecycleAPI) Option { return func(s *Server) { s.lifecycle = a } }

func (s *Server) registerLifecycle(mux routeRegistrar) {
	if s.lifecycle == nil {
		return
	}
	mux.HandleFunc("POST /v1/agents/{name}/{action}", s.auth(s.agentAction))
	mux.HandleFunc("GET /v1/agents/{name}/session", s.auth(s.agentSession))
}

func (s *Server) agentAction(w http.ResponseWriter, r *http.Request) {
	var do func(context.Context, access.Subject, string) error
	switch r.PathValue("action") {
	case "start":
		if r.URL.Query().Get("wait") == "false" {
			if a, ok := s.lifecycle.(interface {
				StartAsync(access.Subject, string) error
			}); ok {
				if err := a.StartAsync(access.Operator, r.PathValue("name")); err != nil {
					writeError(w, tempStatus(err), err.Error())
					return
				}
				w.WriteHeader(http.StatusAccepted)
				return
			}
		}
		do = s.lifecycle.Start
	case "stop":
		do = s.lifecycle.Stop
	case "resume":
		a, ok := s.lifecycle.(interface {
			Resume(context.Context, access.Subject, string) error
		})
		if !ok {
			writeError(w, http.StatusNotFound, "resume unavailable")
			return
		}
		do = a.Resume
	case "restart":
		do = s.lifecycle.Restart
	default:
		writeError(w, http.StatusNotFound, "an agent action is start, stop or restart")
		return
	}
	if err := do(r.Context(), access.Operator, r.PathValue("name")); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Sessions says where an agent's terminal is, for the operator to attach to
// it. A lifecycle that has it serves GET /v1/agents/{name}/session.
type Sessions interface {
	Session(ctx context.Context, who access.Subject, name string) (apitypes.AgentSessionJSON, error)
}

func (s *Server) agentSession(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.lifecycle.(Sessions)
	if !ok {
		writeError(w, http.StatusNotFound, "this node does not say where its agents' terminals are")
		return
	}
	out, err := sess.Session(r.Context(), access.Operator, r.PathValue("name"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}
