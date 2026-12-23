// Package mcpsrv exposes pao's operations as an MCP server (ADR-0016): a third
// surface onto pao, next to the channels and the operator HTTP API. It adds no
// behaviour of its own. Every tool is a thin call onto the operation that
// already exists, made as the subject the connection resolves to, so the access
// seam (and, for operations that need it, the approval gate) decides exactly as
// it does for the other surfaces. A tool call is a tool call, not a channel
// (ADR-0001 point 3).
//
// Every request over streamable HTTP carries its own bearer token and is
// resolved to a subject on its own. A client keeps a session, so pao can tell it
// when the tools on offer change. A session belongs to the subject that opened it
// and is refused to any other, so its identity cannot be borrowed.
package mcpsrv

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// Resolver says which subject a bearer token identifies. A token it does not
// know is not a subject: the request is refused, never treated as anyone.
type Resolver interface {
	Resolve(token string) (access.Subject, bool)
}

// OperatorResolver resolves exactly one token, to the operator.
type OperatorResolver struct{ token []byte }

// NewOperatorResolver returns a Resolver for the operator's bearer token. An
// empty token resolves nothing.
func NewOperatorResolver(token string) OperatorResolver {
	return OperatorResolver{token: []byte(token)}
}

// Resolve implements Resolver.
func (r OperatorResolver) Resolve(token string) (access.Subject, bool) {
	if len(r.token) == 0 || subtle.ConstantTimeCompare([]byte(token), r.token) != 1 {
		return access.Subject{}, false
	}
	return access.Operator, true
}

// AgentTokens says which agent a live token belongs to.
type AgentTokens interface {
	Resolve(token string) (agent string, ok bool)
}

// AgentResolver resolves an agent's token to that agent as a subject, and only
// while Alive says the agent's session is still there: an identity tied to a
// session ends with it, even before anyone has revoked the token.
type AgentResolver struct {
	Tokens AgentTokens
	// Alive reports whether the agent's session exists. A nil Alive refuses
	// every token: liveness is part of the identity, not an option.
	Alive func(agent string) bool
}

// Resolve implements Resolver.
func (r AgentResolver) Resolve(token string) (access.Subject, bool) {
	if r.Tokens == nil || r.Alive == nil {
		return access.Subject{}, false
	}
	name, ok := r.Tokens.Resolve(token)
	if !ok || name == "" || !r.Alive(name) {
		return access.Subject{}, false
	}
	return access.Agent(name), true
}

// Chain tries each resolver in turn and returns the first subject found.
type Chain []Resolver

// Resolve implements Resolver.
func (c Chain) Resolve(token string) (access.Subject, bool) {
	for _, r := range c {
		if s, ok := r.Resolve(token); ok {
			return s, true
		}
	}
	return access.Subject{}, false
}

// Server is pao's MCP server.
type Server struct {
	tasks      Tasks
	reportTurn func(string, map[string]any) string
	// triggers are the operator's triggers as a task-admin agent may ask to
	// set and fire them (ADR-0073); nil offers no trigger tools.
	triggers Triggers
	// files are the callers' own files, for the file tools; nil offers none.
	files Files
	// sender sends an agent's own files to its user, for send_file; nil
	// offers none.
	sender   FileSender
	resolver Resolver
	auth     access.Authorizer
	gate     Gate
	ops      Operations
	proxy    Proxy
	// governor is the node's governor, offered only the tools matching needs;
	// empty for none.
	governor string
	// channels lists the node's channels for the governor; nil for no
	// list_channels tool.
	channels func() []ChannelInfo

	// exec is pao's exec tool; nil for none.
	exec Exec

	// answered is told of each agent whose request this run of pao answered
	// with success; nil tells no one.
	answered func(agent string)

	mu       sync.Mutex
	subjects map[access.Subject]*offer

	runsMu sync.Mutex
	runSeq int
	// runs are the exec runs under way, by subject, to end when the subject
	// goes (ADR-0064 point 7); running counts them, to wait on.
	runs    map[access.Subject]map[int]context.CancelFunc
	running map[access.Subject]*sync.WaitGroup
}

