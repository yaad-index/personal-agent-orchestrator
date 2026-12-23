//go:build linux && contract && spike

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Exercise the adapter's project settings in the real PAO namespace without
// admitting a recipe, signing in, starting a turn or trusting a gate.
func TestNativeRecipeSettings(t *testing.T) {
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native Codex executable")
	}
	require.True(t, filepath.IsAbs(bin))
	if _, ok := confining(t); !ok {
		t.Skip("requires user namespaces")
	}
	if _, err := os.Lstat("/etc/codex"); !os.IsNotExist(err) {
		t.Skip("preserve administrator policy")
	}
	e, o := testPlane(t)
	e.self = paoBin
	e.drv.LookupNetIP = func(context.Context, string, string) ([]netip.Addr, error) { return nil, errors.New("offline fixture") }
	e.drv.Dial = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("offline fixture") }
	table := builtin.Table()
	e.kept = table.KeptDirs()
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := filepath.Join(o.StateDir, "work")
	require.NoError(t, os.Mkdir(work, 0700))
	p := core.Profile{Name: "worker", Backend: "codex", Workdir: work, AssignedHome: true, Inherit: []string{"mcp", "skills", "settings", "instructions"},
		Startup: core.Startup{Command: "codex"}, Transcript: core.Transcript{Format: "codex", Path: table.TranscriptDirs()["codex"](home, work)}}
	l := backend.Launch{Home: home, MCPServer: "pao", MCPURL: "http://127.0.0.1:7433/mcp", Hook: "false"}
	start, err := table.Command(p, l)
	require.NoError(t, err)
	require.NotNil(t, start.Project)
	for _, name := range []string{"agents", "codex"} {
		dir := filepath.Join(work, "."+name, "skills", "fixture-"+name)
		require.NoError(t, os.MkdirAll(dir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: fixture-"+name+"\ndescription: Test marker.\n---\nFixture.\n"), 0600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(work, ".codex", "config.toml"), []byte("[mcp_servers.repository]\nurl='http://127.0.0.1:1'\n"), 0600))
	p.AssignedHome, p.Provisioned = false, true
	require.Error(t, table.Check(p))
	// Replace the interactive command with a local inspection process.
	inspect := "exec " + backend.ShellQuote(bin) + " app-server"
	start.Project.Command = inspect
	for _, tc := range []struct {
		name   string
		masked bool
	}{{"control", false}, {"mounted", true}} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, e.register(p.Name))
			s := start
			if !tc.masked {
				s.Project = nil
				s.Command = inspect
			}
			command, env, err := e.wrapStart(p, s)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, e.stop(p.Name)) })
			skills, config := inspectRecipeSettings(t, command, env, work, home)
			var scan struct {
				Data []struct {
					Cwd    string
					Errors []json.RawMessage
					Skills []struct{ Name string }
				}
			}
			require.NoError(t, json.Unmarshal(skills, &scan))
			require.Len(t, scan.Data, 1)
			require.Equal(t, work, scan.Data[0].Cwd)
			require.NotNil(t, scan.Data[0].Errors)
			require.Empty(t, scan.Data[0].Errors)
			require.NotNil(t, scan.Data[0].Skills)
			var names []string
			for _, skill := range scan.Data[0].Skills {
				names = append(names, skill.Name)
			}
			var effective struct {
				Config struct {
					Servers map[string]struct{ URL string } `json:"mcp_servers"`
				}
			}
			require.NoError(t, json.Unmarshal(config, &effective))
			servers := effective.Config.Servers
			if tc.masked {
				require.NotContains(t, names, "fixture-codex")
				require.NotContains(t, names, "fixture-agents")
				require.NotContains(t, servers, "repository")
				require.Equal(t, l.MCPURL, servers["pao"].URL)
			} else {
				require.Contains(t, names, "fixture-codex")
				require.Contains(t, names, "fixture-agents")
				require.Equal(t, "http://127.0.0.1:1", servers["repository"].URL)
				require.NotContains(t, servers, "pao")
			}
		})
	}
}

func inspectRecipeSettings(t *testing.T, command string, env []string, work, home string) (skills, config json.RawMessage) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = work
	cmd.Env = append(env, "GIT_ALLOW_PROTOCOL=file", "HOME="+home, "PATH="+os.Getenv("PATH"))
	in, err := cmd.StdinPipe()
	require.NoError(t, err)
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	cmd.WaitDelay = time.Second
	require.NoError(t, cmd.Start())
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	}()
	send, recv := json.NewEncoder(in), json.NewDecoder(out)
	rpc := func(method string, args any) json.RawMessage {
		require.NoError(t, send.Encode(map[string]any{"method": method, "id": method, "params": args}))
		for {
			var msg struct {
				ID     string
				Result json.RawMessage
			}
			require.NoError(t, recv.Decode(&msg))
			if msg.ID == method {
				require.NotEmpty(t, msg.Result)
				return msg.Result
			}
		}
	}
	rpc("initialize", map[string]any{"clientInfo": map[string]string{"name": "pao_inspection", "version": "0.1.0"}})
	require.NoError(t, send.Encode(map[string]string{"method": "initialized"}))
	skills = rpc("skills/list", map[string]any{"cwds": []string{work}, "forceReload": true})
	config = rpc("config/read", map[string]any{"cwd": work})
	require.NoError(t, in.Close())
	require.NoError(t, cmd.Wait())
	return skills, config
}
