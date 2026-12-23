package local

import (
	"context"
	"net/http"
)

// CaveatJSON is one thing pao does not enforce, as the management UI's
// caveats page lists it: a short title, what it means in one sentence, and
// what the operator can do about it.
type CaveatJSON struct {
	// Key names the caveat; it is the same wherever the caveat applies.
	Key   string `json:"key"`
	Title string `json:"title"`
	// Means is what the caveat means, in one plain sentence.
	Means string `json:"means"`
	// Remedy is what the operator can do about it.
	Remedy string `json:"remedy"`
}

// AgentCaveatsJSON is the caveats that hold for one of the node's agents now.
type AgentCaveatsJSON struct {
	Agent   string       `json:"agent"`
	Caveats []CaveatJSON `json:"caveats"`
}

// CaveatsJSON is what pao does not enforce on this node: the caveats that
// hold for every agent, and those of each agent that has one now. An agent
// with none is not listed.
type CaveatsJSON struct {
	Node   []CaveatJSON       `json:"node"`
	Agents []AgentCaveatsJSON `json:"agents"`
}

// WithCaveats serves what pao does not enforce on this node at GET
// /v1/caveats, as f computes it from the node's state at each call.
func WithCaveats(f func() CaveatsJSON) Option {
	return func(s *Server) { s.caveats = f }
}

func (s *Server) registerCaveats(mux *http.ServeMux) {
	if s.caveats == nil {
		return
	}
	mux.HandleFunc("GET /v1/caveats", s.auth(func(w http.ResponseWriter, _ *http.Request) {
		out := s.caveats()
		if out.Node == nil {
			out.Node = []CaveatJSON{}
		}
		if out.Agents == nil {
			out.Agents = []AgentCaveatsJSON{}
		}
		writeJSON(w, http.StatusOK, out)
	}))
}

// Caveats reads what pao does not enforce on the node.
func (c *Client) Caveats(ctx context.Context) (CaveatsJSON, error) {
	var out CaveatsJSON
	err := c.do(ctx, http.MethodGet, "/v1/caveats", nil, http.StatusOK, &out)
	return out, err
}
