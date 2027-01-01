package userapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A person removed and added again under the same name is someone new: the
// old session and a code asked for before are not theirs, even with no call
// in between to notice the removal.
func TestAPersonRemovedAndAddedAgainIsSomeoneNew(t *testing.T) {
	n := newNode(t, Config{})
	alice := n.signIn("alice")
	code := n.askCode("alice")
	require.NotEmpty(t, code)

	n.people.remove("alice")
	time.Sleep(time.Millisecond) // the clock moves on, as between two admin commands
	n.people.add("alice")

	assert.Equal(t, http.StatusUnauthorized, n.do("GET", APIPrefix+"agents", nil, alice).Code, "the old session")
	w := n.do("POST", APIPrefix+"signin", map[string]string{"name": "alice", "code": code}, nil)
	assert.Equal(t, http.StatusUnauthorized, w.Code, "the code asked for before")

	// The new alice signs in as anyone does.
	again := n.signIn("alice")
	assert.Equal(t, http.StatusOK, n.do("GET", APIPrefix+"agents", nil, again).Code)
}

// stream opens a watch on a real server, as the page does, and returns its
// events as they come. The server is the user listener's, with a read limit
// of readLimit when it is set.
func stream(t *testing.T, n *node, path string, cookie *http.Cookie, readLimit ...time.Duration) *bufio.Reader {
	t.Helper()
	ts := httptest.NewUnstartedServer(n.h)
	srv := NewHTTPServer(n.h)
	if len(readLimit) > 0 {
		srv.ReadTimeout = readLimit[0]
	}
	ts.Config = srv
	ts.Start()
	t.Cleanup(ts.Close)
	req, err := http.NewRequest("GET", ts.URL+path, nil)
	require.NoError(t, err)
	req.Header.Set("X-Pao-UI", "1")
	req.AddCookie(cookie)
	// A watch that goes on when it should have ended fails the test, not hangs it.
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = res.Body.Close() })
	require.Equal(t, http.StatusOK, res.StatusCode)
	return bufio.NewReader(res.Body)
}

// event reads up to the next event with data and returns it.
func event(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	var ev bytes.Buffer
	for {
		line, err := r.ReadString('\n')
		require.NoError(t, err)
		if line == "\n" && strings.Contains(ev.String(), "data:") {
			return ev.String()
		}
		ev.WriteString(line)
	}
}

func TestAWatchEndsTheMomentItsSessionIsRevoked(t *testing.T) {
	lines := make(chan string, 4)
	n := newNode(t, Config{}, func(n *node) { n.lines = lines })
	n.srv.recheck = time.Hour // only the line itself may notice
	alice := n.signIn("alice")
	r := stream(t, n, APIPrefix+"agents/alice-agent/watch?level=2", alice)

	lines <- "before"
	assert.Contains(t, event(t, r), `"text":"before"`)

	// The admin ends alice's sign-ins; the next line is not shown.
	n.srv.sessions.RevokeSubject("alice")
	lines <- "after"
	assert.Contains(t, event(t, r), "your session ended")
	rest, _ := io.ReadAll(r)
	assert.NotContains(t, string(rest), "after")
}

func TestAWatchEndsWhenItsPersonIsRemovedThoughNoLineComes(t *testing.T) {
	n := newNode(t, Config{}, func(n *node) { n.lines = make(chan string) })
	n.srv.recheck = 10 * time.Millisecond
	alice := n.signIn("alice")
	r := stream(t, n, APIPrefix+"agents/alice-agent/watch", alice)

	n.people.remove("alice")
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	select {
	case rest := <-done:
		assert.Contains(t, rest, "your session ended")
	case <-time.After(5 * time.Second):
		t.Fatal("the watch went on after its person was removed")
	}
}

// The node refuses a watch below level 1, so a watch that names no level
// shows level 1, and one naming 0 is refused as the node refuses it.
func TestAWatchShowsLevelOneUnlessItNamesAnother(t *testing.T) {
	n := newNode(t, Config{})
	alice := n.signIn("alice")
	w := n.do("GET", APIPrefix+"agents/alice-agent/watch", nil, alice)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "hello from alice-agent")
	assert.Equal(t, http.StatusBadRequest, n.do("GET", APIPrefix+"agents/alice-agent/watch?level=0", nil, alice).Code)
}

// The reply to asking for a code does not wait for the person to be looked
// up, so a slow lookup for a name someone has cannot be told from a name no
// one has.
func TestTheCodeReplyDoesNotWaitForThePersonToBeLookedUp(t *testing.T) {
	n := newNode(t, Config{})
	held := make(chan struct{})
	n.people.mu.Lock()
	n.people.held = held
	n.people.mu.Unlock()
	ts := httptest.NewServer(n.h)
	t.Cleanup(ts.Close)

	for _, name := range []string{"alice", "mallory"} {
		body, _ := json.Marshal(map[string]string{"name": name})
		req, err := http.NewRequest("POST", ts.URL+APIPrefix+"code", bytes.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("X-Pao-UI", "1")
		client := &http.Client{Timeout: 5 * time.Second}
		res, err := client.Do(req)
		require.NoError(t, err, "the reply came while the lookup was held")
		b, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		assert.Equal(t, http.StatusAccepted, res.StatusCode)
		assert.Contains(t, string(b), codeSent)
	}

	n.people.mu.Lock()
	n.people.held = nil
	n.people.mu.Unlock()
	close(held)
	n.srv.Wait()
	assert.NotEmpty(t, n.chat.last("alice"), "the code is sent once the lookup is done")
	assert.Empty(t, n.chat.last("mallory"))
}

// The listener gives a request a short while to be read, but a watch goes on
// past it for as long as the page follows the agent.
func TestAWatchOutlastsTheListenersReadLimit(t *testing.T) {
	lines := make(chan string, 1)
	n := newNode(t, Config{}, func(n *node) { n.lines = lines })
	alice := n.signIn("alice")
	r := stream(t, n, APIPrefix+"agents/alice-agent/watch", alice, 50*time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	lines <- "later"
	assert.Contains(t, event(t, r), `"text":"later"`)
}
