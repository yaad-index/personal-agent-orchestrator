package upstream

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MaxFormRounds is how many forms one call may bring before pao declines the
// next (ADR-0103 point 5).
const MaxFormRounds = 3

// Form is an upstream server's confirmation form, as pao puts it to the
// operator (ADR-0103 point 3).
type Form struct {
	// Agent is the agent whose call the server asks to confirm.
	Agent string
	// Server and Tool are the upstream's name and the pao-side tool name.
	Server, Tool string
	// Args are the call's arguments, as the agent gave them.
	Args json.RawMessage
	// Message is the server's message, scrubbed.
	Message string
}

// Confirmer puts a form to the operator and says whether they allowed the
// call. Anything but an allow refuses it.
type Confirmer interface {
	Confirm(ctx context.Context, f Form) bool
}

// WithForms makes pao answer the server's confirmation forms by putting each to
// the operator through c, if the server is configured for them (ADR-0103). It
// is called before the server is used.
func (s *Server) WithForms(c Confirmer) *Server {
	s.confirm = c
	return s
}

// clientOptions are the options of the server's MCP client: an elicitation
// handler, so that pao tells the server it answers forms, only for a server
// configured for them.
func (s *Server) clientOptions() *mcp.ClientOptions {
	if s.cfg.Forms == nil {
		return nil
	}
	return &mcp.ClientOptions{ElicitationHandler: s.elicit}
}

// call is one call in flight to a server that answers forms: its time limit,
// paused while the operator is asked, and the forms it has brought.
type call struct {
	tool  string
	args  json.RawMessage
	limit time.Duration

	mu     sync.Mutex
	timer  *time.Timer
	rounds int
}

type callKey struct{}

// begin returns ctx bounded by the server's call timeout, as a limit an open
// question pauses (ADR-0103 point 7).
func (s *Server) begin(ctx context.Context, remote string, args json.RawMessage) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	c := &call{tool: remote, args: args, limit: s.timeout}
	c.timer = time.AfterFunc(s.timeout, func() { cancel(context.DeadlineExceeded) })
	return context.WithValue(ctx, callKey{}, c), func() {
		c.mu.Lock()
		c.timer.Stop()
		c.mu.Unlock()
		cancel(context.Canceled)
	}
}

// pause stops the call's time limit; it reports false once the limit has
// already run out.
func (c *call) pause() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.timer.Stop()
}

// resume gives the call its whole time limit again.
func (c *call) resume() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timer.Reset(c.limit)
}

var decline = &mcp.ElicitResult{Action: "decline"}

// elicit answers a form from the server. Only a form that came back as a
// call's own answer is answered, since only then is it known whose call it
// is: a form the server sends as a request of its own is declined (ADR-0103
// point 2), as is one pao can't answer (point 5).
func (s *Server) elicit(ctx context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
	c, _ := ctx.Value(callKey{}).(*call)
	if c == nil || req.ID.IsValid() || s.confirm == nil || req.Params == nil {
		return decline, nil
	}
	if req.Params.Mode != "" && req.Params.Mode != "form" {
		return decline, nil
	}
	field, ok := choiceField(req.Params.RequestedSchema, s.cfg.Forms.Allow, s.cfg.Forms.Deny)
	if !ok {
		return decline, nil
	}
	c.mu.Lock()
	c.rounds++
	over := c.rounds > MaxFormRounds
	c.mu.Unlock()
	if over || !c.pause() {
		return decline, nil
	}
	allowed := s.confirm.Confirm(ctx, Form{
		Agent:   AgentOf(ctx),
		Server:  s.cfg.Name,
		Tool:    s.cfg.Name + "__" + c.tool,
		Args:    c.args,
		Message: s.scrub(req.Params.Message),
	})
	c.resume()
	answer := s.cfg.Forms.Deny
	if allowed {
		answer = s.cfg.Forms.Allow
	}
	return &mcp.ElicitResult{Action: "accept", Content: map[string]any{field: answer}}, nil
}

// choiceField is the name of the form's one field, if it is a choice that
// offers both allow and deny among its values.
func choiceField(schema any, allow, deny string) (string, bool) {
	b, err := json.Marshal(schema)
	if err != nil {
		return "", false
	}
	var form struct {
		Properties map[string]struct {
			Type string   `json:"type"`
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	if json.Unmarshal(b, &form) != nil || len(form.Properties) != 1 {
		return "", false
	}
	for name, p := range form.Properties {
		if p.Type == "string" && slices.Contains(p.Enum, allow) && slices.Contains(p.Enum, deny) {
			return name, true
		}
	}
	return "", false
}
