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

func inspectionFixture(t *testing.T, reply func()) (*gateInspection, string) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "pg-")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(dir)) })
	name := strings.Repeat("a", 64)
	path := filepath.Join(dir, name)
	g := &gateInspection{checkPeer: func(net.Conn) bool { return true }, gate: fixtureGate(), socket: filepath.Join(dir, "rpc.sock")}
	require.NoError(t, os.Symlink(fmt.Sprintf("/tmp/codex-daemon-%d/%s", os.Getuid(), name), g.socket))
	listener, err := net.Listen("unix", path)
	require.NoError(t, err)
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		for _, method := range []string{"initialize", "initialized", "hooks/list"} {
			var msg struct {
				ID, Method string
				Params     struct{ Cwds []string }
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
