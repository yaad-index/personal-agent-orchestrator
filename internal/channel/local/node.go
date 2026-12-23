package local

import (
	"context"
	"net/http"
)

// NodeJSON is what the node is: its name, its build and the agents it holds.
type NodeJSON struct {
	Node   string          `json:"node"`
	Build  string          `json:"build"`
	Agents []NodeAgentJSON `json:"agents"`
}

// NodeAgentJSON is one of the node's agents.
type NodeAgentJSON struct {
	// Workdir is the absolute working directory of a local configured agent.
	Workdir    string   `json:"workdir,omitempty"`
	LoginIssue string   `json:"login_issue,omitempty"`
	Name       string   `json:"name"`
	Tags       []string `json:"tags"`
	Backend    string   `json:"backend"`
	// State is "running" or "stopped".
	State string `json:"state"`
	// Temporary says the agent was spawned from a recipe (ADR-0006).
	Temporary bool `json:"temporary"`
	// User is the person the agent belongs to.
	User string `json:"user,omitempty"`
	// LaunchedBy is the subject that launched a temporary agent, as access
	// names it; it reaches the agent while the agent exists (ADR-0078).
	LaunchedBy string `json:"launched_by,omitempty"`
	// Answers names the channel a temporary agent answers in because it was
	// launched onto it (ADR-0079).
	Answers string `json:"answers,omitempty"`
	// OneOff says a task launched the agent: it has end only, and its home is
	// collected when it ends (ADR-0121 point 3).
	OneOff bool `json:"one_off,omitempty"`
	// Mode is the agent's permission mode as it stands: ask, auto, skip or plan
	// (ADR-0094 point 6).
	Mode string `json:"mode"`
	// ModeSet is the agent's own mode; empty for none, which is ask.
	ModeSet string `json:"mode_set,omitempty"`
	// ModeFrom are the tags Mode is taken from where it is not the agent's
	// own.
	ModeFrom []string `json:"mode_from,omitempty"`
	// ModeUnconfined is set where Mode is auto or skip but the agent's session was
	// not started confined, so it is asked as in ask mode.
	ModeUnconfined bool `json:"mode_unconfined,omitempty"`
	// Stale says the agent was taken back after a restart of pao and has not
	// reached pao on a new link since: until it is restarted, pao's tools may
	// be out of its reach (ADR-0051 point 4).
	Stale bool `json:"stale,omitempty"`
}

// Node reads what the node is and the agents it holds.
func (c *Client) Node(ctx context.Context) (NodeJSON, error) {
	var out NodeJSON
	err := c.do(ctx, http.MethodGet, "/v1/node", nil, http.StatusOK, &out)
	return out, err
}

// WithRestart serves POST /v1/node/restart: the node stops gracefully and starts
// again, its agents kept running (ADR-0051). restart only asks; the node stops
// after the answer is sent.
func WithRestart(restart func()) Option { return func(s *Server) { s.restart = restart } }

// WithRestartCheck makes a restart pass check first; a check that fails
// refuses the restart with its reason, and the node keeps running.
func WithRestartCheck(check func() error) Option { return func(s *Server) { s.restartCheck = check } }

// RestartNode asks the node to restart.
func (c *Client) RestartNode(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/node/restart", nil, http.StatusAccepted, nil)
}
