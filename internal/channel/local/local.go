// Package local is pao's generic local channel: a human front served over
// HTTP on the loopback interface. The human posts messages and reactions and
// reads what pao sends as a server-sent event stream. It names no chat
// platform, so it is both the first channel and the test double for others
// (ADR-0009). It is always token-gated: anyone who can reach the port is
// otherwise the human.
package local

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/webui"

	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
	"github.com/yaad-index/personal-agent-orchestrator/internal/msgstore"
)

const (
	// Source is the source kind the channel stamps on inbound messages.
	Source = "local"

	maxBody       = 1 << 20
	subscriberBuf = 64
	defaultSender = "human"
)

// Layer is the part of the communication layer the channel uses.
type Layer interface {
	// ReceiveAsOperator routes a message from the operator, bounded by what the
	// operator may reach.
	ReceiveAsOperator(ctx context.Context, in comm.Inbound) (comm.Delivery, error)
	// CommandAsOperator runs a /pao command (ADR-0026); ok is false for text that
	// is not one.
	CommandAsOperator(ctx context.Context, in comm.Inbound) (reply string, d *comm.Delivery, ok bool, err error)
	React(id, by, emoji string) error
}

// Decider receives the operator's answers to the gate's questions.
type Decider interface {
	Answer(id string, ans gate.Answer) error
}

// Server is the local channel. It implements comm.Channel for the outbound
// direction and serves the inbound HTTP API.
type Server struct {
	uploads   http.HandlerFunc
	layer     Layer
	decider   Decider
	temp      TempAPI
	streams   StreamAPI
	defaults  DefaultsAPI
	grants    GrantsAPI
	standing  StandingAPI
	watch     WatchAPI
	lifecycle LifecycleAPI
	reload    ReloadAPI
	// configSync syncs a git-sourced configuration folder (ADR-0135).
	configSync ConfigSyncAPI
	rejected   RejectedAPI
	notices    NoticesAPI
	identity   IdentityAPI
	budget     func() []BudgetJSON
	// metrics are the event counters served at GET /metrics (ADR-0156).
	metrics  func() []metrics.Family
	tasks    TasksAPI
	mounts   []mount
	sessions *webui.Sessions
	profiles ProfilesAPI
	node     func() NodeJSON
	caveats  func() CaveatsJSON
	restart  func()
	updates  NodeUpdates
	// restartCheck, when set, must pass before a restart is asked.
	restartCheck func() error
	agentTags    AgentTagger
	mountsView   Mounts
	logDir       string
	agentMode    AgentModer
	remembered   RememberedRules
	fences       FenceRules
	// triggers is the operator's control of triggers (ADR-0060).
	triggers              TriggersAPI
	questions             func() []QuestionJSON
	prompts               PromptsAPI
	launchProfiles        func() ([]LaunchProfileJSON, error)
	launchProfileFailures func() ([]LaunchProfileFailureJSON, error)
	launchProfile         func(name string) (LaunchProfileDetailJSON, error)
	tags                  func() ([]TagJSON, error)
	bundles               func(ctx context.Context) ([]BundleJSON, error)
	skills                func(ctx context.Context) (SkillsJSON, error)
	backends              func() ([]BackendJSON, error)
	channels              []ChannelJSON
	// channelConfig is the channel configuration's view and change.
	channelConfig ChannelConfigAPI
	token         []byte
	// metricsToken opens GET /metrics and nothing else; empty, none does
	// (ADR-0156 point 2).
	metricsToken []byte
	heartbeat    time.Duration

	mu   sync.Mutex
	subs map[chan core.Message]struct{}
}

var _ comm.Channel = (*Server)(nil)

// Option configures a Server.
type Option func(*Server)

// WithHeartbeat sets how often an idle stream gets a comment line, so a quiet
// connection is not mistaken for a dead one. Zero disables it.
func WithHeartbeat(d time.Duration) Option { return func(s *Server) { s.heartbeat = d } }

// mount is a handler served at a path of its own.
type mount struct {
	path string
	h    http.Handler
}

