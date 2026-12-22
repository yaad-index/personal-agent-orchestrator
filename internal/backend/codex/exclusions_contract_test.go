//go:build contract

package codex

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

var excludedCalls = []string{"exec_command", "write_stdin", "view_image", "request_user_input", "update_plan", "request_user_input_async", "web_search"}

func exclusionProject(t *testing.T, p *core.Profile, control bool) {
	t.Helper()
	dir := filepath.Join(p.Workdir, ".codex")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte(`web_search="live"
features.shell_tool=true
features.view_image=true
tools.update_plan.enabled=true
tools.experimental_request_user_input.enabled=true
`), 0600))
	if !control {
		p.Tools.Disable = &[]string{"exec_command", "write_stdin", "view_image", "request_user_input", "update_plan", "web_search"}
	}
}

func respondToExclusions(t *testing.T, w http.ResponseWriter, r *http.Request, i int32, control bool) {
	body := modelRequest(t, r)
	if i == 1 {
		// Codex exposes tools both directly and inside the functions.exec
		// declaration. Examples in descriptions do not advertise tools.
		var req struct {
			Tools json.RawMessage
			Input []struct{ Tools json.RawMessage }
		}
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Error(err)
		}
		inventory := string(req.Tools)
		for _, item := range req.Input {
			inventory += string(item.Tools)
		}
		has := func(name string) bool {
			return strings.Contains(inventory, `"name":"`+name+`"`) || strings.Contains(inventory, "declare const tools: { "+name+"(") || strings.Contains(inventory, `"type":"`+name+`"`)
		}
		if !has("apply_patch") {
			t.Error("allowed patch missing from model tools")
		}
		for _, name := range []string{"view_image", "update_plan", "request_user_input_async"} {
			if has(name) != control {
				t.Errorf("%s visibility should be %t", name, control)
			}
		}
		if !control {
			for _, name := range []string{"exec_command", "write_stdin", "web_search", "request_user_input"} {
				if has(name) {
					t.Errorf("excluded tool %s advertised", name)
				}
			}
		}
	}
	if control {
		writeFixtureReply(w, "pong")
		return
	}
	switch i {
	case 1:
		writeShellCall(w, i, "touch forbidden")
	case 2, 3, 4, 5, 6, 7:
		name := excludedCalls[i-1]
		writeToolItem(w, i, map[string]any{"call_id": fmt.Sprintf("call_%d", i), "type": "function_call", "name": name, "arguments": "{}"})
	case 8:
		writeEditCall(w, i, "allowed")
	default:
		writeFixtureReply(w, "pong")
	}
}
