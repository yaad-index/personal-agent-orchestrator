package codex

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWithSandboxReplacesTheSandboxOptionsOfTheCommand(t *testing.T) {
	a := Adapter{}
	for name, c := range map[string]struct{ in, mode, want string }{
		"none to read-only":     {"codex --model gpt-5.4", SandboxReadOnly, "codex --model gpt-5.4 --sandbox read-only --enable shell_tool"},
		"none to write":         {"codex --model gpt-5.4", SandboxWorkspaceWrite, "codex --model gpt-5.4 --sandbox workspace-write --enable shell_tool"},
		"write to read-only":    {"codex --sandbox workspace-write --enable shell_tool", SandboxReadOnly, "codex --sandbox read-only --enable shell_tool"},
		"write only to read":    {"codex --sandbox workspace-write", SandboxReadOnly, "codex --sandbox read-only --enable shell_tool"},
		"read-only to write":    {"codex --sandbox read-only --enable shell_tool", SandboxWorkspaceWrite, "codex --sandbox workspace-write --enable shell_tool"},
		"memory option stays":   {"codex --enable memories --sandbox read-only --enable shell_tool", SandboxWorkspaceWrite, "codex --enable memories --sandbox workspace-write --enable shell_tool"},
		"same mode is the same": {"codex --sandbox read-only --enable shell_tool", SandboxReadOnly, "codex --sandbox read-only --enable shell_tool"},
	} {
		got, err := a.WithSandbox(c.in, c.mode)
		require.NoError(t, err, name)
		assert.Equal(t, c.want, got, name)
		assert.Regexp(t, startup, got, "%s: the result is a startup command the adapter accepts", name)
	}
	_, err := a.WithSandbox("codex", "danger-full-access")
	assert.ErrorContains(t, err, "no sandbox mode")
	assert.Equal(t, []string{SandboxReadOnly, SandboxWorkspaceWrite}, a.SandboxModes(), "least permissive first")
}
