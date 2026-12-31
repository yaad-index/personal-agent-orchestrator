package local

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Node reads what the node is and the agents it holds.
func (c *Client) Node(ctx context.Context) (apitypes.NodeJSON, error) {
	var out apitypes.NodeJSON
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
