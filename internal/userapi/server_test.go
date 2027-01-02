package userapi

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

func TestAPersonSignsInWithACodeSentToTheirPrivateChat(t *testing.T) {
	n := newNode(t, Config{})
	code := n.askCode("alice")
	require.Len(t, code, codeDigits)
	assert.Empty(t, n.chat.last("bob"), "the code goes to the person named alone")

	w := n.do("POST", APIPrefix+"signin", map[string]string{"name": "alice", "code": code[:4] + "-" + code[4:]}, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "alice", decodeBody[SessionJSON](t, w).Person)
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == CookieName {
			cookie = c
		}
	}
	require.NotNil(t, cookie)
	assert.True(t, cookie.HttpOnly)
	assert.Equal(t, http.SameSiteStrictMode, cookie.SameSite)
	assert.False(t, cookie.Secure, "no proxy, no TLS: the browser reaches pao over plain HTTP on loopback")

	w = n.do("GET", APIPrefix+"session", nil, cookie)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "alice", decodeBody[SessionJSON](t, w).Person)

	// The code works once.
	w = n.do("POST", APIPrefix+"signin", map[string]string{"name": "alice", "code": code}, nil)
	assert.Equal(t, http.StatusUnauthorized, w.Code)

	// Signing out ends the session.
	require.Equal(t, http.StatusNoContent, n.do("POST", APIPrefix+"signout", nil, cookie).Code)
	assert.Equal(t, http.StatusUnauthorized, n.do("GET", APIPrefix+"session", nil, cookie).Code)
}

func TestAskingForACodeAnswersTheSameForAnyName(t *testing.T) {
	n := newNode(t, Config{})
	known := n.do("POST", APIPrefix+"code", map[string]string{"name": "alice"}, nil)
	unknown := n.do("POST", APIPrefix+"code", map[string]string{"name": "mallory"}, nil)
	n.srv.Wait()
	assert.Equal(t, known.Code, unknown.Code)
	assert.Equal(t, known.Body.String(), unknown.Body.String())
	assert.Empty(t, n.chat.last("mallory"))

	// A person pao cannot reach privately gets the same reply, and no code is kept.
	n.chat.fail = true
	unreachable := n.do("POST", APIPrefix+"code", map[string]string{"name": "bob"}, nil)
	n.srv.Wait()
	assert.Equal(t, known.Body.String(), unreachable.Body.String())
	n.srv.codes.mu.Lock()
	_, kept := n.srv.codes.waiting["bob"]
	n.srv.codes.mu.Unlock()
	assert.False(t, kept, "a code that was never sent is not kept")

	// A code for no one, a wrong code and a code for another name are refused alike.
	wrongName := n.do("POST", APIPrefix+"signin", map[string]string{"name": "mallory", "code": "12345678"}, nil)
	wrongCode := n.do("POST", APIPrefix+"signin", map[string]string{"name": "alice", "code": "x"}, nil)
	assert.Equal(t, http.StatusUnauthorized, wrongName.Code)
	assert.Equal(t, wrongName.Body.String(), wrongCode.Body.String())
}

func TestACodeExpiresAndWrongTriesEndIt(t *testing.T) {
	n := newNode(t, Config{CodeTTL: time.Minute})
	now := time.Now()
	n.srv.codes.now = func() time.Time { return now }

	code := n.askCode("alice")
	now = now.Add(time.Minute)
	assert.Equal(t, http.StatusUnauthorized, n.do("POST", APIPrefix+"signin", map[string]string{"name": "alice", "code": code}, nil).Code, "expired")

	code = n.askCode("alice")
	for range maxTries {
		require.Equal(t, http.StatusUnauthorized, n.do("POST", APIPrefix+"signin", map[string]string{"name": "alice", "code": "x"}, nil).Code)
	}
	assert.Equal(t, http.StatusUnauthorized, n.do("POST", APIPrefix+"signin", map[string]string{"name": "alice", "code": code}, nil).Code, "ended by wrong tries")

	// A new code replaces the one waiting.
	old := n.askCode("bob")
	fresh := n.askCode("bob")
	if old != fresh {
		assert.Equal(t, http.StatusUnauthorized, n.do("POST", APIPrefix+"signin", map[string]string{"name": "bob", "code": old}, nil).Code)
	}
	assert.Equal(t, http.StatusOK, n.do("POST", APIPrefix+"signin", map[string]string{"name": "bob", "code": fresh}, nil).Code)
}

