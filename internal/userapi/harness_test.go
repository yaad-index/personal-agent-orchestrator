package userapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agentops"
	"github.com/yaad-index/personal-agent-orchestrator/internal/answers"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chanconf"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/streams"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// The node in these tests: alice and bob, each with an agent, a channel, a
// task and a question waiting on their agent. Every decision is the real
// feature's; only the node's machinery under them is faked.

// allowAll is an access matrix that allows everything, so what a person
// reaches is decided by ownership alone, the rule under test.
type allowAll struct{}

func (allowAll) Allow(access.Subject, access.Action, access.Resource) bool { return true }

var agentsOf = map[string]core.Profile{
	"alice-agent": {Name: "alice-agent", User: "alice", Tags: []string{"work"}},
	"bob-agent":   {Name: "bob-agent", User: "bob", Tags: []string{"work"}},
}

func lookup(name string) (core.Profile, core.State, bool) {
	p, ok := agentsOf[name]
	return p, core.Stopped, ok
}

var agentsReach = reach.Agents{Auth: allowAll{}, Lookup: lookup}

// lifeFake is the node's lifecycle: like the daemon's, it acts only on an
// agent the caller controls, decided by reach.
type lifeFake struct {
	mu   sync.Mutex
	done []string
}

func (l *lifeFake) act(who access.Subject, name, action string) error {
	if err := agentsReach.Agent(who, access.Lifecycle, name); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.done = append(l.done, action+" "+name)
	return nil
}

func (l *lifeFake) Start(_ context.Context, who access.Subject, name string) error {
	return l.act(who, name, "start")
}

func (l *lifeFake) Stop(_ context.Context, who access.Subject, name string) error {
	return l.act(who, name, "stop")
}

func (l *lifeFake) Restart(_ context.Context, who access.Subject, name string) error {
	return l.act(who, name, "restart")
}

// watchControl is the node's stream mechanism: a watch emits one line, or,
// with lines set, each line sent on it until the watch ends. As the node's,
// it refuses a level below 1.
type watchControl struct {
	streams.Control
	lines chan string
}

func (c watchControl) Watch(ctx context.Context, _ access.Subject, p core.Profile, level, _ int, opened func(), emit func(apitypes.WatchLineJSON) error) error {
	if level < 1 {
		return fmt.Errorf("%w: a watch names the level to show, at least 1", apitypes.ErrBadRequest)
	}
	opened()
	if c.lines == nil {
		return emit(apitypes.WatchLineJSON{Text: "hello from " + p.Name})
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case l := <-c.lines:
			if err := emit(apitypes.WatchLineJSON{Text: l}); err != nil {
				return err
			}
		}
	}
}

// convStore holds a channel each person added and owns.
type convStore struct{ chanconf.Store }

func (convStore) List(context.Context) (apitypes.ChannelConfigListJSON, error) {
	return apitypes.ChannelConfigListJSON{ManagedFile: "/node/managed.yaml", Channels: []apitypes.ChannelConfigEntryJSON{
		{ChannelConfigJSON: apitypes.ChannelConfigJSON{Name: "alice-chat", Provider: "tg", Owner: "alice", AddedBy: "alice", Target: "1"}},
		{ChannelConfigJSON: apitypes.ChannelConfigJSON{Name: "bob-chat", Provider: "tg", Owner: "bob", AddedBy: "bob", Target: "2"}},
	}}, nil
}

// catalogFake offers each person a profile and a tag of their own.
type catalogFake struct{}

func (catalogFake) HeldTags(_ context.Context, c reach.Caller) ([]apitypes.TagJSON, error) {
	return []apitypes.TagJSON{{Name: c.Person + "-tag"}}, nil
}

func (catalogFake) LaunchProfiles(_ context.Context, c reach.Caller) ([]apitypes.LaunchProfileJSON, error) {
	return []apitypes.LaunchProfileJSON{{Name: c.Person + "-profile"}}, nil
}

// taskReader is the daemon's translation of the task service, for reading.
type taskReader struct{ svc *task.Service }

func (a taskReader) List(ctx context.Context, who access.Subject) ([]apitypes.TaskJSON, error) {
	es, err := a.svc.List(ctx, who)
	var out []apitypes.TaskJSON
	for _, e := range es {
		out = append(out, apitypes.TaskJSON{Task: e.Task, Folder: e.Folder})
	}
	return out, err
}

func (a taskReader) Get(ctx context.Context, who access.Subject, id string) (apitypes.TaskJSON, error) {
	e, err := a.svc.Get(ctx, who, id)
	if err != nil {
		return apitypes.TaskJSON{}, err
	}
	return apitypes.TaskJSON{Task: e.Task, Folder: e.Folder}, nil
}

// people is who the admin added, and when. A lookup waits for held, when
// set, as a slow identity store would.
type people struct {
	mu    sync.Mutex
	added map[string]time.Time
	held  chan struct{}
	// afterRead, when set, runs once a lookup has read its answer, as an
	// admin command landing just then would.
	afterRead func(name string)
}

func newPeople(names ...string) *people {
	p := &people{added: map[string]time.Time{}}
	for _, n := range names {
		p.add(n)
	}
	return p
}

func (p *people) Since(name string) (time.Time, bool) {
	p.mu.Lock()
	held := p.held
	p.mu.Unlock()
	if held != nil {
		<-held
	}
	p.mu.Lock()
	at, ok := p.added[name]
	after := p.afterRead
	p.mu.Unlock()
	if after != nil {
		after(name)
	}
	return at, ok
}

