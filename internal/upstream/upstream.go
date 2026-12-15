// Package upstream is pao as an MCP client of an upstream MCP server (ADR-0024
// point 1). pao connects to each configured server once, with the server's own
// credential, and offers the tools the configuration names; an agent never sees
// the server or its credential.
//
// A server marked per-agent (ADR-0100) is connected to once per agent instead:
// each agent's session names it, by its handle, in the AgentHeader of every
// request, and the server keeps that agent's state apart from every other's.
//
// What the server says is not trusted: a tool's name, tags and risk come from the
// configuration, never from the server; its description is capped and marked as
// the server's; and a result larger than the cap is refused, not cut.
package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// Limits on what an upstream server may hand an agent through pao.
const (
	// MaxDescription is the longest tool description passed on, in bytes.
	MaxDescription = 2048
	// MaxResult is the largest tool result passed on, as JSON, in bytes.
	MaxResult = 1 << 20
	// maxResponse caps any one HTTP response from the server.
	maxResponse = 4 << 20
	// DefaultCallTimeout bounds one call to the server.
	DefaultCallTimeout = 60 * time.Second
)

// ErrNotOffered is a tool the configuration does not name.
var ErrNotOffered = errors.New("not a tool pao offers from this server")

// ErrNoAgent is a per-agent server used for no agent: only an agent has a
// session there.
var ErrNoAgent = errors.New("this server keeps a session per agent, and only an agent can use it")

// The headers a per-agent server is told the agent in (ADR-0100 point 2), and
// asked to drop an agent's state with (point 5).
const (
	AgentHeader  = "Pao-Agent"
	RetireHeader = "Pao-Retire"
)

// handleKey carries the handle of the agent a per-agent server is used for.
type handleKey struct{}

// withHandle is ctx carrying the handle of the agent a call is made for.
func withHandle(ctx context.Context, handle string) context.Context {
	return context.WithValue(ctx, handleKey{}, handle)
}

func handleFrom(ctx context.Context) string {
	h, _ := ctx.Value(handleKey{}).(string)
	return h
}

// ErrTooLarge is a result past MaxResult.
var ErrTooLarge = errors.New("the result is larger than pao passes on")

// Tool is one upstream tool as pao offers it.
type Tool struct {
	// Name is the pao-side name, "<upstream>__<tool>".
	Name string
	// Upstream and Remote are the server's name and the tool's name there.
	Upstream string
	Remote   string
	// Description is the server's description, capped and marked as the server's.
	Description string
	// InputSchema is the server's input schema for the tool.
	InputSchema any
	// Tags and Risk are the configuration's.
	Tags []string
	Risk gate.Risk
}

// Server is one upstream server. It is safe for concurrent use.
type Server struct {
	cfg     config.MCPUpstream
	client  *mcp.Client
	httpc   *http.Client
	timeout time.Duration
	// secret reads the server's credential; nil for a server that needs none.
	secret func() (string, error)

	// sessions are the open sessions by the handle of the agent each is for;
	// a server that is not per-agent has at most one, under "".
	mu       sync.Mutex
	sessions map[string]*mcp.ClientSession

	// oauth reads and writes an OAuth credential's secrets; nil for a server
	// whose credential is presented as it is (ADR-0102).
	oauth *OAuthSecrets

	// confirm puts the server's confirmation forms to the operator; nil
	// declines every form (ADR-0103).
	confirm Confirmer

	// value is the credential as last read, kept apart from mu: a request made
	// while connecting needs it while mu is held. tok renews an OAuth
	// credential's access token instead, and known is every value of it to
	// scrub, each until it expires. Zero is never: the client secret and the
	// refresh token in use; a replaced refresh token and an access token expire.
	vmu   sync.RWMutex
	value string
	tok   *tokens
	known map[string]time.Time
}

