package codex

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// gateInspection belongs to one launch. The lifecycle owner serializes
// checks and supplies the private socket directory mounted into that worker.
type gateInspection struct {
	config    workerConfig
	rollout   string
	account   workerAccount
	gate      gateHook
	socket    string
	bound     os.FileInfo
	checkPeer func(net.Conn) bool
}

var nativeSocketName = regexp.MustCompile("^[0-9a-f]{64}$")

// The link names a path inside the worker. Never dial the host daemon
// directory or follow a second link out of the private mount source.
func (g *gateInspection) target() (string, os.FileInfo) {
	link, err := os.Readlink(g.socket)
	name := filepath.Base(link)
	if err != nil || !nativeSocketName.MatchString(name) || link != fmt.Sprintf("/tmp/codex-daemon-%d/%s", os.Getuid(), name) {
		return "", nil
	}
	path := filepath.Join(filepath.Dir(g.socket), name)
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 || (g.bound != nil && !os.SameFile(info, g.bound)) {
		return "", nil
	}
	return path, info
}

func (g *gateInspection) verify(ctx context.Context, work string) bool {
	path, before := g.target()
	if g.checkPeer == nil || before == nil || !filepath.IsAbs(work) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	d := websocket.Dialer{NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
		if err != nil {
			return nil, err
		}
		if !g.checkPeer(conn) {
			_ = conn.Close()
			return nil, errors.New("unexpected worker process")
		}
		return conn, nil
	}}
	c, resp, err := d.DialContext(ctx, "ws://localhost/", nil)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return false
	}
	defer func() { _ = c.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if current, info := g.target(); current != path || info == nil || !os.SameFile(before, info) {
		return false
	}
	c.SetReadLimit(1 << 20)
	client := map[string]string{"name": "pao_inspection", "version": "0.1.0"}
	if inspectRPC(c, "initialize", map[string]any{"clientInfo": client}) == nil ||
		c.WriteJSON(map[string]string{"method": "initialized"}) != nil {
		return false
	}
	hooks := inspectRPC(c, "hooks/list", map[string]any{"cwds": []string{work}})
	if !g.gate.matches(hooks, work) {
		return false
	}
	account := inspectRPC(c, "account/read", map[string]bool{"refreshToken": false})
	if !g.account.matches(account) {
		return false
	}
	cfg := inspectRPC(c, "config/read", map[string]any{"cwd": work, "includeLayers": false})
	if !g.config.matches(cfg, work) {
		return false
	}
	history := inspectRPC(c, "thread/list", historyQuery())
	if !matchesHistory(history, work, g.rollout) {
		return false
	}
	current, after := g.target()
	if !g.checkPeer(c.UnderlyingConn()) || current != path || after == nil || !os.SameFile(before, after) || ctx.Err() != nil {
		return false
	}
	g.bound = before
	return true
}

// Ignore notifications. Never log a server response or propagate its
// error text, which can include configuration supplied by the worker.
func inspectRPC(c *websocket.Conn, method string, params any) json.RawMessage {
	id := rand.Text()
	if c.WriteJSON(map[string]any{"id": id, "method": method, "params": params}) != nil {
		return nil
	}
	for {
		var msg struct {
			ID            any
			Method        string
			Result, Error json.RawMessage
		}
		if c.ReadJSON(&msg) != nil {
			return nil
		}
		if msg.ID == nil && msg.Method != "" {
			continue
		}
		if msg.ID != id || msg.Error != nil || msg.Method != "" || string(msg.Result) == "null" {
			return nil
		}
		return msg.Result
	}
}

// workerAccount is the expected native identity for a managed worker.
// The launcher supplies both IDs independently of the inspected server.
// Request only account metadata and never ask Codex to refresh here.
type workerAccount struct {
	user, workspace string
}

func (want workerAccount) matches(raw json.RawMessage) bool {
	if strings.TrimSpace(want.user) == "" || strings.TrimSpace(want.workspace) == "" {
		return false
	}
	var a struct {
		Account            struct{ Type string }
		UserID             string
		RequiresOpenAIAuth bool
		WorkspaceRouting   struct{ ChatGPTAccountID, BackendOrigin string }
	}
	return json.Unmarshal(raw, &a) == nil && a.Account.Type == "chatgpt" && a.RequiresOpenAIAuth &&
		a.UserID == want.user && a.WorkspaceRouting.ChatGPTAccountID == want.workspace && a.WorkspaceRouting.BackendOrigin == "https://chatgpt.com"
}

// Ask for all providers and leave the working directory unfiltered.
// Two interactive threads already make the worker ambiguous.
func historyQuery() map[string]any {
	return map[string]any{"modelProviders": []string{}, "limit": 2}
}

// An empty path requires a fresh worker. For a completed turn the caller
// supplies the sole primary rollout validated by Reader.LocateTranscript.
func matchesHistory(raw json.RawMessage, work, path string) bool {
	return matchesHistoryStatus(raw, work, path, "idle")
}

func matchesHistoryStatus(raw json.RawMessage, work, path, status string) bool {
	var list struct {
		Data []struct {
			ID, SessionID, Cwd, ModelProvider, Path string
			Status                                  struct{ Type string }
		}
		NextCursor json.RawMessage
	}
	if json.Unmarshal(raw, &list) != nil || list.Data == nil || string(list.NextCursor) != "null" {
		return false
	}
	if path == "" {
		return len(list.Data) == 0
	}
	if len(list.Data) != 1 {
		return false
	}
	h := list.Data[0]
	return threadID.MatchString(h.ID) && h.SessionID == h.ID && h.Cwd == work && h.ModelProvider == "openai" && h.Status.Type == status &&
		h.Path == path && strings.HasSuffix(h.Path, "-"+h.ID+".jsonl")
}
