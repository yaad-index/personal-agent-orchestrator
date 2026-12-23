package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
)

func TestNativeExclusions(t *testing.T) {
	a := Adapter{}
	table := backend.Table{Name: a}
	p, l := fixture(t, t.TempDir())
	original := p
	p.Tools.Disable = &[]string{"write_stdin", "exec_command", "request_user_input", "update_plan", "view_image", "web_search"}
	require.NoError(t, table.Check(p))
	start, err := table.Command(p, l)
	require.NoError(t, err)
	for _, key := range []string{"features.shell_tool=false", "features.view_image=false", "tools.experimental_request_user_input.enabled=false", "tools.update_plan.enabled=false", "web_search=disabled"} {
		require.Equal(t, 1, strings.Count(start.Command, " -c "+key), key)
	}
	home := filepath.Join(p.Transcript.Path, "live")
	path := filepath.Join(home, "config.toml")
	config, err := os.ReadFile(path)
	require.NoError(t, err)
	state := "\n[hooks.state.\"" + filepath.Join(home, "hooks.json") + ":pre_tool_use:0:0\"]\ntrusted_hash = \"sha256:" + strings.Repeat("a", 64) + "\"\n"
	require.NoError(t, os.WriteFile(path, append(config, state...), 0600))
	require.True(t, a.Ready(p, l))
	require.False(t, a.Ready(original, l))
	p.Tools.Disable = &[]string{"web_search", "update_plan", "view_image", "exec_command", "request_user_input_async"}
	require.True(t, a.Ready(p, l))
	p.Tools.Disable = &[]string{"view_image"}
	require.False(t, a.Ready(p, l))
	_, err = table.Command(original, l)
	require.NoError(t, err)
	require.True(t, a.Ready(original, l))
	require.False(t, a.Ready(p, l))
}

func TestUnsupportedExclusions(t *testing.T) {
	a := Adapter{}
	table := backend.Table{Name: a}
	p, l := fixture(t, t.TempDir())
	for _, name := range []string{"apply_patch", "Bash", "AskUserQuestion", "view_image; echo unsafe"} {
		p.Tools.Disable = &[]string{name}
		require.ErrorContains(t, table.Check(p), "tools.disable")
		_, err := a.Command(p, l)
		require.ErrorContains(t, err, name)
	}
	for _, option := range []string{readShellOption, editOption + shellOption} {
		q := p
		q.Startup.Command += option
		q.Tools.Disable = &[]string{"write_stdin"}
		require.ErrorContains(t, table.Check(q), "conflicts")
		_, err := a.Command(q, l)
		require.ErrorContains(t, err, "conflicts")
	}
}