// WithMount serves h at path on this server's listener. The handler is not
// behind this server's operator-token check: it authenticates its own callers,
// because they are not only the operator (the MCP endpoint, ADR-0016).
// WithSessions takes a call that carries a live management UI session as the
// operator's, as a call with the operator token is (ADR-0047 point 4).
func WithSessions(s *webui.Sessions) Option {
	return func(srv *Server) { srv.sessions = s }
}

// WithNode serves what the node is and the agents it holds at GET /v1/node.
func WithNode(f func() NodeJSON) Option {
	return func(s *Server) { s.node = f }
}

func WithMount(path string, h http.Handler) Option {
	return func(s *Server) { s.mounts = append(s.mounts, mount{path, h}) }
}

// WithDecider lets the operator answer the gate's questions over this channel.
func WithDecider(d Decider) Option { return func(s *Server) { s.decider = d } }

// New returns a Server. An empty token is refused: the channel has no
// unauthenticated mode.
func New(layer Layer, token string, opts ...Option) (*Server, error) {
	if token == "" {
		return nil, errors.New("local channel needs a token")
	}
	s := &Server{
		layer:     layer,
		token:     []byte(token),
		heartbeat: 15 * time.Second,
		subs:      make(map[chan core.Message]struct{}),
	}
	for _, o := range opts {
		o(s)
	}
	return s, nil
}

// Name implements comm.Channel.
func (s *Server) Name() string { return "local" }

// Send implements comm.Channel: it hands m to every connected stream. A stream
// that has fallen too far behind is dropped rather than allowed to block the
// conduit; its client reconnects.
func (s *Server) Send(_ context.Context, m core.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- m:
		default:
			delete(s.subs, ch)
			close(ch)
		}
	}
	return nil
}

// Handler returns the HTTP API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	if s.uploads != nil {
		mux.HandleFunc("/v1/uploads/", s.auth(s.uploads))
	}
	mux.HandleFunc("POST /v1/messages", s.auth(s.postMessage))
	mux.HandleFunc("POST /v1/reactions", s.auth(s.postReaction))
	mux.HandleFunc("POST /v1/decisions", s.auth(s.postDecision))
	mux.HandleFunc("GET /v1/stream", s.auth(s.stream))
	s.registerTemp(mux)
	s.registerStream(mux)
	s.registerWatch(mux)
	s.registerLifecycle(mux)
	s.registerReload(mux)
	s.registerConfigSync(mux)
	s.registerRejected(mux)
	s.registerNotices(mux)
	s.registerIdentity(mux)
	s.registerDefaults(mux)
	s.registerGrants(mux)
	s.registerStanding(mux)
	s.registerBudget(mux)
	s.registerTasks(mux)
	s.registerProfiles(mux)
	s.registerOperate(mux)
	s.registerSkills(mux)
	s.registerBackends(mux)
	s.registerLaunchProfile(mux)
	s.registerPrompts(mux)
	s.registerChannelConfig(mux)
	s.registerAgentTags(mux)
	s.registerMounts(mux)
	s.registerLog(mux)
	s.registerAgentMode(mux)
	s.registerRemembered(mux)
	s.registerFences(mux)
	s.registerTriggers(mux)
	s.registerCaveats(mux)
	s.registerMetrics(mux)
	if s.node != nil {
		mux.HandleFunc("GET /v1/node", s.auth(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, s.node()) }))
	}
	if s.updates != nil {
		s.registerUpdates(mux)
	}
	if s.restart != nil {
		mux.HandleFunc("POST /v1/node/restart", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			if s.restartCheck != nil {
				if err := s.restartCheck(); err != nil {
					// pao keeps running as it is
					writeError(w, http.StatusConflict, err.Error())
					return
				}
			}
			s.restart()
			w.WriteHeader(http.StatusAccepted)
		}))
	}
	for _, m := range s.mounts {
		mux.Handle(m.path, m.h)
	}
	return mux
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got, hasScheme := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if hasScheme && subtle.ConstantTimeCompare([]byte(got), s.token) == 1 {
			next(w, r)
			return
		}
		// The management UI's session is the operator's too (ADR-0047 point 4).
		// A call that changes something must also come from the UI's own page,
		// which a page on another site that makes the browser send the cookie
		// cannot fake.
		if !hasScheme && s.sessions != nil && s.sessions.Authorized(r) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead && !webui.FromUI(r) {
				writeError(w, http.StatusForbidden, "a change from the UI must come from its own page")
				return
			}
			next(w, r)
			return
		}
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeError(w, http.StatusUnauthorized, "unauthorized")
	}
}

