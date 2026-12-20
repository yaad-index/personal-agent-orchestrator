package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const (
	tok     = "TOK-SECRET.abc"
	selfID  = "900"
	guildID = "500"
)

// service is a fake of the chat service: its gateway, which says hello, takes
// the bot's identify and answers with ready, then pushes the messages a test
// sends; and its HTTP API, which records the messages posted and opens
// private conversations with the people it knows.
type service struct {
	t  *testing.T
	ts *httptest.Server

	mu       sync.Mutex
	conn     *websocket.Conn
	connects int
	seq      int
	identify map[string]any
	ready    chan struct{}
	// people are the user ids a private conversation can be opened with; the
	// conversation's id is "7" and the user's id.
	people   map[string]bool
	dmOpens  []string
	posts    []post
	nextID   int
	refuseMD bool // refuse a post that carries bold markup with a bad request
	failPost int  // answer posts with this status
	dmStatus int  // answer a private conversation's opening with this status
	// closeWith, when set, closes the gateway with this code instead of ready.
	closeWith int
	// edits are the messages the bot changed; answers what it said to presses
	// (acknowledgements, answers, follow-ups and take-backs), in order.
	edits    []call
	answers  []call
	failEdit bool
	// botPresser makes the next press a bot's.
	botPresser bool
	// content is what the fake's file host serves, by path; downloads are the
	// credentials each download carried.
	content   map[string]string
	downloads []string
}

// cdn serves an attachment's content by its path, and records who asked.
func (s *service) cdn(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.downloads = append(s.downloads, r.Header.Get("Authorization"))
	data, ok := s.content[r.URL.Path]
	s.mu.Unlock()
	if r.URL.Query().Get("endless") != "" {
		// a body that never ends, until the reader goes away
		for {
			if _, err := io.WriteString(w, strings.Repeat("x", 1024)); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			default:
			}
		}
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.URL.Query().Get("nolength") == "" {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	} else {
		w.(http.Flusher).Flush() // the length is not said: the body is chunked
	}
	_, _ = io.WriteString(w, data)
}

// call is one request to the fake: its method, path and body.
type call struct {
	Method, Path string
	Body         map[string]any
	Files        []upload
}

func (c call) content() string { s, _ := c.Body["content"].(string); return s }

// interaction answers the requests about a press, which carry the press's own
// token in the path and no credential.
func (s *service) interaction(w http.ResponseWriter, r *http.Request, path string) {
	if r.Header.Get("Authorization") != "" {
		http.Error(w, "unexpected credential", http.StatusBadRequest)
		return
	}
	in, files := readBody(r)
	s.mu.Lock()
	s.answers = append(s.answers, call{Method: r.Method, Path: path, Body: in, Files: files})
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodPost:
		if strings.HasSuffix(path, "/callback") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.WriteString(w, `{"id":"2","channel_id":"1","type":0,"content":"","author":{"id":"`+selfID+`","username":"bot"}}`)
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	default:
		_, _ = io.WriteString(w, `{"id":"3","channel_id":"1","type":0,"content":"","author":{"id":"`+selfID+`","username":"bot"}}`)
	}
}

func (s *service) said() []call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]call(nil), s.answers...)
}

func (s *service) changed() []call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]call(nil), s.edits...)
}

// pushPress sends the bot a press of the button carrying command, under message
// msgID in channel, by presser; in a group when guild is set.
func (s *service) pushPress(presser, channel, msgID, command string, guild bool) {
	s.t.Helper()
	who := map[string]any{"id": presser, "username": "u" + presser, "global_name": "Person " + presser}
	s.mu.Lock()
	who["bot"] = s.botPresser
	s.mu.Unlock()
	m := msg(msgID, channel, selfID, "question")
	ch := map[string]any{"id": channel, "type": 1}
	d := map[string]any{
		"id": "800", "application_id": selfID, "type": 3, "token": "PRESS-TOKEN", "version": 1,
		"data": map[string]any{"custom_id": command, "component_type": 2}, "message": m, "channel": ch,
		"entitlements": []any{}, "authorizing_integration_owners": map[string]any{}, "context": 0,
	}
	if guild {
		ch["type"], ch["guild_id"] = 0, guildID
		d["guild_id"] = guildID
		d["member"] = map[string]any{"user": who, "roles": []any{}, "joined_at": "2026-01-01T00:00:00Z", "permissions": "0"}
	} else {
		d["user"] = who
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	require.NotNil(s.t, s.conn, "the gateway is not open")
	s.seq++
	require.NoError(s.t, s.conn.WriteJSON(map[string]any{"op": 0, "t": "INTERACTION_CREATE", "s": s.seq, "d": d}))
}

// post is one message the bot posted.
type post struct {
	Channel string
	Body    map[string]any
	Files   []upload
}

// upload is a file sent with a message: its name and content.
type upload struct{ Name, Data string }

// readBody reads a request's JSON, or, for one that uploads files, its JSON
// part and its files.
func readBody(r *http.Request) (map[string]any, []upload) {
	var in map[string]any
	mt, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt != "multipart/form-data" {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &in)
		return in, nil
	}
	var files []upload
	mr := multipart.NewReader(r.Body, params["boundary"])
	for {
		part, err := mr.NextPart()
		if err != nil {
			return in, files
		}
		data, _ := io.ReadAll(part)
		if part.FormName() == "payload_json" {
			_ = json.Unmarshal(data, &in)
			continue
		}
		files = append(files, upload{Name: part.FileName(), Data: string(data)})
	}
}

