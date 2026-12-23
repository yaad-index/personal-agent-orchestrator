package action

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAShellActionKeepsItsCommandLine(t *testing.T) {
	a, err := Of(ShellTool, json.RawMessage(`{"command":"eval \"$X\"\nreboot","description":"d"}`))
	require.NoError(t, err)
	require.NotNil(t, a.Refused)
	assert.Equal(t, "eval \"$X\"\nreboot", a.Line, "the line as the shell reads it, newline and all, not its JSON")
	a, err = Of("Read", json.RawMessage(`{"file_path":"x"}`))
	require.NoError(t, err)
	assert.Empty(t, a.Line)
	a, err = Of(ShellTool, json.RawMessage(`{"description":"d"}`))
	require.NoError(t, err)
	assert.Empty(t, a.Line)
}