func TestAskingAndEnteringCodesAreRateLimited(t *testing.T) {
	n := newNode(t, Config{})
	for range 3 {
		require.Equal(t, http.StatusAccepted, n.do("POST", APIPrefix+"code", map[string]string{"name": "carol"}, nil).Code)
	}
	assert.Equal(t, http.StatusTooManyRequests, n.do("POST", APIPrefix+"code", map[string]string{"name": "carol"}, nil).Code, "by name, known or not")
	// the refused one above counted against the address too
	for i := range 6 {
		require.Equal(t, http.StatusAccepted, n.do("POST", APIPrefix+"code", map[string]string{"name": "x" + string(rune('a'+i))}, nil).Code)
	}
	assert.Equal(t, http.StatusTooManyRequests, n.do("POST", APIPrefix+"code", map[string]string{"name": "dave"}, nil).Code, "by address")

	for range 10 {
		require.Equal(t, http.StatusUnauthorized, n.do("POST", APIPrefix+"signin", map[string]string{"name": "alice", "code": "1"}, nil).Code)
	}
	assert.Equal(t, http.StatusTooManyRequests, n.do("POST", APIPrefix+"signin", map[string]string{"name": "alice", "code": "1"}, nil).Code)
}

// A name too long to be anyone's is refused before it is counted, so the
// limit per name does not keep it.
func TestAskingForACodeRefusesALongName(t *testing.T) {
	n := newNode(t, Config{})
	long := strings.Repeat("a", maxName+1)
	assert.Equal(t, http.StatusBadRequest, n.do("POST", APIPrefix+"code", map[string]string{"name": long}, nil).Code)
	assert.Empty(t, n.srv.nameLimit.hits)
	assert.Equal(t, http.StatusAccepted, n.do("POST", APIPrefix+"code", map[string]string{"name": long[:maxName]}, nil).Code)
}

func TestTheLimiterLetsAKeyInAgainAfterItsWindow(t *testing.T) {
	now := time.Now()
	l := newLimiter(2, time.Minute, func() time.Time { return now })
	assert.True(t, l.allow("a"))
	assert.True(t, l.allow("a"))
	assert.False(t, l.allow("a"))
	assert.True(t, l.allow("b"))
	now = now.Add(time.Minute + time.Second)
	assert.True(t, l.allow("a"))
}

func TestTheClientAddressHeaderIsReadOnlyBehindAProxy(t *testing.T) {
	r := httptest.NewRequest("POST", "/", nil)
	r.RemoteAddr = "192.0.2.1:5555"
	r.Header.Set("CF-Connecting-IP", "198.51.100.7")
	direct := &Server{cfg: Config{ClientHeader: "CF-Connecting-IP"}}
	assert.Equal(t, "192.0.2.1", direct.clientAddress(r))
	proxied := &Server{cfg: Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("192.0.2.1/32"), netip.MustParsePrefix("203.0.113.0/24")}, ClientHeader: "CF-Connecting-IP"}}
	assert.Equal(t, "198.51.100.7", proxied.clientAddress(r))

	r.RemoteAddr = "203.0.113.4:5555"
	assert.Equal(t, "198.51.100.7", proxied.clientAddress(r))
	r.RemoteAddr = "192.0.2.2:5555"
	assert.Equal(t, "192.0.2.2", proxied.clientAddress(r))
	r.RemoteAddr = "192.0.2.1:5555"
	// A list's last address is the one the proxy saw; a client's own is before it.
	r.Header.Set("X-Forwarded-For", "203.0.113.9, 198.51.100.8")
	assert.Equal(t, "198.51.100.8", (&Server{cfg: Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("192.0.2.1/32"), netip.MustParsePrefix("203.0.113.0/24")}, ClientHeader: "X-Forwarded-For"}}).clientAddress(r))
	// No address in it: the connection's.
	r.Header.Set("CF-Connecting-IP", "not an address")
	assert.Equal(t, "192.0.2.1", proxied.clientAddress(r))
}

func TestTheCookieIsSecureBehindAProxy(t *testing.T) {
	n := newNode(t, Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("192.0.2.1/32"), netip.MustParsePrefix("203.0.113.0/24")}, ClientHeader: "CF-Connecting-IP"})
	cookie := n.signIn("alice")
	assert.True(t, cookie.Secure)
	assert.True(t, cookie.HttpOnly)
	assert.Equal(t, http.SameSiteStrictMode, cookie.SameSite)
}

