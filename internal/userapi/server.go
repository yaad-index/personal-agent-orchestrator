// Package userapi serves the user surface (ADR-0162): the /me UI and its API,
// on a listener of their own (ui.user_listen), for the people the admin
// added. A person signs in with a one-time code pao sends to their private
// chat, and every route acts for them alone.
//
// It is HTTP only: routing, sign-in and the translation of requests. What a
// person sees and may do is decided by the same feature packages the admin
// API and chat call (reach, agentops, streams, answers, catalog, chanconf and
// the task service), each given the person as the caller. No admin route is
// served here: the admin API stays on the local listen address.
package userapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agentops"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/webauth"
)

// Prefix is where the user surface's page is served; its API is under APIPrefix.
const (
	Prefix    = "/me/"
	APIPrefix = "/me/api/"
)

const maxBody = 1 << 16

// Agents is the agent feature (agentops.Service).
type Agents interface {
	List(ctx context.Context, c reach.Caller) []agentops.Agent
	Spawn(ctx context.Context, c reach.Caller, sr apitypes.SpawnRequestJSON) (string, error)
	LaunchChannels(c reach.Caller) []string
}

// Lifecycle starts, stops and restarts an agent the caller controls, the one
// the admin API and chat use (ADR-0160).
type Lifecycle interface {
	Start(ctx context.Context, who access.Subject, name string) error
	Stop(ctx context.Context, who access.Subject, name string) error
	Restart(ctx context.Context, who access.Subject, name string) error
}

// Watcher follows an agent's transcript (streams.Service).
type Watcher interface {
	Watch(ctx context.Context, c reach.Caller, agent string, level, entries int, opened func(), emit func(apitypes.WatchLineJSON) error) error
}

// Answers lists and answers the gate's questions (answers.Service).
type Answers interface {
	Questions(c reach.Caller) []apitypes.QuestionJSON
	Decide(ctx context.Context, c reach.Caller, id, decision, reason string) error
}

// Catalog is the tags and profiles the caller may launch with (catalog.Service).
type Catalog interface {
	HeldTags(ctx context.Context, c reach.Caller) ([]apitypes.TagJSON, error)
	LaunchProfiles(ctx context.Context, c reach.Caller) ([]apitypes.LaunchProfileJSON, error)
}

// Conversations is the channels the caller manages (chanconf.Service); nil
// where the node manages no file, and so has none a person added.
type Conversations interface {
	List(ctx context.Context, c reach.Caller) (apitypes.ChannelConfigListJSON, error)
}

// Tasks is the task service's reading, under its own checks.
type Tasks interface {
	List(ctx context.Context, who access.Subject) ([]apitypes.TaskJSON, error)
	Get(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error)
}

// Features is what the user surface runs: the features the admin API and
// chat call, each deciding for itself what the person reaches.
type Features struct {
	Agents        Agents
	Life          Lifecycle
	Watch         Watcher
	Answers       Answers
	Catalog       Catalog
	Conversations Conversations
	Tasks         Tasks
}

// People says who can sign in: a person the admin added, read afresh, so a
// person removed is signed out at their next request. Since is when the
// person was added: a person removed and added again under the same name is
// someone new, and a session or code from before then is not theirs.
type People interface {
	Since(name string) (time.Time, bool)
}

// Sender sends text to a person's private chat alone (comm.Layer.SendPrivate).
type Sender interface {
	SendPrivate(ctx context.Context, person, text string) error
}

// Config is the user surface's settings (ui.* in pao.yaml).
type Config struct {
	// CodeTTL is how long a sign-in code lasts.
	CodeTTL time.Duration
	// Origins lists exact browser origins for the user listener.
	Origins []string
	// TrustedProxies identifies direct peers trusted by the user listener.
	TrustedProxies []netip.Prefix
	// ClientHeader names the client IP header supplied by trusted user listener peers.
	ClientHeader string
	// Heartbeat is how often an idle watch gets a comment line; zero sends none.
	Heartbeat time.Duration
}