// Exec is pao's exec tool (ADR-0064, ADR-0074): offered to the subjects
// whose access reaches one of its tags, as an upstream's tools are.
type Exec interface {
	// Tools lists the exec tool, carrying its tags.
	Tools() []upstream.Tool
	// Prepare reads what a call runs before the gate judges it: a script's
	// bytes, held so the bytes run are the bytes judged (ADR-0064 point 3).
	Prepare(ctx context.Context, who access.Subject, tool string, args json.RawMessage) (Prepared, error)
	// Run runs a prepared call, once the gate has allowed it.
	Run(ctx context.Context, who access.Subject, tool string, p Prepared) (*mcp.CallToolResult, error)
}

// Prepared is an exec call as the gate judges it and pao runs it.
type Prepared struct {
	// Args are the call's arguments with what pao found added, such as a
	// script's hash: what the gate judges.
	Args json.RawMessage
	// Stdin is what the command reads: a script's bytes as read; nil for
	// none.
	Stdin []byte
	// Attached is what the operator is shown beside a question: a script's
	// text.
	Attached string
}

// WithExec offers the exec tool. A call to it is judged by the gate as
// ProxiedAction of its name, which decides it by the tags the caller carries.
func WithExec(e Exec) Option { return func(s *Server) { s.exec = e } }

// offer is the server one subject's sessions share, with the proxied tools on it
// now.
type offer struct {
	srv *mcp.Server

	mu      sync.Mutex
	proxied map[string]upstream.Tool
	// propose says whether the propose tool is on the server.
	propose bool
}

// Proxy is the upstream servers' tools pao offers as its own (ADR-0024).
type Proxy interface {
	// Tools lists the upstream tools on offer now.
	Tools(ctx context.Context) []upstream.Tool
	// Call calls the upstream tool of that pao-side name with args, once.
	Call(ctx context.Context, name string, args json.RawMessage) (*mcp.CallToolResult, error)
}

// WithProxy offers the proxy's tools, each to the subjects whose access reaches
// it. Without one, pao offers only its own tools.
func WithProxy(p Proxy) Option { return func(s *Server) { s.proxy = p } }

// Option tunes a Server.
type Option func(*Server)

// WithAnswered tells f the name of each agent whose request is answered with
// success. A session lives only in the process that opened it, so such an
// answer shows the agent holds a link to this run of pao.
func WithAnswered(f func(agent string)) Option { return func(s *Server) { s.answered = f } }

// WithGovernor names the node's governor (ADR-0031). Of pao's own tools it is
// offered only those matching a request needs, list_agents and list_recipes,
// besides the proposal tool its grant gives it. Every other call is refused it
// anyway; a tool it cannot use is not shown, so its model is not invited to try.
func WithGovernor(agent string) Option { return func(s *Server) { s.governor = agent } }

// WithChannels offers the governor list_channels, answered by list. No other
// subject is offered it.
func WithChannels(list func() []ChannelInfo) Option {
	return func(s *Server) { s.channels = list }
}

func (s *Server) isGovernor(who access.Subject) bool {
	return s.governor != "" && who.Kind == access.KindAgent && who.Name == s.governor
}

// governorTools are pao's own tools the governor is offered.
var governorTools = map[string]bool{"list_agents": true, "list_recipes": true}

// WithAuthorizer sets the access seam. The default is operator-only.
func WithAuthorizer(a access.Authorizer) Option { return func(s *Server) { s.auth = a } }

// Gate judges an action pao is about to take (ADR-0004).
type Gate interface {
	Decide(ctx context.Context, req gate.Request) gate.Decision
	// Denied reports whether a deny rule refuses the action, and why.
	Denied(tool string, input json.RawMessage) (string, bool)
}

// WithGate sets the approval gate. Without one, every action asked for by an
// agent is denied.
func WithGate(g Gate) Option { return func(s *Server) { s.gate = g } }

