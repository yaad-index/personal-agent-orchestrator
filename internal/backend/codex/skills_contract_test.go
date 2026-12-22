//go:build linux && contract && spike

package codex

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func skillScan() map[string]any {
	return map[string]any{"cwds": []string{"/work"}, "forceReload": true}
}

// These workers have no skill grants. Only CLI-bundled system skills
// in the fresh home are expected, even when rechecking an idle thread.
func fixtureSkills(raw json.RawMessage) bool {
	var response struct {
		Data []struct {
			Cwd    string
			Errors []json.RawMessage
			Skills []struct {
				Scope, Path string
				PluginID    json.RawMessage
			}
		}
	}
	if json.Unmarshal(raw, &response) != nil || len(response.Data) != 1 {
		return false
	}
	d := response.Data[0]
	if d.Cwd != "/work" || d.Errors == nil || len(d.Errors) != 0 || d.Skills == nil {
		return false
	}
	for _, s := range d.Skills {
		if s.Scope != "system" || filepath.Clean(s.Path) != s.Path || !strings.HasPrefix(s.Path, "/home/test/.codex/skills/.system/") || string(s.PluginID) != "null" {
			return false
		}
	}
	return true
}

func seedProjectSkill(t *testing.T, work, root string) {
	t.Helper()
	name := "fixture-" + strings.TrimPrefix(root, ".")
	dir := filepath.Join(work, root, "skills", name)
	require.NoError(t, os.MkdirAll(dir, 0700))
	body := "---\nname: " + name + "\ndescription: Fixture project marker.\n---\nProject marker.\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0600))
}

// Positive control for the same project files hidden by the worker mounts.
// Leave both roots visible in a networkless server with no account or TUI.
func TestNativeProjectSkills(t *testing.T) {
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native Codex executable")
	}
	require.True(t, filepath.IsAbs(bin))
	work, home := t.TempDir(), t.TempDir()
	seedProjectSkill(t, work, ".agents")
	seedProjectSkill(t, work, ".codex")
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.toml"), []byte("[projects.\"/work\"]\ntrust_level=\"trusted\"\n"), 0600))
	shared := fmt.Sprintf("/tmp/codex-daemon-%d", os.Getuid())
	sockets := fixtureSocketDir(t)
	args := nativeFixtureArgs(bin, sockets, shared)
	args = append(args, "--unshare-net", "--bind", home, "/home/test/.codex", "--bind", work, "/work", "--chdir", "/work", "--", "/opt/codex", "app-server", "--listen", "unix://"+shared+"/rpc.sock")
	s := remoteSession{server: exec.Command("bwrap", args...), socket: filepath.Join(sockets, "rpc.sock")}
	require.NoError(t, s.server.Start())
	t.Cleanup(s.stop)
	s.wait(t)
	c, _ := inspectFixtureServer(t, s.socket)
	raw := fixtureRPC(t, c, "skills/list", skillScan())
	require.Contains(t, string(raw), "/work/.agents/skills/fixture-agents/SKILL.md")
	require.Contains(t, string(raw), "/work/.codex/skills/fixture-codex/SKILL.md")
	require.False(t, fixtureSkills(raw))
}

func TestWorkerSkills(t *testing.T) {
	const good = `{"data":[{"cwd":"/work","errors":[],"skills":[{"scope":"system","path":"/home/test/.codex/skills/.system/example/SKILL.md","pluginId":null}]}]}`
	require.True(t, fixtureSkills([]byte(good)))
	require.False(t, fixtureSkills(nil))
	for _, tc := range []struct{ name, from, to string }{
		{"wrong root", "/work", "/other"},
		{"scan error", `"errors":[]`, `"errors":[{}]`},
		{"missing errors", `"errors":[],`, ""},
		{"missing skills", `"skills"`, `"other"`},
		{"plugin", `"pluginId":null`, `"pluginId":"extra"`},
		{"user scope", `"system"`, `"user"`},
		{"project path", "/home/test/.codex/skills/.system/", "/work/.agents/skills/"},
		{"unclean path", "example/", "../example/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(strings.Replace(good, tc.from, tc.to, 1))
			require.True(t, json.Valid(raw))
			require.False(t, fixtureSkills(raw))
		})
	}
}