// Server serves the user surface.
type Server struct {
	cfg      Config
	f        Features
	people   People
	sender   Sender
	sessions *webauth.Sessions
	page     http.Handler
	codes    *codes
	// askLimit and nameLimit bound asking for codes, by client address and by
	// the name asked for; entryLimit bounds entering them, by client address.
	askLimit, nameLimit, entryLimit *limiter
	failDelay                       time.Duration
	// recheck is how often an open watch checks its session and person.
	recheck time.Duration
	// ctx is the codes being sent's, cancelled by Close; wg waits for them.
	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup
}

// New returns the user surface, its sessions in sessions and its page served by page.
func New(cfg Config, f Features, people People, sender Sender, sessions *webauth.Sessions, page http.Handler) *Server {
	now := time.Now
	if cfg.CodeTTL <= 0 {
		cfg.CodeTTL = config.DefaultUserCodeTTL
	}
	ctx, stop := context.WithCancel(context.Background())
	return &Server{
		ctx: ctx, stop: stop,
		cfg: cfg, f: f, people: people, sender: sender, sessions: sessions, page: page,
		codes:      newCodes(cfg.CodeTTL, now),
		askLimit:   newLimiter(10, 15*time.Minute, now),
		nameLimit:  newLimiter(3, 15*time.Minute, now),
		entryLimit: newLimiter(10, 15*time.Minute, now),
		failDelay:  time.Second,
		recheck:    recheck,
	}
}

// Wait waits for the codes being sent to be sent.
func (s *Server) Wait() { s.wg.Wait() }

// Close stops the codes being sent and waits for them to return. Call it once
// the listener is closed, so no code is asked for after.
func (s *Server) Close() {
	s.stop()
	s.wg.Wait()
}

// Handler serves the page at Prefix and the API at APIPrefix, and nothing
// else: every other path is not found.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	api := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, s.fromUI(h)) }
	me := func(pattern string, h func(http.ResponseWriter, *http.Request, reach.Caller)) {
		mux.HandleFunc(pattern, s.fromUI(s.signedIn(h)))
	}

	api("POST "+APIPrefix+"code", s.askCode)
	api("POST "+APIPrefix+"signin", s.signIn)
	api("POST "+APIPrefix+"signout", s.signOut)
	me("GET "+APIPrefix+"session", func(w http.ResponseWriter, _ *http.Request, c reach.Caller) {
		writeJSON(w, http.StatusOK, SessionJSON{Person: c.Person})
	})

	me("GET "+APIPrefix+"agents", s.listAgents)
	me("POST "+APIPrefix+"agents", s.launch)
	me("POST "+APIPrefix+"agents/{name}/{action}", s.agentAction)
	me("GET "+APIPrefix+"agents/{name}/watch", s.watch)
	me("GET "+APIPrefix+"launch", s.launchOptions)
	me("GET "+APIPrefix+"conversations", s.conversations)
	me("GET "+APIPrefix+"tasks", s.listTasks)
	me("GET "+APIPrefix+"tasks/{id}", s.getTask)
	me("GET "+APIPrefix+"questions", s.questions)
	me("POST "+APIPrefix+"questions/{id}", s.answer)
	mux.HandleFunc(APIPrefix, func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})

	if s.page != nil {
		mux.Handle(Prefix, s.page)
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, Prefix, http.StatusFound)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webauth.SecurityHeaders(w)
		if r.URL.Path == strings.TrimSuffix(Prefix, "/") {
			http.Redirect(w, r, Prefix, http.StatusFound)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) allowedUIRequest(r *http.Request) bool {
	if len(s.cfg.Origins) == 0 {
		return webauth.FromUI(r)
	}
	if r.Header.Get(webauth.Header) != "1" {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return r.Method == http.MethodGet || r.Method == http.MethodHead
	}
	return len(origins) == 1 && slices.Contains(s.cfg.Origins, origins[0])
}

