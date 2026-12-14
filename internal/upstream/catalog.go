package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// Catalog is the tools of every upstream server pao reaches. Each server's tools
// are listed from it once, on first need, and kept; a server that could not be
// listed offers nothing and is tried again on a later need, at most once per
// retry interval, so a server that is down does not hold up every listing. It is
// safe for concurrent use.
type Catalog struct {
	entries []*entry
	byName  map[string]offered
	// Handles is the handle a per-agent server is told an agent by (ADR-0100
	// point 4). Without it no per-agent server is used.
	Handles func(agent string) (string, error)
	// ListTimeout bounds listing one server's tools; Retry is how long after a
	// failed listing a server is left alone. Zero means the default.
	ListTimeout time.Duration
	Retry       time.Duration
	now         func() time.Time
}

// Defaults for a Catalog.
const (
	DefaultListTimeout = 10 * time.Second
	DefaultRetry       = 30 * time.Second
)

type offered struct {
	entry  *entry
	remote string
}

type entry struct {
	srv *Server

	mu      sync.Mutex
	listed  bool
	tools   []Tool
	lastTry time.Time
}

// NewCatalog returns the catalog of servers. Nothing is listed until it is used.
func NewCatalog(servers ...*Server) *Catalog {
	c := &Catalog{byName: map[string]offered{}, now: time.Now}
	for _, s := range servers {
		e := &entry{srv: s}
		c.entries = append(c.entries, e)
		for remote := range s.cfg.Tools {
			c.byName[config.ToolName(s.cfg.Name, remote)] = offered{entry: e, remote: remote}
		}
	}
	return c
}

// agentKey carries the name of the agent pao acts for.
type agentKey struct{}

// WithAgent is ctx carrying the agent pao acts for: the authenticated agent
// whose access reached the tool, never anything the agent said (ADR-0100 point 3).
func WithAgent(ctx context.Context, agent string) context.Context {
	return context.WithValue(ctx, agentKey{}, agent)
}

// AgentOf is the agent ctx carries, or "" for none.
func AgentOf(ctx context.Context) string {
	a, _ := ctx.Value(agentKey{}).(string)
	return a
}

// forAgent is ctx carrying the handle s is told the agent of ctx by, for a
// per-agent server; for any other server it is ctx unchanged.
func (c *Catalog) forAgent(ctx context.Context, s *Server) (context.Context, error) {
	if !s.PerAgent() {
		return ctx, nil
	}
	agent := AgentOf(ctx)
	if agent == "" || c.Handles == nil {
		return nil, fmt.Errorf("upstream %q: %w", s.Name(), ErrNoAgent)
	}
	h, err := c.Handles(agent)
	if err != nil {
		return nil, fmt.Errorf("upstream %q: %w", s.Name(), err)
	}
	return withHandle(ctx, h), nil
}

// Tools lists the tools on offer from every server that could be listed, server
// by server in configuration order. A per-agent server is listed through the
// session of the agent of ctx, so it is listed once some agent asks.
func (c *Catalog) Tools(ctx context.Context) []Tool {
	lists := make([][]Tool, len(c.entries))
	var wg sync.WaitGroup
	for i, e := range c.entries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lists[i] = c.list(ctx, e)
		}()
	}
	wg.Wait()
	var out []Tool
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

func (c *Catalog) list(ctx context.Context, e *entry) []Tool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.listed {
		return e.tools
	}
	// a per-agent server cannot be listed for no agent, and that is no failure
	actx, err := c.forAgent(ctx, e.srv)
	if err != nil {
		if !errors.Is(err, ErrNoAgent) {
			slog.Warn("an upstream server's tools could not be listed; it offers none until it can be", "upstream", e.srv.Name(), "error", err)
		}
		return nil
	}
	ctx = actx
	retry := c.Retry
	if retry == 0 {
		retry = DefaultRetry
	}
	if !e.lastTry.IsZero() && c.now().Sub(e.lastTry) < retry {
		return nil
	}
	e.lastTry = c.now()
	timeout := c.ListTimeout
	if timeout == 0 {
		timeout = DefaultListTimeout
	}
	// The listing serves every later caller, so one caller giving up does not
	// cut it short; the timeout bounds it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	tools, missing, err := e.srv.Tools(ctx)
	if err != nil {
		slog.Warn("an upstream server's tools could not be listed; it offers none until it can be", "upstream", e.srv.Name(), "error", err)
		return nil
	}
	if len(missing) > 0 {
		slog.Warn("configured upstream tools are not offered: the server does not have them, or not with an object input schema", "upstream", e.srv.Name(), "tools", missing)
	}
	e.listed, e.tools = true, tools
	return tools
}

// Call calls the tool of that pao-side name with args, once.
func (c *Catalog) Call(ctx context.Context, name string, args json.RawMessage) (*mcp.CallToolResult, error) {
	o, ok := c.byName[name]
	if !ok {
		return nil, fmt.Errorf("tool %q: %w", name, ErrNotOffered)
	}
	var a any
	if len(args) > 0 {
		a = args
	}
	ctx, err := c.forAgent(ctx, o.entry.srv)
	if err != nil {
		return nil, err
	}
	return o.entry.srv.Call(ctx, o.remote, a)
}

// Forget ends the agent's session on every per-agent server; what each keeps
// for it is kept (an agent that stops is not an agent removed).
func (c *Catalog) Forget(handle string) {
	for _, e := range c.entries {
		e.srv.Forget(handle)
	}
}

// PerAgent reports whether any server keeps a session per agent.
func (c *Catalog) PerAgent() bool {
	for _, e := range c.entries {
		if e.srv.PerAgent() {
			return true
		}
	}
	return false
}

// Retire asks every per-agent server to drop what it keeps for the agent of
// that handle (ADR-0100 point 5). It fails if any server did not confirm.
func (c *Catalog) Retire(ctx context.Context, handle string) error {
	var errs []error
	for _, e := range c.entries {
		if err := e.srv.Retire(ctx, handle); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ViewLink asks the server marked view for a fresh link to the session of the
// agent of that handle (ADR-0101). ErrNoView when no server is marked, or it
// shows no session of the agent.
func (c *Catalog) ViewLink(ctx context.Context, handle string) (ViewLink, error) {
	for _, e := range c.entries {
		if e.srv.cfg.View {
			return e.srv.ViewLink(ctx, handle)
		}
	}
	return ViewLink{}, ErrNoView
}

// Close ends every server's session.
func (c *Catalog) Close() error {
	var first error
	for _, e := range c.entries {
		if err := e.srv.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}