// ErrDenied is an action the approval gate did not allow.
var ErrDenied = errors.New("denied")

// approve asks the gate about an action pao is about to take for who: when an
// agent calls a tool, pao is the actor, so pao's action is what is judged, here
// on pao's side, where no agent's setup can skip it. The operator's own call is
// not asked, since the gate's questions go to the operator, but a deny rule
// still refuses it (ADR-0062 point 5). A denial means pao does not act; the
// caller is told so.
func (s *Server) approve(ctx context.Context, who access.Subject, action string, input any) error {
	return s.approveWith(ctx, who, action, input, "")
}

// approveWith is approve, with what the action carries beyond its input
// shown to the operator if asked.
func (s *Server) approveWith(ctx context.Context, who access.Subject, action string, input any, attached string) error {
	switch who.Kind {
	case access.KindOperator:
		if s.gate == nil {
			return nil
		}
		b, err := json.Marshal(input)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrDenied, err)
		}
		if reason, denied := s.gate.Denied(action, b); denied {
			return fmt.Errorf("%w: %s", ErrDenied, reason)
		}
		return nil
	case access.KindAgent:
	default:
		return fmt.Errorf("%w: nobody asked", ErrDenied)
	}
	if s.gate == nil {
		return fmt.Errorf("%w: no approval gate is configured", ErrDenied)
	}
	b, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDenied, err)
	}
	d := s.gate.Decide(ctx, gate.Request{Agent: who.Name, Tool: action, Input: b, Attached: attached})
	if !d.Allow {
		return fmt.Errorf("%w: %s", ErrDenied, d.Reason)
	}
	return nil
}

// New returns a Server over the given operations.
func New(ops Operations, r Resolver, opts ...Option) *Server {
	s := &Server{resolver: r, ops: ops, subjects: map[access.Subject]*offer{}}
	for _, o := range opts {
		o(s)
	}
	return s
}

// offerFor returns the server of who's sessions, made the first time who
// connects, with pao's own tools on it.
func (s *Server) offerFor(who access.Subject) *offer {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.subjects[who]
	if !ok {
		srv := mcp.NewServer(&mcp.Implementation{Name: "pao", Version: "0"}, nil)
		s.addTools(srv)
		if s.tasks != nil && !s.isGovernor(who) {
			s.addTaskTools(srv)
		}
		if s.triggers != nil && !s.isGovernor(who) {
			s.addTriggerTools(srv)
		}
		if s.files != nil && who.Kind == access.KindAgent && !s.isGovernor(who) {
			s.addFileTools(srv)
			if s.sender != nil {
				s.addSendFile(srv)
			}
		}
		if s.isGovernor(who) {
			srv.RemoveTools(s.notGovernorTools()...)
			if s.channels != nil {
				mcp.AddTool(srv, listChannelsTool, s.listChannels)
			}
		}
		o = &offer{srv: srv, proxied: map[string]upstream.Tool{}}
		s.subjects[who] = o
	}
	return o
}