// fromUI admits an API call only from the user UI's own page: it carries the
// header a page on another site cannot add. With Origins set, changing calls
// need exactly one listed Origin. GET and HEAD may omit it. Without Origins,
// any Origin must match this Host. Responses are never cached.
func (s *Server) fromUI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !s.allowedUIRequest(r) {
			writeError(w, http.StatusForbidden, "a call must come from the user UI's own page")
			return
		}
		next(w, r)
	}
}

// signedIn runs next for the person the session is of, while they are still
// a person the admin added. The caller is that person and never the admin,
// whatever flag they carry: admin work is done on the admin surface.
func (s *Server) signedIn(next func(http.ResponseWriter, *http.Request, reach.Caller)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, ok := s.current(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "sign in first")
			return
		}
		next(w, r, reach.Person(sess.Subject))
	}
}

// NewHTTPServer serves h as the user listener does: meant for the internet,
// so a request has a short while to arrive, headers are kept small and an idle
// connection is closed. The read limit bounds reading the request alone, so a
// watch, which only writes once it is read, goes on past it.
func NewHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
	}
}

// current is the session the request carries, while it is live and of the
// person the admin has now under that name. A session of a person since
// removed, or removed and added again, is ended.
func (s *Server) current(r *http.Request) (webauth.Session, bool) {
	sess, ok := s.sessions.Lookup(r)
	if !ok {
		return webauth.Session{}, false
	}
	since, known := s.people.Since(sess.Subject)
	if !known || !sess.Since.Equal(since) {
		s.sessions.Revoke(sess.ID)
		return webauth.Session{}, false
	}
	return sess, true
}

// AgentJSON is one of the person's agents.
type AgentJSON struct {
	Name  string   `json:"name"`
	Tags  []string `json:"tags"`
	State string   `json:"state"`
	Mode  string   `json:"mode,omitempty"`
}

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request, c reach.Caller) {
	out := []AgentJSON{}
	for _, a := range s.f.Agents.List(r.Context(), c) {
		out = append(out, AgentJSON{Name: a.Name, Tags: a.Tags, State: a.State, Mode: a.Mode})
	}
	writeJSON(w, http.StatusOK, out)
}

// launchRequest is what a person launches an agent with: no seed, take-over,
// owner or mode, which are the admin's (ADR-0160).
type launchRequest struct {
	Profile string   `json:"profile"`
	Name    string   `json:"name"`
	Channel string   `json:"channel"`
	Tags    []string `json:"tags,omitempty"`
}

// LaunchedJSON is the agent a launch started.
type LaunchedJSON struct {
	Name string `json:"name"`
}

func (s *Server) launch(w http.ResponseWriter, r *http.Request, c reach.Caller) {
	var req launchRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Profile == "" || req.Channel == "" {
		writeError(w, http.StatusBadRequest, "a launch names a profile and one of your channels")
		return
	}
	name, err := s.f.Agents.Spawn(r.Context(), c, apitypes.SpawnRequestJSON{Profile: req.Profile, Name: req.Name, Channel: req.Channel, Tags: req.Tags})
	// An agent made that was not ready in time is still launched.
	launched := err == nil || errors.Is(err, apitypes.ErrNotReady) && name != ""
	if !launched {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, LaunchedJSON{Name: name})
}

func (s *Server) agentAction(w http.ResponseWriter, r *http.Request, c reach.Caller) {
	var do func(context.Context, access.Subject, string) error
	switch r.PathValue("action") {
	case "start":
		do = s.f.Life.Start
	case "stop":
		do = s.f.Life.Stop
	case "restart":
		do = s.f.Life.Restart
	default:
		writeError(w, http.StatusNotFound, "an agent action is start, stop or restart")
		return
	}
	if err := do(r.Context(), c.Subject(), r.PathValue("name")); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// LaunchJSON is what the person may launch with.
type LaunchJSON struct {
	Profiles []apitypes.LaunchProfileJSON `json:"profiles"`
	Tags     []apitypes.TagJSON           `json:"tags"`
	Channels []string                     `json:"channels"`
}

func (s *Server) launchOptions(w http.ResponseWriter, r *http.Request, c reach.Caller) {
	profiles, err := s.f.Catalog.LaunchProfiles(r.Context(), c)
	if err != nil {
		fail(w, err)
		return
	}
	tags, err := s.f.Catalog.HeldTags(r.Context(), c)
	if err != nil {
		fail(w, err)
		return
	}
	out := LaunchJSON{Profiles: profiles, Tags: tags, Channels: s.f.Agents.LaunchChannels(c)}
	if out.Profiles == nil {
		out.Profiles = []apitypes.LaunchProfileJSON{}
	}
	if out.Tags == nil {
		out.Tags = []apitypes.TagJSON{}
	}
	writeJSON(w, http.StatusOK, out)
}

// ConversationJSON is a channel the person added and owns, without where the
// node keeps it.
type ConversationJSON struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Target   string `json:"target,omitempty"`
	Applied  bool   `json:"applied"`
}

