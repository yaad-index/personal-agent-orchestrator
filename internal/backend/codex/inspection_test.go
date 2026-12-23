package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

const fixtureAccountResponse = `{"account":{"type":"chatgpt"},"userId":"fixture-owner","requiresOpenaiAuth":true,"workspaceRouting":{"chatgptAccountId":"fixture","backendOrigin":"https://chatgpt.com"}}`

var fixtureWorkerAccount = workerAccount{user: "fixture-owner", workspace: "fixture"}

func inspectionFixture(t *testing.T, reply func()) (*gateInspection, string) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "pg-")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(dir)) })
	name := strings.Repeat("a", 64)
	path := filepath.Join(dir, name)
	g := &gateInspection{config: fixtureWorkerConfig, account: fixtureWorkerAccount, checkPeer: func(net.Conn) bool { return true }, gate: fixtureGate(), socket: filepath.Join(dir, "rpc.sock")}
	require.NoError(t, os.Symlink(fmt.Sprintf("/tmp/codex-daemon-%d/%s", os.Getuid(), name), g.socket))
	listener, err := net.Listen("unix", path)
	require.NoError(t, err)
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		for _, method := range []string{"initialize", "initialized", "hooks/list", "account/read", "config/read", "thread/list"} {
			var msg struct {
				ID, Method string
				Params     struct {
					Cwd            string
					IncludeLayers  *bool
					Cwds           []string
					RefreshToken   *bool
					ModelProviders []string
					Limit          int
				}
			}
			if c.ReadJSON(&msg) != nil || msg.Method != method {
				return
			}
			if method == "initialized" {
				continue
			}
			result := json.RawMessage(`{}`)
			if method == "hooks/list" {
				if len(msg.Params.Cwds) != 1 || msg.Params.Cwds[0] != "/work" {
					return
				}
				reply()
				result = json.RawMessage(managedGateJSON)
			}
			if method == "config/read" {
				if msg.Params.Cwd != "/work" || msg.Params.IncludeLayers == nil || *msg.Params.IncludeLayers {
					return
				}
				result = json.RawMessage(fixtureConfigResponse)
			}
			if method == "thread/list" {
				if msg.Params.ModelProviders == nil || len(msg.Params.ModelProviders) != 0 || msg.Params.Limit != 2 {
					return
				}
				result = json.RawMessage(`{"data":[],"nextCursor":null}`)
			}
			if method == "account/read" {
				if msg.Params.RefreshToken == nil || *msg.Params.RefreshToken {
					return
				}
				result = json.RawMessage(fixtureAccountResponse)
			}
			if c.WriteJSON(map[string]string{"method": "notification"}) != nil ||
				c.WriteJSON(map[string]any{"id": msg.ID, "result": result}) != nil {
				return
			}
		}
	}))
	require.NoError(t, s.Listener.Close())
	s.Listener = listener
	s.Start()
	t.Cleanup(s.Close)
	return g, path
}

func TestGateInspection(t *testing.T) {
	g, path := inspectionFixture(t, func() {})
	require.True(t, g.verify(t.Context(), "/work"))
	require.True(t, g.verify(t.Context(), "/work"))
	g.gate.command = "different"
	require.False(t, g.verify(t.Context(), "/work"))
	g.gate = fixtureGate()
	require.NoError(t, os.Rename(path, path+".old"))
	replacement, err := net.Listen("unix", path)
	require.NoError(t, err)
	defer func() { _ = replacement.Close() }()
	_, info := g.target()
	require.Nil(t, info)
	require.False(t, g.verify(t.Context(), "/work"))
	require.NoError(t, replacement.Close())
	require.NoError(t, os.Symlink(path+".old", path))
	require.False(t, g.verify(t.Context(), "/work"))
}

// The socket, hooks and account response stay the same. A mismatch must
// reject the first inspection and every later check of a bound socket.
func TestGateInspectionRequiresAccount(t *testing.T) {
	g, _ := inspectionFixture(t, func() {})
	g.account.user = "another-user"
	require.False(t, g.verify(t.Context(), "/work"))
	require.Nil(t, g.bound)

	g.account = fixtureWorkerAccount
	require.True(t, g.verify(t.Context(), "/work"))
	g.account.workspace = "another-workspace"
	require.False(t, g.verify(t.Context(), "/work"))
}

func TestGateInspectionRetargeted(t *testing.T) {
	ready, done := make(chan struct{}), make(chan struct{})
	g, _ := inspectionFixture(t, func() { close(ready); <-done })
	result := make(chan bool, 1)
	go func() { result <- g.verify(t.Context(), "/work") }()
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		close(done)
		t.Fatal("no hook request")
	}
	err := os.Remove(g.socket)
	close(done)
	require.NoError(t, err)
	require.False(t, <-result)
	require.Nil(t, g.bound)
}