func (p post) content() string { s, _ := p.Body["content"].(string); return s }

func newService(t *testing.T) *service {
	s := &service{t: t, people: map[string]bool{}, nextID: 1000, ready: make(chan struct{}, 8), content: map[string]string{}}
	s.ts = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.ts.Close)
	return s
}

func (s *service) api() string     { return s.ts.URL + "/api/v10" }
func (s *service) gateway() string { return "ws" + strings.TrimPrefix(s.ts.URL, "http") + "/gw" }

func (s *service) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/gw" {
		s.gw(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/cdn/") {
		s.cdn(w, r)
		return
	}
	if path := strings.TrimPrefix(r.URL.Path, "/api/v10"); strings.HasPrefix(path, "/interactions/") || strings.HasPrefix(path, "/webhooks/") {
		s.interaction(w, r, path)
		return
	}
	if r.Header.Get("Authorization") != "Bot "+tok {
		http.Error(w, `{"code":0,"message":"401: Unauthorized"}`, http.StatusUnauthorized)
		return
	}
	in, files := readBody(r)
	path := strings.TrimPrefix(r.URL.Path, "/api/v10")
	w.Header().Set("Content-Type", "application/json")
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && path == "/users/@me/channels":
		who, _ := in["recipient_id"].(string)
		s.dmOpens = append(s.dmOpens, who)
		if s.dmStatus != 0 {
			w.WriteHeader(s.dmStatus)
			_, _ = io.WriteString(w, `{"code":50007,"message":"Cannot send messages to this user"}`)
			return
		}
		if !s.people[who] {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"code":50033,"message":"Invalid Recipient(s)"}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"7`+who+`","type":1,"recipients":[{"id":"`+who+`","username":"p"}]}`)
	case r.Method == http.MethodPatch && strings.HasPrefix(path, "/channels/") && strings.Contains(path, "/messages/"):
		s.edits = append(s.edits, call{Method: r.Method, Path: path, Body: in})
		if s.failEdit {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"code":50005,"message":"Cannot edit a message authored by another user"}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"1","channel_id":"1","type":0,"content":"","author":{"id":"`+selfID+`","username":"bot"}}`)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/channels/") && strings.HasSuffix(path, "/messages"):
		ch := strings.TrimSuffix(strings.TrimPrefix(path, "/channels/"), "/messages")
		content, _ := in["content"].(string)
		if s.failPost != 0 {
			w.WriteHeader(s.failPost)
			_, _ = io.WriteString(w, `{"code":50013,"message":"Missing Permissions"}`)
			return
		}
		if units(content) > DefaultMessageLimit {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"code":50035,"message":"Invalid Form Body: must be 2000 or fewer in length"}`)
			return
		}
		if s.refuseMD && strings.Contains(content, "**") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"code":50035,"message":"Invalid Form Body"}`)
			return
		}
		s.posts = append(s.posts, post{Channel: ch, Body: in, Files: files})
		s.nextID++
		_, _ = io.WriteString(w, `{"id":"`+strconv.Itoa(s.nextID)+`","channel_id":"`+ch+`","type":0,"content":"","author":{"id":"`+selfID+`","username":"bot"}}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"code":0,"message":"404: Not Found"}`)
	}
}

var upgrader = websocket.Upgrader{}

func (s *service) gw(w http.ResponseWriter, r *http.Request) {
	c, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.connects++
	closeWith := s.closeWith
	s.mu.Unlock()
	if err := c.WriteJSON(map[string]any{"op": 10, "d": map[string]any{"heartbeat_interval": 45000}}); err != nil {
		return
	}
	for {
		var m struct {
			Op int             `json:"op"`
			D  json.RawMessage `json:"d"`
		}
		if err := c.ReadJSON(&m); err != nil {
			return
		}
		switch m.Op {
		case 1:
			s.mu.Lock()
			_ = c.WriteJSON(map[string]any{"op": 11})
			s.mu.Unlock()
		case 2:
			if closeWith != 0 {
				_ = c.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(closeWith, "refused"))
				_ = c.Close()
				return
			}
			var id map[string]any
			_ = json.Unmarshal(m.D, &id)
			s.mu.Lock()
			s.identify, s.conn = id, c
			s.seq++
			err := c.WriteJSON(map[string]any{"op": 0, "t": "READY", "s": s.seq, "d": map[string]any{
				"v": 10, "user": map[string]any{"id": selfID, "username": "bot", "bot": true},
				"guilds": []any{}, "session_id": "sess", "resume_gateway_url": s.gateway(), "shard": []int{0, 1},
				"application": map[string]any{"id": selfID, "flags": 0},
			}})
			s.mu.Unlock()
			if err == nil {
				s.ready <- struct{}{}
			}
		}
	}
}