type targetJSON struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type postMessageRequest struct {
	Sender     string     `json:"sender"`
	Text       string     `json:"text"`
	Target     targetJSON `json:"target"`
	Reply      string     `json:"reply"`
	ReplyQuote string     `json:"reply_quote"`
}

type resultJSON struct {
	Agent    string `json:"agent"`
	Launched bool   `json:"launched"`
	Error    string `json:"error,omitempty"`
}

type deliveryJSON struct {
	ID      string       `json:"id,omitempty"`
	Results []resultJSON `json:"results"`
	// Reply is the answer to a /pao command that routed nothing, for the sender.
	Reply string `json:"reply,omitempty"`
}

func (s *Server) postMessage(w http.ResponseWriter, r *http.Request) {
	var req postMessageRequest
	if !decode(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		writeError(w, http.StatusBadRequest, "text is required")
		return
	}
	kind, ok := parseKind(req.Target.Kind)
	if !ok {
		writeError(w, http.StatusBadRequest, `target.kind must be "name" or "tag"`)
		return
	}
	sender := req.Sender
	if sender == "" {
		sender = defaultSender
	}

	in := comm.Inbound{
		Source:     Source,
		Sender:     sender,
		Text:       req.Text,
		Kind:       core.MessageContent,
		Reply:      req.Reply,
		ReplyQuote: req.ReplyQuote,
		Target:     core.Target{Kind: kind, Value: req.Target.Value},
	}
	// A /pao command is pao's, whatever the target (ADR-0026 point 1).
	reply, cd, isCommand, err := s.layer.CommandAsOperator(r.Context(), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	if isCommand && cd == nil {
		writeJSON(w, http.StatusOK, deliveryJSON{Results: []resultJSON{}, Reply: reply})
		return
	}
	var d comm.Delivery
	if isCommand {
		d = *cd
	} else if d, err = s.layer.ReceiveAsOperator(r.Context(), in); err != nil {
		s.fail(w, err)
		return
	}
	out := deliveryJSON{ID: d.Message.ID, Results: []resultJSON{}}
	for _, res := range d.Results {
		rj := resultJSON{Agent: res.Agent, Launched: res.Launched}
		if res.Err != nil {
			rj.Error = res.Err.Error()
		}
		out.Results = append(out.Results, rj)
	}
	writeJSON(w, http.StatusOK, out)
}

type reactionRequest struct {
	ID    string `json:"id"`
	By    string `json:"by"`
	Emoji string `json:"emoji"`
}

func (s *Server) postReaction(w http.ResponseWriter, r *http.Request) {
	var req reactionRequest
	if !decode(w, r, &req) {
		return
	}
	if req.ID == "" || req.Emoji == "" {
		writeError(w, http.StatusBadRequest, "id and emoji are required")
		return
	}
	by := req.By
	if by == "" {
		by = defaultSender
	}
	if err := s.layer.React(req.ID, by, req.Emoji); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": req.ID})
}

type decisionRequest struct {
	ID       string `json:"id"`
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	// Scope is what an "always" remembers of a command: empty for exactly
	// it, "any" for it with any arguments (ADR-0091).
	Scope string `json:"scope"`
}

// postDecision is the channel's answer button: allow, always (allow and
// remember) or deny a question the gate put to the operator.
func (s *Server) postDecision(w http.ResponseWriter, r *http.Request) {
	var req decisionRequest
	if !decode(w, r, &req) {
		return
	}
	if s.decider == nil {
		writeError(w, http.StatusNotFound, "no gate is configured on this node")
		return
	}
	rest := req.Reason
	if req.Decision == "always" {
		rest = req.Scope
	}
	ans, ok := gate.ParseAnswer(req.Decision, rest)
	if !ok {
		writeError(w, http.StatusBadRequest, `decision must be "allow", "always" or "deny", and an always's scope "any" or none`)
		return
	}
	if req.ID == "" {
		writeError(w, http.StatusBadRequest, "id is required")
		return
	}
	if err := s.decider.Answer(req.ID, ans); err != nil {
		if errors.Is(err, gate.ErrNoSuchQuestion) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": req.ID, "decision": req.Decision})
}

// MessageJSON is a message as it appears on the stream.
type MessageJSON struct {
	ID     string    `json:"id"`
	Time   time.Time `json:"time"`
	Sender string    `json:"sender"`
	Kind   string    `json:"kind"`
	Text   string    `json:"text"`
	Reply  string    `json:"reply,omitempty"`
	// Label, when set, is shown before the text in place of the sender's name.
	Label string `json:"label,omitempty"`
	// Notice, on pao's own notice, is its level by name: info, warn or error.
	// It is absent on every other message, so an info notice is told apart
	// from a message that is no notice (#1052).
	Notice string `json:"notice,omitempty"`
}

// messageJSON is m as it appears on the stream.
func messageJSON(m core.Message) MessageJSON {
	j := MessageJSON{ID: m.ID, Time: m.Time, Sender: m.Sender, Kind: string(m.Kind), Text: m.Text, Reply: m.Reply, Label: m.Label}
	if m.Notice != nil {
		j.Notice = m.Notice.Level.String()
	}
	return j
}

// Message is the message j carries, as a client shows it: its sender, text
// and label, and for a notice its level. A level this build does not know
// leaves the message no notice.
func (j MessageJSON) Message() core.Message {
	m := core.Message{ID: j.ID, Time: j.Time, Sender: j.Sender, Kind: core.MessageKind(j.Kind), Text: j.Text, Reply: j.Reply, Label: j.Label}
	if j.Notice != "" {
		if l, err := core.ParseNoticeLevel(j.Notice); err == nil {
			m.Notice = &core.Notice{Level: l}
		}
	}
	return m
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	ch := make(chan core.Message, subscriberBuf)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if _, still := s.subs[ch]; still {
			delete(s.subs, ch)
			close(ch)
		}
		s.mu.Unlock()
	}()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	fl.Flush()

	var beat <-chan time.Time
	if s.heartbeat > 0 {
		t := time.NewTicker(s.heartbeat)
		defer t.Stop()
		beat = t.C
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			fl.Flush()
		case m, open := <-ch:
			if !open {
				return // dropped as too slow; the client reconnects
			}
			b, err := json.Marshal(messageJSON(m))
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "id: %s\nevent: message\ndata: %s\n\n", m.ID, b)
			fl.Flush()
		}
	}
}

// fail answers with the error's status. An unexpected error is logged and the
// client gets a generic message, not the internals.
func (s *Server) fail(w http.ResponseWriter, err error) {
	status := statusFor(err)
	if status == http.StatusInternalServerError {
		slog.Error("local channel request failed", "error", err)
		writeError(w, status, "internal error")
		return
	}
	writeError(w, status, err.Error())
}

func parseKind(s string) (core.TargetKind, bool) {
	switch s {
	case "name":
		return core.ByName, true
	case "tag":
		return core.ByTag, true
	}
	return 0, false
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, core.ErrNoTarget):
		return http.StatusBadRequest
	case errors.Is(err, core.ErrNoMatch), errors.Is(err, msgstore.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, msgstore.ErrUnresolved), errors.Is(err, msgstore.ErrAmbiguous):
		return http.StatusUnprocessableEntity
	}
	return http.StatusInternalServerError
}

func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// WithUploads protects every tus request with the local operator check.
func WithUploads(h http.HandlerFunc) Option {
	return func(s *Server) { s.uploads = h }
}