func TestACallMustComeFromTheUserUIsOwnPage(t *testing.T) {
	n := newNode(t, Config{})
	cookie := n.signIn("alice")
	for _, c := range []struct {
		method, path string
	}{
		{"GET", APIPrefix + "agents"},
		{"POST", APIPrefix + "agents/alice-agent/stop"},
		{"POST", APIPrefix + "code"},
		{"POST", APIPrefix + "signin"},
		{"POST", APIPrefix + "signout"},
	} {
		// no header: a page on another site cannot add it
		r := httptest.NewRequest(c.method, c.path, strings.NewReader(`{"name":"alice"}`))
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		n.h.ServeHTTP(w, r)
		assert.Equal(t, http.StatusForbidden, w.Code, c.path)

		// the header, from another site's page
		r = httptest.NewRequest(c.method, c.path, strings.NewReader(`{"name":"alice"}`))
		r.AddCookie(cookie)
		r.Header.Set("X-Pao-UI", "1")
		r.Header.Set("Origin", "https://elsewhere.example")
		w = httptest.NewRecorder()
		n.h.ServeHTTP(w, r)
		assert.Equal(t, http.StatusForbidden, w.Code, c.path)
	}
	assert.Empty(t, n.life.done)
}

func TestEveryPersonRouteNeedsASession(t *testing.T) {
	n := newNode(t, Config{})
	for _, c := range personRoutes {
		w := n.do(c.method, strings.ReplaceAll(c.path, "{}", "alice-agent"), c.body, nil)
		assert.Equal(t, http.StatusUnauthorized, w.Code, c.method+" "+c.path)
	}
	other := &http.Cookie{Name: CookieName, Value: "forged"}
	for _, c := range personRoutes {
		w := n.do(c.method, strings.ReplaceAll(c.path, "{}", "alice-agent"), c.body, other)
		assert.Equal(t, http.StatusUnauthorized, w.Code, c.method+" "+c.path)
	}
	assert.Empty(t, n.life.done)
}

// personRoutes is every route that acts for the signed-in person, {} standing
// for an agent, task or question.
var personRoutes = []struct {
	method, path string
	body         any
}{
	{"GET", APIPrefix + "session", nil},
	{"GET", APIPrefix + "agents", nil},
	{"POST", APIPrefix + "agents", launchRequest{Profile: "p", Channel: "alice-chat"}},
	{"POST", APIPrefix + "agents/{}/start", nil},
	{"POST", APIPrefix + "agents/{}/stop", nil},
	{"POST", APIPrefix + "agents/{}/restart", nil},
	{"GET", APIPrefix + "agents/{}/watch", nil},
	{"GET", APIPrefix + "launch", nil},
	{"GET", APIPrefix + "conversations", nil},
	{"GET", APIPrefix + "tasks", nil},
	{"GET", APIPrefix + "tasks/{}", nil},
	{"GET", APIPrefix + "questions", nil},
	{"POST", APIPrefix + "questions/{}", answerRequest{Decision: "allow"}},
}

func TestASignedInPersonSeesOnlyTheirOwn(t *testing.T) {
	n := newNode(t, Config{})
	alice := n.signIn("alice")

	agents := decodeBody[[]AgentJSON](t, n.do("GET", APIPrefix+"agents", nil, alice))
	require.Len(t, agents, 1)
	assert.Equal(t, "alice-agent", agents[0].Name)

	tasks := decodeBody[[]apitypes.TaskJSON](t, n.do("GET", APIPrefix+"tasks", nil, alice))
	require.Len(t, tasks, 1)
	assert.Equal(t, n.tasks["alice"], tasks[0].ID)
	w := n.do("GET", APIPrefix+"tasks/"+n.tasks["alice"], nil, alice)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	questions := decodeBody[[]apitypes.QuestionJSON](t, n.do("GET", APIPrefix+"questions", nil, alice))
	require.Len(t, questions, 1)
	assert.Equal(t, n.questions["alice"], questions[0].ID)
	assert.Equal(t, "alice-agent", questions[0].Agent)

	convs := decodeBody[[]ConversationJSON](t, n.do("GET", APIPrefix+"conversations", nil, alice))
	require.Len(t, convs, 1)
	assert.Equal(t, "alice-chat", convs[0].Name)
	assert.NotContains(t, n.do("GET", APIPrefix+"conversations", nil, alice).Body.String(), "managed.yaml", "where the node keeps it is not the person's")

	launch := decodeBody[LaunchJSON](t, n.do("GET", APIPrefix+"launch", nil, alice))
	assert.Equal(t, []string{"alice-chat"}, launch.Channels)
	require.Len(t, launch.Profiles, 1)
	assert.Equal(t, "alice-profile", launch.Profiles[0].Name)
	require.Len(t, launch.Tags, 1)
	assert.Equal(t, "alice-tag", launch.Tags[0].Name)
}