// push sends the bot one message as the gateway does.
func (s *service) push(m map[string]any) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	require.NotNil(s.t, s.conn, "the gateway is not open")
	s.seq++
	require.NoError(s.t, s.conn.WriteJSON(map[string]any{"op": 0, "t": "MESSAGE_CREATE", "s": s.seq, "d": m}))
}

func (s *service) sent() []post {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]post(nil), s.posts...)
}

func (s *service) opens() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.dmOpens...)
}

// msg is a message as the gateway describes it.
func msg(id, channel, author, content string) map[string]any {
	return map[string]any{
		"id": id, "channel_id": channel, "type": 0, "content": content, "flags": 0,
		"author":      map[string]any{"id": author, "username": "u" + author, "global_name": "Person " + author},
		"attachments": []any{}, "embeds": []any{}, "mentions": []any{}, "mention_roles": []any{},
		"timestamp": "2026-12-02T08:00:00.000000+00:00", "tts": false, "mention_everyone": false, "pinned": false,
	}
}

// inGuild puts a message in a group channel.
func inGuild(m map[string]any) map[string]any { m["guild_id"] = guildID; return m }

// handler is the layer as far as the adapter sees it.
type handler struct {
	mu         sync.Mutex
	got        []comm.ChannelInbound
	res        comm.ChannelResult
	err        error
	recipients []string
	defaults   map[string]string
	seen       chan struct{}
}

func newHandler() *handler {
	return &handler{seen: make(chan struct{}, 64), defaults: map[string]string{}}
}

func (h *handler) ReceiveFromChannel(_ context.Context, in comm.ChannelInbound) (comm.ChannelResult, error) {
	h.mu.Lock()
	h.got = append(h.got, in)
	res, err := h.res, h.err
	h.mu.Unlock()
	h.seen <- struct{}{}
	return res, err
}

func (h *handler) Destinations(string, core.Message) []string { return h.recipients }
func (h *handler) NativeOf(string, string) (string, bool)     { return "", false }
func (h *handler) DefaultAgent(channel string) (string, bool) {
	a, ok := h.defaults[channel]
	return a, ok
}
func (h *handler) DefaultAgentIn(channel, _ string) (string, bool) { return h.DefaultAgent(channel) }

func (h *handler) inbound() []comm.ChannelInbound {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]comm.ChannelInbound(nil), h.got...)
}

func (h *handler) set(res comm.ChannelResult, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.res, h.err = res, err
}

// wait waits for the layer to be handed n more inbounds.
func (h *handler) wait(t *testing.T, n int) {
	t.Helper()
	for range n {
		select {
		case <-h.seen:
		case <-time.After(5 * time.Second):
			t.Fatal("no inbound reached the layer")
		}
	}
}

func spec(s *service, opts map[string]any) adapter.Spec {
	o := map[string]any{"api": s.api(), "gateway": s.gateway()}
	for k, v := range opts {
		o[k] = v
	}
	return adapter.Spec{Name: "dc", Kind: "gateway", Credential: tok, Options: o, Channels: []string{"chat"}}
}

// start runs an adapter against the fake until the test ends, once its
// gateway is ready.
func start(t *testing.T, s *service, h *handler) *Adapter {
	t.Helper()
	a, err := newAdapter(spec(s, nil), h)
	require.NoError(t, err)
	a.openRetry = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = a.Run(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("Run did not stop")
		}
	})
	select {
	case <-s.ready:
	case <-time.After(10 * time.Second):
		t.Fatal("the gateway never became ready")
	}
	require.Eventually(t, func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.self != 0 }, 5*time.Second, 10*time.Millisecond)
	return a
}

// sentEventually waits for n messages to have been posted.
func (s *service) sentEventually(t *testing.T, n int) []post {
	t.Helper()
	require.Eventually(t, func() bool { return len(s.sent()) >= n }, 5*time.Second, 10*time.Millisecond)
	return s.sent()
}

// lockedWriter lets the log be read while the adapter writes to it.
type lockedWriter struct {
	w *bytes.Buffer
}

var logMu sync.Mutex

func (l *lockedWriter) Write(p []byte) (int, error) {
	logMu.Lock()
	defer logMu.Unlock()
	return l.w.Write(p)
}

func lockedString(b *bytes.Buffer) string {
	logMu.Lock()
	defer logMu.Unlock()
	return b.String()
}

// paoSays is a line of pao's own as a conversation shows it: marked as pao's,
// with nothing in it read as Markdown.
func paoSays(text string) string { return escape([]rune(core.FromPao(text))) }
