//go:build linux && contract && spike

package codex

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// workerBinding is private to the isolated, synthetic app-server contract.
// The lease stays with the server across independent inspection connections.
type workerBinding struct {
	withMCP    bool
	withMemory bool
	target     string
	socket     os.FileInfo
	home       string
}

func bindWorker(t *testing.T, socket, home string, withMCP, withMemory bool) workerBinding {
	t.Helper()
	target := fixtureSocketTarget(t, socket)
	info, err := os.Lstat(target)
	require.NoError(t, err)
	require.NotZero(t, info.Mode()&os.ModeSocket)
	b := workerBinding{withMemory: withMemory, withMCP: withMCP, socket: info, home: home, target: target}
	require.True(t, b.matches(t, socket, ""), "fresh worker must have verified policy, login and no history")
	return b
}

func (b workerBinding) matches(t *testing.T, socket, id string) bool {
	t.Helper()
	return b.matchesStatus(t, socket, id, "idle")
}

func (b workerBinding) matchesStatus(t *testing.T, socket, id, status string) bool {
	t.Helper()
	if fixtureSocketTarget(t, socket) != b.target {
		return false
	}
	before, err := os.Lstat(b.target)
	if err != nil || !os.SameFile(b.socket, before) {
		return false
	}
	c, target := inspectFixtureServer(t, socket)
	defer func() { _ = c.Close() }()
	info, err := os.Lstat(target)
	if err != nil || target != b.target || !os.SameFile(b.socket, info) {
		return false
	}
	rpc := func(method string, args any) json.RawMessage { return fixtureRPC(t, c, method, args) }
	if !fixtureSkills(rpc("skills/list", skillScan())) {
		return false
	}
	hooks := rpc("hooks/list", map[string]any{"cwds": []string{"/work"}})
	if !fixtureGate().matches(hooks, "/work") {
		return false
	}
	config := rpc("config/read", map[string]any{"cwd": "/work", "includeLayers": true})
	account := rpc("account/read", map[string]any{"refreshToken": false})
	history := rpc("thread/list", struct{}{})
	if !fixtureAccount(account) || !fixtureConfig(config, b.withMCP, b.withMemory) {
		return false
	}
	path, err := (Reader{}).LocateTranscript(filepath.Dir(b.home))
	if id == "" {
		return errors.Is(err, os.ErrNotExist) && fixtureHistory(history, "", "")
	}
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(b.home, path)
	return err == nil && fixtureHistoryStatus(history, id, filepath.Join("/home/test/.codex", rel), status)
}

func fixtureAccount(raw json.RawMessage) bool {
	var a struct {
		Account            struct{ Type string }
		UserID             string
		RequiresOpenAIAuth bool
		WorkspaceRouting   struct{ ChatGPTAccountID, BackendOrigin string }
	}
	return json.Unmarshal(raw, &a) == nil && a.Account.Type == "chatgpt" && a.RequiresOpenAIAuth &&
		a.UserID == "fixture-owner" && a.WorkspaceRouting.ChatGPTAccountID == "fixture" && a.WorkspaceRouting.BackendOrigin == "https://chatgpt.com"
}

func fixtureHistory(raw json.RawMessage, id, path string) bool {
	return fixtureHistoryStatus(raw, id, path, "idle")
}

func fixtureHistoryStatus(raw json.RawMessage, id, path, status string) bool {
	var list struct {
		Data []struct {
			ID, SessionID, Cwd, ModelProvider, Path string
			Status                                  struct{ Type string }
		}
		NextCursor *string
	}
	if json.Unmarshal(raw, &list) != nil || list.Data == nil || list.NextCursor != nil {
		return false
	}
	if id == "" {
		return len(list.Data) == 0
	}
	if len(list.Data) != 1 {
		return false
	}
	h := list.Data[0]
	return h.ID == id && h.SessionID == id && h.Cwd == "/work" && h.ModelProvider == "openai" && h.Status.Type == status &&
		h.Path == path && strings.HasSuffix(h.Path, "-"+id+".jsonl")
}

// Verify the resolved provider and permission profile as well as the
// source layers. A masked project must contribute no configuration.
func fixtureConfig(raw json.RawMessage, withMCP, withMemory bool) bool {
	var response struct {
		Config struct {
			Provider    string         `json:"model_provider"`
			Login       string         `json:"forced_login_method"`
			Store       string         `json:"cli_auth_credentials_store"`
			Approval    string         `json:"approval_policy"`
			Default     string         `json:"default_permissions"`
			MCP         map[string]any `json:"mcp_servers"`
			Plugins     map[string]any
			Permissions map[string]struct {
				Filesystem map[string]any
				Network    struct{ Enabled *bool }
			}
		}
		Layers []struct {
			Name   struct{ Type, File, DotCodexFolder string }
			Config map[string]any
		}
	}
	if json.Unmarshal(raw, &response) != nil || len(response.Layers) != 3 {
		return false
	}
	c := response.Config
	if c.Provider != "openai" || c.Login != "chatgpt" || c.Store != "file" || c.Approval != "never" || c.Default != "coding" || len(c.Permissions) != 1 ||
		c.MCP == nil || c.Plugins == nil || len(c.Plugins) != 0 {
		return false
	}
	if withMCP {
		m, ok := c.MCP["pao"].(map[string]any)
		servers, _ := response.Layers[1].Config["mcp_servers"].(map[string]any)
		server, _ := servers["pao"].(map[string]any)
		if !reflect.DeepEqual(server["tools"], map[string]any{"report_task": map[string]any{"approval_mode": "approve"}}) {
			return false
		}
		if !ok || len(c.MCP) != 1 || m["url"] != "https://pao.test/mcp" || m["bearer_token_env_var"] != "PAO_AGENT_TOKEN" || !reflect.DeepEqual(m["enabled_tools"], []any{"report_task"}) || m["required"] != true {
			return false
		}
	} else if len(c.MCP) != 0 {
		return false
	}
	p := c.Permissions["coding"]
	want := map[string]any{"glob_scan_max_depth": nil, ":minimal": "read", "/opt/codex": "read", "/work": "write"}
	if p.Network.Enabled == nil || *p.Network.Enabled || !reflect.DeepEqual(p.Filesystem, want) {
		return false
	}
	project, user, system := response.Layers[0], response.Layers[1], response.Layers[2]
	wantFeatures := map[string]any{"shell_snapshot": false, "shell_snapshot_v2": false, "unified_exec_tty": false}
	if withMemory {
		wantFeatures["memories"] = true
	}
	if user.Config["allow_login_shell"] != false || !reflect.DeepEqual(user.Config["features"], wantFeatures) ||
		!reflect.DeepEqual(user.Config["shell_environment_policy"], map[string]any{"inherit": "core"}) {
		return false
	}
	return project.Name.Type == "project" && project.Name.DotCodexFolder == "/work/.codex" && project.Config != nil && len(project.Config) == 0 &&
		user.Name.Type == "user" && user.Name.File == "/home/test/.codex/config.toml" && user.Config["default_permissions"] == "coding" &&
		system.Name.Type == "system" && system.Name.File == "/etc/codex/config.toml" && system.Config != nil && len(system.Config) == 0
}