// New returns the server for cfg. secret reads its credential, and is nil for
// a server that needs none; it is read each time pao connects (ADR-0053 point
// 2). Nothing connects until the server is used.
func New(cfg config.MCPUpstream, secret func() (string, error)) *Server {
	home := originOf(cfg.URL)
	s := &Server{
		cfg:      cfg,
		secret:   secret,
		timeout:  DefaultCallTimeout,
		sessions: map[string]*mcp.ClientSession{},
	}
	s.client = mcp.NewClient(&mcp.Implementation{Name: "pao", Version: "1"}, s.clientOptions())
	header, prefix := "Authorization", "Bearer "
	if cfg.Header != "" && !strings.EqualFold(cfg.Header, "Authorization") {
		header, prefix = cfg.Header, ""
	}
	s.httpc = &http.Client{
		Transport: &bearer{token: s.presented, header: header, prefix: prefix, origin: home, next: capped{next: http.DefaultTransport, max: maxResponse}},
		// A redirect to another origin is not followed: neither the credential
		// nor what an agent sends the tool goes anywhere but the configured server.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if originOf(req.URL.String()) != home {
				return errOtherOrigin
			}
			if len(via) >= maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			return nil
		},
	}
	return s
}

// current is the credential as last read, empty before the first connection.
func (s *Server) current() string {
	s.vmu.RLock()
	defer s.vmu.RUnlock()
	return s.value
}

// presented is the credential to put on a request: an OAuth access token,
// renewed if need be, or the credential as last read.
func (s *Server) presented() (string, error) {
	s.vmu.RLock()
	tok := s.tok
	s.vmu.RUnlock()
	if tok == nil {
		return s.current(), nil
	}
	return tok.token()
}

// remember keeps v to scrub until it expires; zero until is never.
func (s *Server) remember(v string, until time.Time) {
	if v == "" {
		return
	}
	s.vmu.Lock()
	defer s.vmu.Unlock()
	if s.known == nil {
		s.known = map[string]time.Time{}
	}
	now := time.Now()
	for k, u := range s.known {
		if !u.IsZero() && u.Before(now) {
			delete(s.known, k)
		}
	}
	s.known[v] = until
}

// readOAuth reads an OAuth credential's secrets afresh, for a new connection,
// and renews access tokens with them from now on.
func (s *Server) readOAuth() error {
	cs, err := s.oauth.ClientSecret()
	if err != nil {
		return fmt.Errorf("upstream %q could not read its client secret: %w", s.cfg.Name, err)
	}
	rt, err := s.oauth.RefreshToken()
	if err != nil {
		return fmt.Errorf("upstream %q could not read its refresh token: %w", s.cfg.Name, err)
	}
	cs, rt = strings.TrimSpace(cs), strings.TrimSpace(rt)
	switch {
	case cs == "":
		return fmt.Errorf("upstream %q: its client secret is empty", s.cfg.Name)
	case rt == "":
		return fmt.Errorf("upstream %q: its refresh token is empty; authorize it with pao upstream authorize", s.cfg.Name)
	}
	s.remember(cs, time.Time{})
	s.remember(rt, time.Time{})
	t := newTokens(s.cfg.Name, *s.cfg.OAuth, cs, rt, s.oauth.SaveRefreshToken, s.remember)
	s.vmu.Lock()
	s.tok = t
	s.vmu.Unlock()
	return nil
}

// read reads the credential afresh, for a new connection.
func (s *Server) read() error {
	if s.oauth != nil && s.cfg.OAuth != nil {
		return s.readOAuth()
	}
	if s.secret == nil {
		return nil
	}
	v, err := s.secret()
	if err != nil {
		// the reader's own words may name where the secret is kept, never its value
		return fmt.Errorf("upstream %q could not read its credential: %w", s.cfg.Name, err)
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return fmt.Errorf("upstream %q: its credential is empty", s.cfg.Name)
	}
	s.vmu.Lock()
	s.value = v
	s.vmu.Unlock()
	return nil
}

// secretMarker replaces the credential wherever a server sends it back.
const secretMarker = "[credential removed]"

// scrub is text with every occurrence of the credential replaced by the
// marker: as it is, and as it reads inside a JSON string (ADR-0053 point 3).
// A transformed credential (encoded, split) is not recognised.
func (s *Server) scrub(text string) string {
	for _, v := range s.toScrub() {
		text = strings.ReplaceAll(text, v, secretMarker)
		if b, err := json.Marshal(v); err == nil {
			if quoted := string(b[1 : len(b)-1]); quoted != v {
				text = strings.ReplaceAll(text, quoted, secretMarker)
			}
		}
	}
	return text
}