func TestASignedInPersonControlsAndAnswersTheirOwn(t *testing.T) {
	n := newNode(t, Config{})
	alice := n.signIn("alice")

	for _, action := range []string{"start", "stop", "restart"} {
		w := n.do("POST", APIPrefix+"agents/alice-agent/"+action, nil, alice)
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	}
	assert.Equal(t, []string{"start alice-agent", "stop alice-agent", "restart alice-agent"}, n.life.done)

	w := n.do("GET", APIPrefix+"agents/alice-agent/watch", nil, alice)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "text/event-stream", w.Header().Get("Content-Type"))
	assert.Contains(t, w.Body.String(), "hello from alice-agent")

	w = n.do("POST", APIPrefix+"questions/"+n.questions["alice"], answerRequest{Decision: "deny", Reason: "not now"}, alice)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	select {
	case ans := <-n.answered:
		assert.False(t, ans.Allow)
		assert.Equal(t, "person:alice", ans.By.String())
	case <-time.After(5 * time.Second):
		t.Fatal("the agent was not answered")
	}
}

// Another person's agent, task or question is refused on every route, as
// one that does not exist is, and nothing is done to it.
func TestAnotherPersonsThingsAreRefusedOnEveryRoute(t *testing.T) {
	n := newNode(t, Config{})
	alice := n.signIn("alice")

	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"POST", APIPrefix + "agents/bob-agent/start", nil},
		{"POST", APIPrefix + "agents/bob-agent/stop", nil},
		{"POST", APIPrefix + "agents/bob-agent/restart", nil},
		{"GET", APIPrefix + "agents/bob-agent/watch", nil},
		{"POST", APIPrefix + "agents", launchRequest{Profile: "alice-profile", Channel: "bob-chat"}},
		{"GET", APIPrefix + "tasks/" + n.tasks["bob"], nil},
		{"POST", APIPrefix + "questions/" + n.questions["bob"], answerRequest{Decision: "allow"}},
		{"POST", APIPrefix + "questions/" + n.questions["bob"], answerRequest{Decision: "always"}},
	} {
		w := n.do(c.method, c.path, c.body, alice)
		assert.Equal(t, http.StatusNotFound, w.Code, "%s %s: %s", c.method, c.path, w.Body.String())
		assert.NotContains(t, w.Body.String(), "bob\"", c.path)
	}
	// An agent, task or question that does not exist is refused the same way.
	for _, path := range []string{APIPrefix + "agents/nobody/stop", APIPrefix + "tasks/t-20270101-000000-abcdef", APIPrefix + "questions/q99"} {
		body := any(nil)
		method := "POST"
		if strings.Contains(path, "tasks") {
			method = "GET"
		}
		if strings.Contains(path, "questions") {
			body = answerRequest{Decision: "allow"}
		}
		assert.Equal(t, http.StatusNotFound, n.do(method, path, body, alice).Code, path)
	}

	assert.Empty(t, n.life.done)
	assert.Len(t, n.pending.List(), 2, "bob's question still waits")
	select {
	case ans := <-n.answered:
		t.Fatalf("a question was answered: %+v", ans)
	default:
	}

	// Bob, signed in, still has his own.
	bob := n.signIn("bob")
	questions := decodeBody[[]apitypes.QuestionJSON](t, n.do("GET", APIPrefix+"questions", nil, bob))
	require.Len(t, questions, 1)
	assert.Equal(t, "bob-agent", questions[0].Agent)
}

func TestAnAdminSignedInHereIsAPersonNotTheAdmin(t *testing.T) {
	n := newNode(t, Config{})
	n.people.add("root")
	root := n.signIn("root")
	assert.Empty(t, decodeBody[[]AgentJSON](t, n.do("GET", APIPrefix+"agents", nil, root)), "only their own agents, as in chat")
	assert.Empty(t, decodeBody[[]apitypes.QuestionJSON](t, n.do("GET", APIPrefix+"questions", nil, root)))
	assert.Equal(t, http.StatusNotFound, n.do("POST", APIPrefix+"agents/alice-agent/stop", nil, root).Code)
}

