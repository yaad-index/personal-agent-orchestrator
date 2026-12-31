package local

import (
	"context"
	"net/http"
)

// SkillsJSON is the node's skills (ADR-0070): its own source, each person's,
// and what each local agent resolves to.
type SkillsJSON struct {
	Node   SkillSourceJSON   `json:"node"`
	Users  []SkillSourceJSON `json:"users"`
	Agents []AgentSkillsJSON `json:"agents"`
}

// SkillSourceJSON is one skills source. Owner is the person who keeps it, ""
// for the node's own. Dir is "" when there is none; Error is why it could not
// be read, and then Skills is empty.
type SkillSourceJSON struct {
	Owner  string      `json:"owner,omitempty"`
	Dir    string      `json:"dir"`
	Skills []SkillJSON `json:"skills"`
	Error  string      `json:"error,omitempty"`
}

// SkillJSON is a skill as its source's index lists it, with the tags that
// carry it.
type SkillJSON struct {
	Name        string   `json:"name"`
	File        string   `json:"file"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
}

// AgentSkillsJSON is the skills an agent resolves to, by its tags and its
// user: each from the user's own source or else the node's. Error is why they
// could not be looked up, and then Skills and Missing are empty.
type AgentSkillsJSON struct {
	Agent        string              `json:"agent"`
	User         string              `json:"user,omitempty"`
	Instructions string              `json:"instructions,omitempty"`
	Running      bool                `json:"running"`
	Skills       []ResolvedSkillJSON `json:"skills"`
	// Missing are names its tags carry that no source it looks in lists.
	Missing []string `json:"missing"`
	Error   string   `json:"error,omitempty"`
	// Delivered are the skills last delivered to it while it ran, by name;
	// nil when none were delivered since pao started or since it stopped.
	Delivered     []string          `json:"delivered"`
	DeliveredText map[string]string `json:"delivered_text,omitempty"`
	// Pending says what it resolves to now differs from what was last
	// delivered to it while it runs: a skill added, removed, or changed in
	// its description or file. pao delivers again within a minute.
	Pending bool `json:"pending"`
	// Problems are what the operator was last told of its skills, if anything.
	Problems []string `json:"problems"`
}

// ResolvedSkillJSON is one skill an agent gets. From is "user" for its user's
// own source and "node" for the node's.
type ResolvedSkillJSON struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	From        string `json:"from"`
}

// WithSkills serves the node's skills at GET /v1/skills.
func WithSkills(view func(ctx context.Context) (SkillsJSON, error)) Option {
	return func(s *Server) { s.skills = view }
}

func (s *Server) registerSkills(mux *http.ServeMux) {
	if s.skills == nil {
		return
	}
	mux.HandleFunc("GET /v1/skills", s.auth(func(w http.ResponseWriter, r *http.Request) {
		v, err := s.skills(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, v)
	}))
}

// Skills reads the node's skills.
func (c *Client) Skills(ctx context.Context) (SkillsJSON, error) {
	var out SkillsJSON
	err := c.do(ctx, http.MethodGet, "/v1/skills", nil, http.StatusOK, &out)
	return out, err
}