// toScrub is every value of the credential a server's answer may not carry:
// the credential as last read, and each value of an OAuth credential that
// has not expired (ADR-0102 point 5). The longest come first, so a value
// inside another is not cut out of it first.
func (s *Server) toScrub() []string {
	s.vmu.RLock()
	defer s.vmu.RUnlock()
	var out []string
	if s.value != "" {
		out = append(out, s.value)
	}
	now := time.Now()
	for v, until := range s.known {
		if until.IsZero() || !until.Before(now) {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// scrubJSON is v, marshalled, scrubbed and read back into out.
func (s *Server) scrubJSON(v, out any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	clean := []byte(s.scrub(string(b)))
	return clean, json.Unmarshal(clean, out)
}

// maxRedirects is how many redirects within the server's own origin are followed.
const maxRedirects = 10

// errOtherOrigin is a redirect away from the configured server.
var errOtherOrigin = errors.New("the server redirected to another origin, which pao does not follow")

// originOf is a URL's scheme, host and port, the port filled in where the
// scheme implies it, so two spellings of one origin compare equal. A URL that
// does not parse has no origin and matches nothing.
func originOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	if port == "" {
		switch scheme {
		case "http":
			port = "80"
		case "https":
			port = "443"
		}
	}
	return scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

// Name is the server's configured name.
func (s *Server) Name() string { return s.cfg.Name }

// PerAgent reports whether the server keeps a session per agent.
func (s *Server) PerAgent() bool { return s.cfg.PerAgent }

// Tools lists the configured tools the server has, in pao-side name order. A
// configured tool the server does not have, or offers with an input schema that
// is not a JSON object schema, is left out and named in missing.
func (s *Server) Tools(ctx context.Context) (tools []Tool, missing []string, err error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	cs, err := s.connect(ctx)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	for t, err := range cs.Tools(ctx, nil) {
		if err != nil {
			s.drop(cs)
			return nil, nil, s.fail("list its tools", err)
		}
		conf, ok := s.cfg.Tools[t.Name]
		if !ok || seen[t.Name] || !objectSchema(t.InputSchema) {
			continue
		}
		seen[t.Name] = true
		var schema any
		if _, err := s.scrubJSON(t.InputSchema, &schema); err != nil {
			continue
		}
		tools = append(tools, Tool{
			Name: config.ToolName(s.cfg.Name, t.Name), Upstream: s.cfg.Name, Remote: t.Name,
			Description: s.describe(t.Description), InputSchema: schema,
			Tags: conf.Tags, Risk: conf.Risk,
		})
	}
	for name := range s.cfg.Tools {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
	sort.Strings(missing)
	return tools, missing, nil
}

// Call calls the server's tool remote with args. A call is made once: one that
// failed in transport may have run, so it is never repeated.
func (s *Server) Call(ctx context.Context, remote string, args any) (*mcp.CallToolResult, error) {
	if _, ok := s.cfg.Tools[remote]; !ok {
		return nil, fmt.Errorf("upstream %q, tool %q: %w", s.cfg.Name, remote, ErrNotOffered)
	}
	var cancel context.CancelFunc
	if s.cfg.Forms != nil {
		raw, err := json.Marshal(args)
		if err != nil {
			return nil, fmt.Errorf("upstream %q, tool %q: %w", s.cfg.Name, remote, err)
		}
		ctx, cancel = s.begin(ctx, remote, raw)
	} else {
		ctx, cancel = context.WithTimeout(ctx, s.timeout)
	}
	defer cancel()
	cs, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: remote, Arguments: args})
	if err != nil {
		s.drop(cs)
		return nil, s.fail("call "+remote, err)
	}
	var clean mcp.CallToolResult
	b, err := s.scrubJSON(res, &clean)
	if err != nil {
		return nil, s.fail("call "+remote, err)
	}
	res = &clean
	if len(b) > MaxResult {
		return nil, fmt.Errorf("upstream %q, tool %q: %w (%d bytes, at most %d)", s.cfg.Name, remote, ErrTooLarge, len(b), MaxResult)
	}
	return res, nil
}

// Close ends every session.
func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var first error
	for h, cs := range s.sessions {
		if err := cs.Close(); err != nil && first == nil {
			first = err
		}
		delete(s.sessions, h)
	}
	return first
}

// Forget ends the session of the agent of that handle, if it has one. What the
// server keeps for the agent is kept: the next use connects to it again.
func (s *Server) Forget(handle string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cs, ok := s.sessions[handle]; ok && handle != "" {
		_ = cs.Close()
		delete(s.sessions, handle)
	}
}

// Retire asks a per-agent server to drop everything it keeps for the agent of
// that handle (ADR-0100 point 5), after ending the agent's session. A server
// that keeps nothing for it answers as one that dropped it.
func (s *Server) Retire(ctx context.Context, handle string) error {
	if !s.cfg.PerAgent || handle == "" {
		return nil
	}
	s.Forget(handle)
	if err := s.read(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, s.cfg.URL, nil)
	if err != nil {
		return s.fail("retire an agent", err)
	}
	req.Header.Set(AgentHeader, handle)
	req.Header.Set(RetireHeader, "1")
	resp, err := s.httpc.Do(req)
	if err != nil {
		return s.fail("retire an agent", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("upstream %q could not retire an agent: it answered %s", s.cfg.Name, resp.Status)
	}
	return nil
}

// ViewLink is a link to one agent's session as a person sees it, and when it
// stops working.
type ViewLink struct {
	URL     string
	Expires time.Time
}

// ErrNoView is an agent the server shows no session of: it keeps none for it,
// or it shows none at all.
var ErrNoView = errors.New("no session of this agent to show")

// ViewLink asks a server marked view for a fresh link to the session of the agent
// of that handle (ADR-0101). It POSTs to "view" beside the server's URL, with the
// handle and the credential, as retiring does, and takes the link the server
// gives: its address is the server's to know, not pao's.
func (s *Server) ViewLink(ctx context.Context, handle string) (ViewLink, error) {
	if !s.cfg.View || handle == "" {
		return ViewLink{}, ErrNoView
	}
	if err := s.read(); err != nil {
		return ViewLink{}, err
	}
	base, err := url.Parse(s.cfg.URL)
	if err != nil {
		return ViewLink{}, s.fail("ask for a view link", err)
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base.ResolveReference(&url.URL{Path: "view"}).String(), nil)
	if err != nil {
		return ViewLink{}, s.fail("ask for a view link", err)
	}
	req.Header.Set(AgentHeader, handle)
	resp, err := s.httpc.Do(req)
	if err != nil {
		return ViewLink{}, s.fail("ask for a view link", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return ViewLink{}, s.fail("ask for a view link", err)
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ViewLink{}, ErrNoView
	case resp.StatusCode != http.StatusOK:
		return ViewLink{}, fmt.Errorf("upstream %q gave no view link: it answered %s", s.cfg.Name, resp.Status)
	}
	var got struct {
		URL     string `json:"url"`
		Expires int64  `json:"expires"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		return ViewLink{}, fmt.Errorf("upstream %q gave no view link: its answer is not one", s.cfg.Name)
	}
	if u, err := url.Parse(got.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || got.Expires <= 0 {
		return ViewLink{}, fmt.Errorf("upstream %q gave no view link: its answer is not one", s.cfg.Name)
	}
	return ViewLink{URL: got.URL, Expires: time.Unix(got.Expires, 0)}, nil
}

func (s *Server) connect(ctx context.Context) (*mcp.ClientSession, error) {
	handle := ""
	if s.cfg.PerAgent {
		if handle = handleFrom(ctx); handle == "" {
			return nil, fmt.Errorf("upstream %q: %w", s.cfg.Name, ErrNoAgent)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cs, ok := s.sessions[handle]; ok {
		return cs, nil
	}
	if err := s.read(); err != nil {
		return nil, err
	}
	httpc := s.httpc
	if handle != "" {
		// the agent is named on every request of its session, the first included
		httpc = &http.Client{Transport: named{handle: handle, next: s.httpc.Transport}, CheckRedirect: s.httpc.CheckRedirect}
	}
	var t mcp.Transport = &mcp.StreamableClientTransport{Endpoint: s.cfg.URL, HTTPClient: httpc, MaxRetries: -1}
	if len(s.cfg.Command) > 0 {
		t = &mcp.CommandTransport{Command: s.command()}
	}
	cs, err := s.client.Connect(ctx, t, nil)
	if err != nil {
		return nil, s.fail("connect", err)
	}
	s.sessions[handle] = cs
	return cs, nil
}

// named tells a per-agent server which agent a session is for, on every request.
type named struct {
	handle string
	next   http.RoundTripper
}

func (n named) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set(AgentHeader, n.handle)
	return n.next.RoundTrip(r)
}

// command is the local server's process: its configured program, given only
// PATH, HOME and LANG from pao's environment and the credential in SecretEnv,
// so nothing else pao holds reaches it.
func (s *Server) command() *exec.Cmd {
	cmd := exec.Command(s.cfg.Command[0], s.cfg.Command[1:]...)
	cmd.Env = []string{}
	for _, name := range []string{"PATH", "HOME", "LANG"} {
		if v, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+v)
		}
	}
	if s.cfg.SecretEnv != "" {
		cmd.Env = append(cmd.Env, s.cfg.SecretEnv+"="+s.current())
	}
	return cmd
}

// drop forgets a session that failed, so the next use connects afresh.
func (s *Server) drop(cs *mcp.ClientSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for h, open := range s.sessions {
		if open == cs {
			_ = cs.Close()
			delete(s.sessions, h)
		}
	}
}

func (s *Server) fail(what string, err error) error {
	msg := s.scrub(err.Error())
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return fmt.Errorf("upstream %q could not %s: %s", s.cfg.Name, what, msg)
}

// objectSchema reports whether an input schema describes a JSON object, the only
// kind of input an MCP tool takes.
func objectSchema(schema any) bool {
	b, err := json.Marshal(schema)
	if err != nil {
		return false
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return false
	}
	return m["type"] == "object"
}

// Offered is every tool the configuration offers, as the configuration alone
// says: names, tags and risk, without anything only a server can say.
func Offered(cfg []config.MCPUpstream) []Tool {
	var tools []Tool
	for _, u := range cfg {
		for remote, t := range u.Tools {
			tools = append(tools, Tool{Name: config.ToolName(u.Name, remote), Upstream: u.Name, Remote: remote, Tags: t.Tags, Risk: t.Risk})
		}
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
	return tools
}

func (s *Server) describe(d string) string {
	// scrubbed before it is cut, so a cut never leaves part of the credential
	d = s.scrub(d)
	if len(d) > MaxDescription {
		d = strings.ToValidUTF8(d[:MaxDescription], "") + "…"
	}
	return fmt.Sprintf("[from upstream %s] %s", s.cfg.Name, d)
}

// bearer presents the server's credential on every request.
type bearer struct {
	// token is the credential to send; empty sends none. An error fails the
	// request.
	token func() (string, error)
	// header and prefix are how it is sent: Authorization with "Bearer ", or a
	// header of the server's own naming with the value as it is.
	header, prefix string
	// origin is the configured server's: the only one the token is sent to.
	origin string
	next   http.RoundTripper
}

func (b *bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	if b.origin == "" || originOf(r.URL.String()) != b.origin {
		return b.next.RoundTrip(r)
	}
	tok, err := b.token()
	if err != nil {
		return nil, err
	}
	if tok == "" {
		return b.next.RoundTrip(r)
	}
	r = r.Clone(r.Context())
	r.Header.Set(b.header, b.prefix+tok)
	return b.next.RoundTrip(r)
}

// capped refuses a response body past max bytes.
type capped struct {
	next http.RoundTripper
	max  int64
}

func (c capped) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := c.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	resp.Body = &cappedBody{rc: resp.Body, left: c.max}
	return resp, nil
}

type cappedBody struct {
	rc   io.ReadCloser
	left int64
}

var errTooLargeResponse = errors.New("the server's response is larger than pao reads")

func (c *cappedBody) Read(p []byte) (int, error) {
	if c.left <= 0 {
		return 0, errTooLargeResponse
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.rc.Read(p)
	c.left -= int64(n)
	return n, err
}

func (c *cappedBody) Close() error { return c.rc.Close() }