func (s *Server) conversations(w http.ResponseWriter, r *http.Request, c reach.Caller) {
	out := []ConversationJSON{}
	if s.f.Conversations == nil {
		// a node with no file it manages has no channels a person added
		writeJSON(w, http.StatusOK, out)
		return
	}
	l, err := s.f.Conversations.List(r.Context(), c)
	if err != nil {
		fail(w, err)
		return
	}
	for _, ch := range l.Channels {
		out = append(out, ConversationJSON{Name: ch.Name, Provider: ch.Provider, Target: ch.Target, Applied: ch.Applied})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request, c reach.Caller) {
	ts, err := s.f.Tasks.List(r.Context(), c.Subject())
	if err != nil {
		fail(w, err)
		return
	}
	if ts == nil {
		ts = []apitypes.TaskJSON{}
	}
	writeJSON(w, http.StatusOK, ts)
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request, c reach.Caller) {
	t, err := s.f.Tasks.Get(r.Context(), c.Subject(), r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) questions(w http.ResponseWriter, _ *http.Request, c reach.Caller) {
	writeJSON(w, http.StatusOK, s.f.Answers.Questions(c))
}

// answerRequest answers a question: allow, always (with its scope) or deny
// (with the reason the agent reads).
type answerRequest struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
	Scope    string `json:"scope,omitempty"`
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request, c reach.Caller) {
	var req answerRequest
	if !decode(w, r, &req) {
		return
	}
	rest := req.Reason
	if req.Decision == "always" {
		rest = req.Scope
	}
	if _, ok := gate.ParseAnswer(req.Decision, rest); !ok {
		writeError(w, http.StatusBadRequest, `decision must be "allow", "always" or "deny", and an always's scope "any" or none`)
		return
	}
	if err := s.f.Answers.Decide(r.Context(), c, r.PathValue("id"), req.Decision, rest); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// status is the status of a refusal a feature gave; anything else is the
// node's own failure.
func status(err error) int {
	switch {
	case errors.Is(err, apitypes.ErrNotFound), errors.Is(err, task.ErrNotFound), errors.Is(err, gate.ErrNoSuchQuestion):
		return http.StatusNotFound
	case errors.Is(err, apitypes.ErrConflict):
		return http.StatusConflict
	case errors.Is(err, apitypes.ErrBadRequest), errors.Is(err, task.ErrBadRequest):
		return http.StatusBadRequest
	case errors.Is(err, apitypes.ErrForbidden), errors.Is(err, task.ErrDenied):
		return http.StatusForbidden
	case errors.Is(err, apitypes.ErrNotReady):
		return http.StatusBadGateway
	case errors.Is(err, apitypes.ErrBusy):
		return http.StatusTooManyRequests
	}
	return http.StatusInternalServerError
}

// fail answers a feature's refusal with its status and words. Any other error
// may name what is on the node, such as a path: it is logged for the admin,
// and the person is told only that it failed.
func fail(w http.ResponseWriter, err error) {
	code := status(err)
	if code == http.StatusInternalServerError {
		slog.Error("a user UI request failed", "error", err)
		writeError(w, code, "the node could not do that; the admin can read why in its log")
		return
	}
	writeError(w, code, err.Error())
}

func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		writeError(w, http.StatusBadRequest, "the body is not the JSON this call takes")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