// sync brings the proxied tools on who's server in line with the access as it
// stands: a tool out of reach is not on it at all, so asking for one is answered
// exactly as asking for a tool that does not exist (ADR-0024 point 4). A change
// tells who's open sessions that the list changed.
func (s *Server) sync(ctx context.Context, who access.Subject, o *offer) {
	want := map[string]upstream.Tool{}
	if s.proxy != nil {
		for _, t := range s.proxy.Tools(asAgent(ctx, who)) {
			if access.Allowed(s.auth, who, access.CallTool, access.ToolResource(t.Name, t.Tags)) {
				want[t.Name] = t
			}
		}
	}
	execs := map[string]bool{}
	if s.exec != nil {
		for _, t := range s.exec.Tools() {
			if access.Allowed(s.auth, who, access.CallTool, access.ToolResource(t.Name, t.Tags)) {
				want[t.Name] = t
				execs[t.Name] = true
			}
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if may := s.mayPropose(who); may != o.propose {
		if may {
			mcp.AddTool(o.srv, proposeTool, s.propose)
		} else {
			o.srv.RemoveTools(ToolPropose)
		}
		o.propose = may
	}
	var gone []string
	for name := range o.proxied {
		if _, ok := want[name]; !ok {
			gone = append(gone, name)
		}
	}
	if len(gone) > 0 {
		o.srv.RemoveTools(gone...)
		for _, name := range gone {
			delete(o.proxied, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		t := want[name]
		if have, ok := o.proxied[name]; ok && reflect.DeepEqual(have, t) {
			continue
		}
		handler := s.proxied(t)
		if execs[name] {
			handler = s.execCall(t)
		}
		o.srv.AddTool(&mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema}, handler)
		o.proxied[name] = t
	}
}

// Forget drops who's server and closes its open sessions, so a subject that has
// gone leaves nothing behind. It is called when an agent's session with its
// backend ends. A request who makes later is given a new server, built from its
// access as it stands then.
func (s *Server) Forget(who access.Subject) {
	s.endRuns(who)
	s.mu.Lock()
	o, ok := s.subjects[who]
	delete(s.subjects, who)
	s.mu.Unlock()
	if !ok {
		return
	}
	for ss := range o.srv.Sessions() {
		_ = ss.Close()
	}
}

// Refresh brings every connected subject's tools in line with the access as it
// stands, so a session open now hears of a tool it was given since it listed
// them. It is called when grants change; a revoked tool needs no Refresh to be
// refused, since every request and every call checks again.
func (s *Server) Refresh(ctx context.Context) {
	s.mu.Lock()
	subjects := maps.Clone(s.subjects)
	s.mu.Unlock()
	for who, o := range subjects {
		s.sync(ctx, who, o)
	}
}

// proxied calls an upstream tool for the caller: the caller's access reaches it,
// checked again at the call; the gate judges pao's call; then pao makes it.
func (s *Server) proxied(t upstream.Tool) mcp.ToolHandler {
	name := t.Name
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		who := subject(req)
		// A grant revoked since the tool was offered is refused now, as a tool
		// that does not exist, in the server's own words.
		if !access.Allowed(s.auth, who, access.CallTool, access.ToolResource(t.Name, t.Tags)) {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("unknown tool %q", name)}
		}
		args := req.Params.Arguments
		if err := s.approve(ctx, who, ProxiedAction(name), args); err != nil {
			return toolError(err), nil
		}
		res, err := s.proxy.Call(asAgent(ctx, who), name, args)
		if err != nil {
			return toolError(err), nil
		}
		return res, nil
	}
}

// asAgent is ctx naming who to a per-agent upstream when who is an agent: the
// agent pao authenticated, never a name the agent gave (ADR-0100 point 3).
func asAgent(ctx context.Context, who access.Subject) context.Context {
	if who.Kind != access.KindAgent {
		return ctx
	}
	return upstream.WithAgent(ctx, who.Name)
}

// execCall runs an exec call's command for the caller: the caller's access
// reaches the tool, checked again at the call; the gate judges it by the tags
// the caller carries; then pao runs it, for as long as the caller is here.
func (s *Server) execCall(t upstream.Tool) mcp.ToolHandler {
	name := t.Name
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		who := subject(req)
		if !access.Allowed(s.auth, who, access.CallTool, access.ToolResource(t.Name, t.Tags)) {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("unknown tool %q", name)}
		}
		p, err := s.exec.Prepare(ctx, who, name, req.Params.Arguments)
		if err != nil {
			return toolError(err), nil
		}
		if err := s.approveWith(ctx, who, ProxiedAction(name), p.Args, p.Attached); err != nil {
			return toolError(err), nil
		}
		ctx, done := s.track(ctx, who)
		defer done()
		return s.exec.Run(ctx, who, name, p)
	}
}

