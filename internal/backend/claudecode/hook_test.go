package claudecode

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
)

func TestParseHookInput(t *testing.T) {
	in, err := ParseHookInput(strings.NewReader(
		`{"session_id":"s","cwd":"/w","hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"ls"}}`))
	require.NoError(t, err)
	assert.Equal(t, "Bash", in.Tool)
	assert.JSONEq(t, `{"command":"ls"}`, string(in.Input))
}

func TestParseHookInputWithoutAnEventName(t *testing.T) {
	in, err := ParseHookInput(strings.NewReader(`{"tool_name":"Read","tool_input":{}}`))
	require.NoError(t, err)
	assert.Equal(t, "Read", in.Tool)
}

func TestParseHookInputRejects(t *testing.T) {
	for name, body := range map[string]string{
		"not json":    `{`,
		"no tool":     `{"hook_event_name":"PreToolUse","tool_input":{}}`,
		"wrong event": `{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{}}`,
		"empty":       ``,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseHookInput(strings.NewReader(body))
			assert.Error(t, err)
		})
	}
}

func TestHookOutput(t *testing.T) {
	for _, tc := range []struct {
		allow bool
		want  string
	}{{true, "allow"}, {false, "deny"}} {
		var got struct {
			Out struct {
				Event    string `json:"hookEventName"`
				Decision string `json:"permissionDecision"`
				Reason   string `json:"permissionDecisionReason"`
			} `json:"hookSpecificOutput"`
		}
		require.NoError(t, json.Unmarshal(HookOutput(tc.allow, "because"), &got))
		assert.Equal(t, "PreToolUse", got.Out.Event)
		assert.Equal(t, tc.want, got.Out.Decision)
		assert.Equal(t, "because", got.Out.Reason)
	}
}

func TestAHookThatCannotRunBlocksTheCallInsteadOfLettingItThrough(t *testing.T) {
	// Claude Code blocks a call only when its hook exits 2; any other failure
	// lets the call through. A hook whose program is gone must block.
	cmd := hooks("'/nonexistent/pao' hook", 60)["PreToolUse"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)["command"].(string)
	err := exec.Command("sh", "-c", cmd).Run()
	var ee *exec.ExitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, 2, ee.ExitCode())

	// a hook that runs and answers passes its answer through untouched
	cmd = hooks(`printf '{"ok":1}'`, 60)["PreToolUse"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)["command"].(string)
	out, err := exec.Command("sh", "-c", cmd).Output()
	require.NoError(t, err)
	assert.Equal(t, `{"ok":1}`, string(out))

	// a hook that fails after it ran blocks too
	cmd = hooks("false", 60)["PreToolUse"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)["command"].(string)
	err = exec.Command("sh", "-c", cmd).Run()
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, 2, ee.ExitCode())
}

// The hook and the gate must agree on the identifiers used by existing rules.
func TestHookPreservesGateActions(t *testing.T) {
	for _, tc := range []struct{ wire, tool, input string }{
		{`{"tool_name":"Bash","tool_input":{"command":"ls"}}`, action.ShellTool, `{"command":"ls"}`},
		{`{"tool_name":"mcp__pao__search__query","tool_input":{"q":"a"}}`, action.MCPToolPrefix("pao") + "search__query", `{"q":"a"}`},
	} {
		call, err := Adapter{}.ParseHook(strings.NewReader(tc.wire))
		require.NoError(t, err)
		assert.Equal(t, tc.tool, call.Tool)
		assert.JSONEq(t, tc.input, string(call.Input))
	}
}