func TestARemovedOrRevokedPersonIsSignedOut(t *testing.T) {
	n := newNode(t, Config{})
	alice := n.signIn("alice")
	bob := n.signIn("bob")

	n.people.remove("alice")
	assert.Equal(t, http.StatusUnauthorized, n.do("GET", APIPrefix+"agents", nil, alice).Code)
	n.people.add("alice")
	assert.Equal(t, http.StatusUnauthorized, n.do("GET", APIPrefix+"agents", nil, alice).Code, "added again, they sign in again")

	// The admin ends bob's sign-in (DELETE /v1/identity/subjects/bob/sessions).
	n.srv.sessions.RevokeSubject("bob")
	assert.Equal(t, http.StatusUnauthorized, n.do("GET", APIPrefix+"agents", nil, bob).Code)
}

func TestTheUserListenerServesOnlyTheUserSurface(t *testing.T) {
	n := newNode(t, Config{})
	alice := n.signIn("alice")
	for _, path := range []string{"/v1/node", "/v1/temp", "/v1/tasks", "/v1/questions", "/ui/", "/ui/api/session", "/mcp", "/docs/", "/metrics", APIPrefix + "nothing"} {
		for _, method := range []string{"GET", "POST"} {
			w := n.do(method, path, nil, alice)
			assert.Equal(t, http.StatusNotFound, w.Code, method+" "+path)
		}
	}
	w := n.do("GET", "/", nil, nil)
	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, Prefix, w.Header().Get("Location"))
	assert.NotEmpty(t, w.Header().Get("Content-Security-Policy"))
}

func TestTheCodesLifetimeReadsAsWords(t *testing.T) {
	assert.Equal(t, "10 minutes", lasting(10*time.Minute))
	assert.Equal(t, "1 minute", lasting(time.Minute))
	assert.Equal(t, "2 hours", lasting(2*time.Hour))
	assert.Equal(t, "90 minutes", lasting(90*time.Minute))
	assert.Equal(t, "30s", lasting(30*time.Second))
}

func TestMappedProxyAddresses(t *testing.T) {
	for _, tc := range []struct{ prefix, peer string }{
		{"::ffff:192.0.2.1/128", "192.0.2.1:1234"},
		{"::ffff:192.0.2.1/128", "[::ffff:192.0.2.1]:1234"},
		{"192.0.2.1/32", "[::ffff:192.0.2.1]:1234"},
	} {
		prefix, peer := tc.prefix, tc.peer
		s := Server{cfg: Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix(prefix)}, ClientHeader: "X-Real-IP"}}
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = peer
		r.Header.Set("X-Real-IP", "198.51.100.8")
		assert.Equal(t, "198.51.100.8", s.clientAddress(r), peer)
	}
}

func TestUserOrigins(t *testing.T) {
	n := newNode(t, Config{Origins: []string{"https://ui.example"}})
	req := httptest.NewRequest("GET", APIPrefix+"session", nil)
	req.Header.Set("X-Pao-UI", "1")
	req.Header.Set("Origin", "https://other.example")
	recorder := httptest.NewRecorder()
	n.srv.Handler().ServeHTTP(recorder, req)
	assert.Equal(t, http.StatusForbidden, recorder.Code)

	for _, tc := range []struct {
		method  string
		origins []string
		want    int
	}{
		{"GET", nil, 204}, {"HEAD", nil, 204}, {"GET", []string{"https://other.example"}, 403},
		{"POST", []string{"https://ui.example", "https://ui.example"}, 403},
	} {
		s := Server{cfg: Config{Origins: []string{"https://ui.example"}}}
		r := httptest.NewRequest(tc.method, "/", nil)
		r.Header.Set("X-Pao-UI", "1")
		for _, origin := range tc.origins {
			r.Header.Add("Origin", origin)
		}
		w := httptest.NewRecorder()
		s.fromUI(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })(w, r)
		assert.Equal(t, tc.want, w.Code, tc.method)
	}
	for _, tc := range []struct {
		origins        []string
		origin, header string
		want           int
	}{
		{[]string{"https://ui.example"}, "https://ui.example", "1", 204},
		{[]string{"https://ui.example"}, "https://backend.example", "1", 403},
		{[]string{"https://ui.example"}, "", "1", 403},
		{[]string{"https://ui.example"}, "https://ui.example", "", 403},
		{nil, "https://backend.example", "1", 204},
		{nil, "https://ui.example", "1", 403},
	} {
		s := Server{cfg: Config{Origins: tc.origins}}
		r := httptest.NewRequest("POST", "http://backend.example/", nil)
		r.Header.Set("X-Pao-UI", tc.header)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		s.fromUI(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })(w, r)
		assert.Equal(t, tc.want, w.Code, tc.origin)
	}
}
