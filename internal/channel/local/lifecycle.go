package local

import (
	"context"
	"net/http"
	"net/url"
)

// LifecycleAPI lets the operator start, stop and restart configured agents.
type LifecycleAPI interface {
	// Start brings the agent up if it is not running. On ErrNotReady the agent
	// exists and was not ready in time.
	Start(ctx context.Context, name string) error
	// Stop ends the agent's session; it starts again with its next message.
	Stop(ctx context.Context, name string) error
	// Restart stops the agent and starts it again.
	Restart(ctx context.Context, name string) error
}

// WithLifecycle serves the agent lifecycle routes.
func WithLifecycle(a LifecycleAPI) Option { return func(s *Server) { s.lifecycle = a } }

func (s *Server) registerLifecycle(mux *http.ServeMux) {
	if s.lifecycle == nil {
		return
	}
	mux.HandleFunc("POST /v1/agents/{name}/{action}", s.auth(s.agentAction))
	mux.HandleFunc("GET /v1/agents/{name}/session", s.auth(s.agentSession))
}

func (s *Server) agentAction(w http.ResponseWriter, r *http.Request) {
	var do func(context.Context, string) error
	switch r.PathValue("action") {
	case "start":
		if r.URL.Query().Get("wait") == "false" {
			if a, ok := s.lifecycle.(interface{ StartAsync(string) error }); ok {
				if err := a.StartAsync(r.PathValue("name")); err != nil {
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
			Resume(context.Context, string) error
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
	if err := do(r.Context(), r.PathValue("name")); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// AgentAction runs "start", "stop" or "restart" on a configured agent.
func (c *Client) AgentAction(ctx context.Context, name, action string) error {
	return c.do(ctx, http.MethodPost, "/v1/agents/"+url.PathEscape(name)+"/"+url.PathEscape(action), nil, http.StatusNoContent, nil)
}

// AgentSessionJSON is where an agent's terminal is on this node: the tmux
// server's socket name and the agent's session on it.
type AgentSessionJSON struct {
	Socket  string `json:"socket"`
	Session string `json:"session"`
	// Pane is the window and pane selector. Older nodes omit it.
	Pane string `json:"pane,omitempty"`
}

// Sessions says where an agent's terminal is, for the operator to attach to
// it. A lifecycle that has it serves GET /v1/agents/{name}/session.
type Sessions interface {
	Session(ctx context.Context, name string) (AgentSessionJSON, error)
}

func (s *Server) agentSession(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.lifecycle.(Sessions)
	if !ok {
		writeError(w, http.StatusNotFound, "this node does not say where its agents' terminals are")
		return
	}
	out, err := sess.Session(r.Context(), r.PathValue("name"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// AgentSession asks where an agent's terminal is on this node.
func (c *Client) AgentSession(ctx context.Context, name string) (AgentSessionJSON, error) {
	var out AgentSessionJSON
	err := c.do(ctx, http.MethodGet, "/v1/agents/"+url.PathEscape(name)+"/session", nil, http.StatusOK, &out)
	return out, err
}
