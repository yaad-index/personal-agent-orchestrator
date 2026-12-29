package local

import (
	"context"
	"net/http"
	"time"
)

// NodeJSON is what the node is: its name, its build and the agents it holds.
type NodeJSON struct {
	Node   string          `json:"node"`
	Build  string          `json:"build"`
	Agents []NodeAgentJSON `json:"agents"`
}

// AgentTaskJSON identifies the current task without its description or log.
type AgentTaskJSON struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// NodeAgentJSON is one of the node's agents.
type NodeAgentJSON struct {
	CanResume   bool           `json:"can_resume,omitempty"`
	CurrentTask *AgentTaskJSON `json:"current_task,omitempty"`
	Profile     string         `json:"profile,omitempty"`
	// Workdir is the absolute working directory of a local configured agent.
	Workdir    string   `json:"workdir,omitempty"`
	LoginIssue string   `json:"login_issue,omitempty"`
	Name       string   `json:"name"`
	Tags       []string `json:"tags"`
	Backend    string   `json:"backend"`
	// Starting is separate from State: only a ready agent can receive input.
	Starting       bool   `json:"starting,omitempty"`
	StartError     string `json:"start_error,omitempty"`
	HookReview     bool   `json:"hook_review,omitempty"`
	SessionPending bool   `json:"session_pending,omitempty"`
	// Mounts are the folders mounted in the running agent; PendingMounts a
	// line for each change to them that waits for its next restart
	// (ADR-0142).
	Mounts        []HeldMountJSON `json:"mounts,omitempty"`
	PendingMounts []string        `json:"pending_mounts,omitempty"`
	// State is "running" or "stopped".
	State        string    `json:"state"`
	Flag         string    `json:"flag"`
	LastActivity time.Time `json:"last_activity,omitzero"`
	// Temporary says the agent was spawned from a profile (ADR-0006).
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
	// BuiltinTools is what the agent has of its backend's own tools; absent
	// for a backend pao has no list of.
	BuiltinTools *BuiltinToolsJSON `json:"builtin_tools,omitempty"`
}

// BuiltinToolsJSON is what an agent, or one spawned from a profile, has of its
// backend's built-in tools, and which setting turned the rest off (ADR-0119
// point 5). It is read-only: the setting is in the template and the node's
// profile defaults.
type BuiltinToolsJSON struct {
	// On are the built-in tools it has.
	On []string `json:"on"`
	// Off are the tools turned off whole.
	Off []string `json:"off"`
	// Limited are deny rules for tools it has, such as Bash(rm *).
	Limited []string `json:"limited"`
	// Kept are tools the setting would have turned off, left on because
	// pao's own tools are reached through them.
	Kept []string `json:"kept"`
	// Form is "disable", "all" or "keep"; "" when nothing is turned off.
	Form string `json:"form"`
	// From is "own" for the template's or profile's own setting, "default"
	// for the node's profile_defaults; "" when nothing is turned off.
	From string `json:"from"`
	// Version names the backend version pao's list of its tools is from.
	Version string `json:"version"`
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