// track registers a run of who's, to be ended if who goes first.
func (s *Server) track(ctx context.Context, who access.Subject) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	s.runsMu.Lock()
	defer s.runsMu.Unlock()
	if s.runs == nil {
		s.runs = map[access.Subject]map[int]context.CancelFunc{}
		s.running = map[access.Subject]*sync.WaitGroup{}
	}
	if s.runs[who] == nil {
		s.runs[who] = map[int]context.CancelFunc{}
	}
	if s.running[who] == nil {
		s.running[who] = &sync.WaitGroup{}
	}
	wg := s.running[who]
	wg.Add(1)
	s.runSeq++
	id := s.runSeq
	s.runs[who][id] = cancel
	return ctx, func() {
		cancel()
		s.runsMu.Lock()
		delete(s.runs[who], id)
		if len(s.runs[who]) == 0 {
			delete(s.runs, who)
			delete(s.running, who) // one waiting holds it still
		}
		s.runsMu.Unlock()
		wg.Done()
	}
}

// EndRuns ends every run of who's under way and waits until each has
// returned, so what a run kept of its output is in place, or until ctx ends.
func (s *Server) EndRuns(ctx context.Context, who access.Subject) {
	s.endRuns(who)
	s.runsMu.Lock()
	wg := s.running[who]
	s.runsMu.Unlock()
	if wg == nil {
		return
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// endRuns ends every run of who's under way.
func (s *Server) endRuns(who access.Subject) {
	s.runsMu.Lock()
	defer s.runsMu.Unlock()
	for _, cancel := range s.runs[who] {
		cancel()
	}
}

func toolError(err error) *mcp.CallToolResult {
	res := &mcp.CallToolResult{}
	res.SetError(err)
	return res
}

// Handler returns the HTTP handler to mount at the MCP endpoint. It refuses a
// request without a token that resolves to a subject before the protocol sees
// it.
func (s *Server) Handler() http.Handler {
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server { return s.offerFor(requester(r)).srv },
		&mcp.StreamableHTTPOptions{JSONResponse: true})
	// Before the protocol sees a request, the subject's tools are brought in
	// line with its access as it stands, so what a request lists or calls is
	// never older than the request.
	synced := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who := requester(r)
		s.sync(r.Context(), who, s.offerFor(who))
		if s.answered == nil || who.Kind != access.KindAgent {
			h.ServeHTTP(w, r)
			return
		}
		sw := &statusWriter{ResponseWriter: w}
		h.ServeHTTP(sw, r)
		if sw.status >= 200 && sw.status < 300 {
			s.answered(who.Name)
		}
	})
	return auth.RequireBearerToken(s.verify, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})(synced)
}

// statusWriter records the status a response is written with.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets a response controller reach the writer underneath, to flush.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// subjectKey is the TokenInfo.Extra key that carries the resolved subject.
const subjectKey = "pao.subject"

func (s *Server) verify(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	sub, ok := s.resolver.Resolve(token)
	if !ok || sub.Kind == 0 {
		return nil, auth.ErrInvalidToken
	}
	return &auth.TokenInfo{
		UserID:     subjectName(sub),
		Expiration: time.Now().Add(time.Hour),
		Extra:      map[string]any{subjectKey: sub},
	}, nil
}

func subjectName(s access.Subject) string {
	if s.Kind == access.KindOperator {
		return "operator"
	}
	return "agent:" + s.Name
}

// requester returns who an HTTP request is made as: the subject its token
// resolved to, or nobody.
func requester(r *http.Request) access.Subject {
	info := auth.TokenInfoFromContext(r.Context())
	if info == nil {
		return access.Subject{}
	}
	sub, _ := info.Extra[subjectKey].(access.Subject)
	return sub
}

// subject returns who a tool call is made as. A call that carries no resolved
// subject is nobody, which every authorizer denies.
func subject(req *mcp.CallToolRequest) access.Subject {
	if req == nil || req.Extra == nil || req.Extra.TokenInfo == nil {
		return access.Subject{}
	}
	sub, _ := req.Extra.TokenInfo.Extra[subjectKey].(access.Subject)
	return sub
}