// add adds the person anew, as someone new if the name was had before.
func (p *people) add(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.added[name] = time.Now()
}

func (p *people) remove(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.added, name)
}

// chat is each person's private chat: what pao sent them.
type chat struct {
	mu   sync.Mutex
	sent map[string][]string
	fail bool
}

func (c *chat) SendPrivate(_ context.Context, person, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail {
		return io.ErrClosedPipe
	}
	if c.sent == nil {
		c.sent = map[string][]string{}
	}
	c.sent[person] = append(c.sent[person], text)
	return nil
}

func (c *chat) last(person string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.sent[person]) == 0 {
		return ""
	}
	return c.sent[person][len(c.sent[person])-1]
}

var codePattern = regexp.MustCompile(`\b(\d{4})-(\d{4})\b`)

// node is a user surface over the test node.
type node struct {
	t       *testing.T
	srv     *Server
	h       http.Handler
	chat    *chat
	life    *lifeFake
	people  *people
	pending *gate.Pending
	// tasks are each person's task id; questions each person's question id.
	tasks, questions map[string]string
	answered         chan gate.Answer
	// lines, when set before the surface is made, are what a watch shows.
	lines chan string
}

func newNode(t *testing.T, cfg Config, opts ...func(*node)) *node {
	t.Helper()
	if cfg.CodeTTL == 0 {
		cfg.CodeTTL = time.Minute
	}
	n := &node{t: t, chat: &chat{}, life: &lifeFake{}, people: newPeople("alice", "bob"),
		tasks: map[string]string{}, questions: map[string]string{}, answered: make(chan gate.Answer, 4)}
	for _, o := range opts {
		o(n)
	}

	// The gate's questions: one waiting on each person's agent.
	n.pending = gate.NewPending(gate.NotifyFunc(func(context.Context, string) error { return nil }))
	n.pending.Owner = func(agent string) string { return agentsOf[agent].User }
	n.pending.Personal = func(string) bool { return true }
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	for _, agent := range []string{"alice-agent", "bob-agent"} {
		go func() {
			if ans, err := n.pending.Ask(ctx, gate.Request{Agent: agent, Tool: "Bash"}, "ls"); err == nil {
				n.answered <- ans
			}
		}()
	}
	require.Eventually(t, func() bool { return len(n.pending.List()) == 2 }, 5*time.Second, 5*time.Millisecond)
	for _, w := range n.pending.List() {
		n.questions[agentsOf[w.Agent].User] = w.ID
	}

	// The tasks: one owned by each person.
	tasks := &task.Service{Store: &task.Store{Root: filepath.Join(t.TempDir(), "tasks")}, Auth: access.OperatorOnly{}, Now: time.Now}
	for _, person := range []string{"alice", "bob"} {
		created, err := tasks.Create(ctx, access.Operator, task.New{Profile: "writer", Title: person + "'s task", Description: "d", Done: "done", Tags: []string{"work"}})
		require.NoError(t, err)
		created.Owner = access.Person(person).String()
		require.NoError(t, tasks.Store.Put(task.FolderOpen, created))
		n.tasks[person] = created.ID
	}

	f := Features{
		Agents: agentops.Service{
			Owners: reach.Owners{Channels: []config.Channel{{Name: "alice-chat", Owner: "alice"}, {Name: "bob-chat", Owner: "bob"}}},
			Reach:  agentsReach,
			Listed: func() []registry.AgentView {
				return []registry.AgentView{{Profile: agentsOf["alice-agent"]}, {Profile: agentsOf["bob-agent"]}}
			},
		},
		Life:          n.life,
		Watch:         streams.Service{Agents: agentsReach, Control: watchControl{lines: n.lines}},
		Answers:       answers.Service{Gate: n.pending, Waiting: n.pending},
		Catalog:       catalogFake{},
		Conversations: chanconf.Service{Store: convStore{}},
		Tasks:         taskReader{tasks},
	}
	n.srv = New(cfg, f, n.people, n.chat, NewSessions(time.Hour, len(cfg.TrustedProxies) > 0), nil)
	n.srv.failDelay = 0
	n.h = n.srv.Handler()
	return n
}

// do sends a call from the user UI's page, with the session cookie if any.
func (n *node) do(method, path string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
	n.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(n.t, err)
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, path, rd)
	r.Header.Set("X-Pao-UI", "1")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	n.h.ServeHTTP(w, r)
	return w
}

// askCode asks for a code for name and returns the one sent, or "".
func (n *node) askCode(name string) string {
	n.t.Helper()
	w := n.do("POST", APIPrefix+"code", map[string]string{"name": name}, nil)
	require.Equal(n.t, http.StatusAccepted, w.Code, w.Body.String())
	n.srv.Wait()
	m := codePattern.FindStringSubmatch(n.chat.last(name))
	if m == nil {
		return ""
	}
	return m[1] + m[2]
}

// signIn signs name in with a code sent to their chat, and returns the cookie.
func (n *node) signIn(name string) *http.Cookie {
	n.t.Helper()
	code := n.askCode(name)
	require.NotEmpty(n.t, code)
	w := n.do("POST", APIPrefix+"signin", map[string]string{"name": name, "code": code}, nil)
	require.Equal(n.t, http.StatusOK, w.Code, w.Body.String())
	for _, c := range w.Result().Cookies() {
		if c.Name == CookieName {
			return c
		}
	}
	n.t.Fatal("no session cookie")
	return nil
}

func decodeBody[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	require.NoError(t, json.NewDecoder(strings.NewReader(w.Body.String())).Decode(&v), w.Body.String())
	return v
}