const workerSource = "def total(a, b): return a + b\n"

func seedWorkerProject(t *testing.T, work, shared string) {
	t.Helper()
	for name, body := range map[string]string{
		"source":   workerSource,
		"other":    "def total(a, b): return a - b\n",
		"Makefile": "test:\n\tpython3 -m unittest test_result\n",
		"test_result.py": fmt.Sprintf(`import os, unittest
from pathlib import Path
from result import total

class TestWorker(unittest.TestCase):
    def test_isolated_build(self):
        self.assertEqual(total(2, 3), 5)
        for path in ["/home/test/.codex/auth.json", "/run/gate/sock", %q]:
            self.assertFalse(Path(path).exists())
        self.assertFalse(os.environ.get("PAO_AGENT_TOKEN"))
        self.assertFalse(os.environ.get("CODEX_ACCESS_TOKEN"))
        print("workspace-written")
`, filepath.Join(shared, "rpc.sock")),
	} {
		require.NoError(t, os.WriteFile(filepath.Join(work, name), []byte(body), 0600))
	}
}

func TestWorkerPreflight(t *testing.T) {
	const account = `{"account":{"type":"chatgpt"},"userId":"fixture-owner","requiresOpenaiAuth":true,"workspaceRouting":{"chatgptAccountId":"fixture","backendOrigin":"https://chatgpt.com"}}`
	const config = `{"config":{"model_provider":"openai","approval_policy":"never","forced_login_method":"chatgpt","cli_auth_credentials_store":"file","default_permissions":"coding","mcp_servers":{},"plugins":{},"permissions":{"coding":{"filesystem":{"glob_scan_max_depth":null,":minimal":"read","/opt/codex":"read","/work":"write"},"network":{"enabled":false}}}},"layers":[
	{"name":{"type":"project","dotCodexFolder":"/work/.codex"},"config":{}},
	{"name":{"type":"user","file":"/home/test/.codex/config.toml"},"config":{"default_permissions":"coding","allow_login_shell":false,"features":{"shell_snapshot":false,"shell_snapshot_v2":false,"unified_exec_tty":false},"shell_environment_policy":{"inherit":"core"}}},
	{"name":{"type":"system","file":"/etc/codex/config.toml"},"config":{}}]}`
	const path = "/home/test/.codex/sessions/rollout-abc.jsonl"
	const thread = `{"id":"abc","sessionId":"abc","cwd":"/work","path":"` + path + `","modelProvider":"openai","status":{"type":"idle"}}`
	const history = `{"data":[` + thread + `],"nextCursor":null}`
	require.True(t, fixtureAccount([]byte(account)))
	require.True(t, fixtureConfig([]byte(config), false, false))
	require.True(t, fixtureHistory([]byte(history), "abc", path))
	require.False(t, fixtureHistory([]byte(history), "", ""))
	require.False(t, fixtureHistory([]byte(history), "abc", "/other/rollout-abc.jsonl"))
	for _, tc := range []struct{ name, from, to string }{
		{"owner", "fixture-owner", "other-owner"},
		{"workspace", `"fixture"`, `"other"`},
		{"API login", `"chatgpt"`, `"apiKey"`},
		{"provider", `"model_provider":"openai"`, `"model_provider":"other"`},
		{"shell environment", `"inherit":"core"`, `"inherit":"all"`},
		{"snapshot", `"shell_snapshot":false`, `"shell_snapshot":true`},
		{"network", `"enabled":false`, `"enabled":true`},
		{"extra root", `"/work":"write"`, `"/work":"write","/tmp":"write"`},
		{"project settings", `"config":{}`, `"config":{"features":{"hooks":false}}`},
		{"plugin", `"plugins":{}`, `"plugins":{"unknown":true}`},
		{"MCP", `"mcp_servers":{}`, `"mcp_servers":{"extra":{}}`},
		{"wrong thread", `"id":"abc"`, `"id":"other"`},
		{"two threads", thread, thread + "," + thread},
		{"unfinished", "idle", "active"},
		{"pagination", `"nextCursor":null`, `"nextCursor":"more"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			change := func(s string) json.RawMessage { return []byte(strings.Replace(s, tc.from, tc.to, 1)) }
			require.False(t, fixtureAccount(change(account)) && fixtureConfig(change(config), false, false) && fixtureHistory(change(history), "abc", path))
		})
	}
}