func TestGateInspectionStalled(t *testing.T) {
	wait := make(chan struct{})
	defer close(wait)
	g, _ := inspectionFixture(t, func() { <-wait })
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	require.False(t, g.verify(ctx, "/work"))
	require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
	require.Nil(t, g.bound)
}

func TestGateInspectionRequiresPeer(t *testing.T) {
	g, _ := inspectionFixture(t, func() {})
	g.checkPeer = nil
	require.False(t, g.verify(t.Context(), "/work"))
	checks := 0
	g.checkPeer = func(net.Conn) bool { checks++; return false }
	require.False(t, g.verify(t.Context(), "/work"))
	require.Equal(t, 1, checks)
	checks = 0
	g.checkPeer = func(net.Conn) bool { checks++; return checks == 1 }
	require.False(t, g.verify(t.Context(), "/work"))
	require.Equal(t, 2, checks)
	require.Nil(t, g.bound)
}

func TestWorkerAccount(t *testing.T) {
	const response = fixtureAccountResponse
	require.True(t, fixtureWorkerAccount.matches([]byte(response)))
	require.False(t, fixtureWorkerAccount.matches(nil))
	for _, tc := range []struct{ name, from, to string }{
		{"logged out", `{"type":"chatgpt"}`, "null"},
		{"other user", "fixture-owner", "other"},
		{"missing user", `"userId":"fixture-owner",`, ""},
		{"other workspace", `"fixture"`, `"other"`},
		{"missing routing", "workspaceRouting", "different"},
		{"other origin", "https://chatgpt.com", "https://chatgpt.com.example.test"},
		{"API fallback", `"chatgpt"`, `"apiKey"`},
		{"no auth", "true", "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := strings.Replace(response, tc.from, tc.to, 1)
			require.NotEqual(t, response, changed)
			require.True(t, json.Valid([]byte(changed)))
			require.False(t, fixtureWorkerAccount.matches([]byte(changed)))
		})
	}
	for _, want := range []workerAccount{{user: "fixture-owner"}, {workspace: "fixture"}, {user: " ", workspace: "fixture"}} {
		changed := strings.Replace(response, "fixture-owner", want.user, 1)
		changed = strings.Replace(changed, `"fixture"`, `"`+want.workspace+`"`, 1)
		require.False(t, want.matches([]byte(changed)))
	}
}

func TestWorkerHistory(t *testing.T) {
	const id = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	const path = "/home/test/.codex/sessions/rollout-" + id + ".jsonl"
	const thread = `{"id":"` + id + `","sessionId":"` + id + `","cwd":"/work","path":"` + path + `","modelProvider":"openai","status":{"type":"idle"}}`
	const history = `{"data":[` + thread + `],"nextCursor":null}`
	require.True(t, matchesHistory([]byte(history), "/work", path))
	t.Run("malformed ID even when session and path agree", func(t *testing.T) {
		raw := strings.ReplaceAll(history, id, "malformed")
		require.False(t, matchesHistory([]byte(raw), "/work", strings.Replace(path, id, "malformed", 1)))
	})
	t.Run("thread and session agree but rollout belongs to another thread", func(t *testing.T) {
		raw := strings.Replace(history, id, "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb", 2)
		require.False(t, matchesHistory([]byte(raw), "/work", path))
	})
	require.False(t, matchesHistory([]byte(history), "/work", ""))
	require.False(t, matchesHistory([]byte(history), "/other", path))
	require.False(t, matchesHistory([]byte(history), "/work", filepath.Join("/other", filepath.Base(path))))
	for _, raw := range []string{`{}`, `{"data":[]}`, `{"data":null,"nextCursor":null}`, `{"data":[],"nextCursor":"more"}`} {
		require.False(t, matchesHistory([]byte(raw), "/work", ""))
	}
	for _, tc := range []struct{ name, from, to string }{
		{"wrong thread", id, "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"},
		{"wrong session", `"sessionId":"` + id + `"`, `"sessionId":"other"`},
		{"wrong provider", "openai", "other"},
		{"two threads", thread, thread + "," + thread},
		{"unfinished", "idle", "active"},
		{"pagination", `"nextCursor":null`, `"nextCursor":"more"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(history, tc.from, tc.to, 1)
			require.False(t, matchesHistory([]byte(raw), "/work", path))
		})
	}
}
