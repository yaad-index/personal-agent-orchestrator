package codex

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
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

func TestAllOffOrAKeptListSwitchesOffEveryOtherToolCodexCan(t *testing.T) {
	table := backend.Table{Name: Adapter{}}
	p, l := fixture(t, t.TempDir())
	p.Tools = core.Tools{Keep: &[]string{"apply_patch", "update_plan"}}
	require.NoError(t, table.Check(p))
	start, err := table.Command(p, l)
	require.NoError(t, err)
	for _, key := range []string{"features.shell_tool=false", "features.view_image=false", "tools.experimental_request_user_input.enabled=false", "web_search=disabled"} {
		require.Equal(t, 1, strings.Count(start.Command, " -c "+key), key)
	}
	require.NotContains(t, start.Command, "tools.update_plan.enabled=false", "a kept tool stays on")

	for name, tools := range map[string]core.Tools{"all": {All: true}, "keep": {Keep: &[]string{"update_plan"}}} {
		p.Tools = tools
		require.ErrorContains(t, table.Check(p), `codex cannot turn "apply_patch" off, which this tools form would`, name)
		_, err := table.Command(p, l)
		require.ErrorContains(t, err, "apply_patch", name)
	}
}

func TestAKeptListMayNotSplitASwitchCodexTurnsOffForTwoTools(t *testing.T) {
	table := backend.Table{Name: Adapter{}}
	p, l := fixture(t, t.TempDir())
	for _, keep := range [][]string{
		{"apply_patch", "exec_command"}, {"apply_patch", "write_stdin"},
		{"apply_patch", "request_user_input"}, {"apply_patch", "request_user_input_async"},
	} {
		p.Tools = core.Tools{Keep: &keep}
		require.ErrorContains(t, table.Check(p), "off only together", keep)
		_, err := table.Command(p, l)
		require.ErrorContains(t, err, "off only together", keep)
	}
	for _, keep := range [][]string{
		{"apply_patch", "exec_command", "write_stdin"},
		{"apply_patch", "request_user_input", "request_user_input_async"},
	} {
		p.Tools = core.Tools{Keep: &keep}
		require.NoError(t, table.Check(p), keep)
		start, err := table.Command(p, l)
		require.NoError(t, err, keep)
		if slices.Contains(keep, "exec_command") {
			require.NotContains(t, start.Command, "features.shell_tool=false", "both kept: the shell stays on")
		} else {
			require.NotContains(t, start.Command, "experimental_request_user_input.enabled=false", "both kept: asking stays on")
		}
	}
}

// toolSwitch is the launch setting that turns each built-in tool off.
var toolSwitch = map[string]string{
	"exec_command": "features.shell_tool=false", "write_stdin": "features.shell_tool=false",
	"request_user_input": "tools.experimental_request_user_input.enabled=false", "request_user_input_async": "tools.experimental_request_user_input.enabled=false",
	"update_plan": "tools.update_plan.enabled=false", "view_image": "features.view_image=false", "web_search": "web_search=disabled",
}

func TestTheToolsShownAreTheToolsTheLaunchLeavesOn(t *testing.T) {
	table := backend.Table{Name: Adapter{}}
	p, l := fixture(t, t.TempDir())
	for name, tools := range map[string]core.Tools{
		"one of the shell's": {Disable: &[]string{"write_stdin"}},
		"the other":          {Disable: &[]string{"exec_command"}},
		"one way to ask":     {Disable: &[]string{"request_user_input_async"}},
		"a single":           {Disable: &[]string{"web_search"}},
		"kept, pairs whole":  {Keep: &[]string{"apply_patch", "exec_command", "write_stdin"}},
		"nothing":            {},
	} {
		p.Tools = tools
		start, err := table.Command(p, l)
		require.NoError(t, err, name)
		b, ok := table.Builtins(p, core.Tools{})
		require.True(t, ok)
		for tool, setting := range toolSwitch {
			launchedOff := strings.Contains(start.Command, " -c "+setting)
			require.Equal(t, launchedOff, slices.Contains(b.Off, tool), "%s: %s", name, tool)
			require.Equal(t, !launchedOff, slices.Contains(b.On, tool), "%s: %s", name, tool)
		}
	}
}
