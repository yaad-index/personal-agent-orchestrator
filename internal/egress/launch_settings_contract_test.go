//go:build linux && contract && spike

package egress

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
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
)

// Exercise the adapter's project settings in the real PAO namespace without
// signing in, starting a model turn or contacting a provider.
func TestNativeLaunchProfileSettings(t *testing.T) {
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native Codex executable")
	}
	require.True(t, filepath.IsAbs(bin))
	paoBin, ok := egresstest.SandboxBinary(t)
	if !ok {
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
	e.home = home
	e.binds = func(p core.Profile) ([]string, []string) { return table.HomeBinds(p, home) }
	work := filepath.Join(o.StateDir, "work")
	require.NoError(t, os.Mkdir(work, 0700))
	p := core.Profile{Name: "worker", Backend: "codex", Workdir: work, Provisioned: true, ProvisionedLogin: true, Account: "work", User: "alice", LoginOwner: "alice", WorkspaceID: "11111111-1111-4111-8111-111111111111", Inherit: []string{"mcp", "skills", "settings", "instructions"},
		Startup: core.Startup{Command: "codex -c forced_login_method=chatgpt --sandbox read-only --enable shell_tool"}, Transcript: core.Transcript{Format: "codex", Path: table.TranscriptDirs()["codex"](home, core.Profile{Workdir: work, Provisioned: true})}}
	l := backend.Launch{Home: home, MCPServer: "pao", MCPURL: "http://127.0.0.1:7433/mcp", Hook: "false"}
	require.NoError(t, os.Mkdir(filepath.Join(home, ".codex"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".codex", "auth.json"), []byte("{}"), 0600))
	start, err := table.Command(p, l)
	require.NoError(t, err)
	require.NotNil(t, start.Project)
	for _, name := range []string{"agents", "codex"} {
		dir := filepath.Join(work, "."+name, "skills", "fixture-"+name)
		require.NoError(t, os.MkdirAll(dir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: fixture-"+name+"\ndescription: Test marker.\n---\nFixture.\n"), 0600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(work, ".codex", "config.toml"), []byte("[mcp_servers.repository]\nurl='http://127.0.0.1:1'\n"), 0600))
	require.NoError(t, table.Check(p))
	// Replace the interactive command with a local inspection process.
	inspect := "exec " + backend.ShellQuote(bin) + " app-server"
	start.Project.Command = inspect
	policy := start.Project.Policy
	require.NotNil(t, policy)
	for _, tc := range []struct {
		name   string
		masked bool
	}{{"control", false}, {"mounted", true}, {"manual", true}} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name != "manual" {
				require.NoError(t, e.Register(p.Name))
			}
			s := start
			if !tc.masked {
				s.Project = nil
				s.Command = inspect
			}
			command, env, err := e.WrapStart(p, s)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, e.Stop(p.Name)) })
			check := e.PolicyCheck(p.Name)
			require.False(t, check(*policy), "staging alone is insufficient")
			skills, config, hooks := inspectLaunchProfileSettings(t, command, env, work, home, func() {
				require.Equal(t, tc.masked, check(*policy))
				changed := *policy
				changed.Data = append([]byte(nil), policy.Data...)
				changed.Data[0] ^= 1
				require.False(t, check(changed))
				changed = *policy
				changed.Path += ".other"
				require.False(t, check(changed))
			})
			require.False(t, check(*policy), "the namespace exited")
			var listed struct {
				Data []struct {
					Cwd   string
					Hooks []struct {
						Command, SourcePath, EventName string
						Enabled, IsManaged             bool
					}
				}
			}
			require.NoError(t, json.Unmarshal(hooks, &listed))
			require.Len(t, listed.Data, 1)
			require.Equal(t, work, listed.Data[0].Cwd)
			if tc.masked {
				require.Len(t, listed.Data[0].Hooks, 1)
				hook := listed.Data[0].Hooks[0]
				require.Equal(t, "preToolUse", hook.EventName)
				require.Contains(t, hook.Command, "false || exit 2")
				require.Equal(t, policy.Path, hook.SourcePath)
				require.True(t, hook.Enabled && hook.IsManaged)
			} else {
				// Some CLI versions list the private home hook before review.
				// The control must never report a managed or project hook.
				require.LessOrEqual(t, len(listed.Data[0].Hooks), 1)
				for _, h := range listed.Data[0].Hooks {
					require.False(t, h.IsManaged)
					require.Equal(t, filepath.Join(p.Transcript.Path, "live", "hooks.json"), h.SourcePath)
					require.Contains(t, h.Command, "false || exit 2")
				}
			}
			_, err = os.Lstat("/etc/codex")
			require.ErrorIs(t, err, os.ErrNotExist)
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

func inspectLaunchProfileSettings(t *testing.T, command string, env []string, work, home string, live func()) (skills, config, hooks json.RawMessage) {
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
	hooks = rpc("hooks/list", map[string]any{"cwds": []string{work}})
	config = rpc("config/read", map[string]any{"cwd": work})
	live()
	require.NoError(t, in.Close())
	require.NoError(t, cmd.Wait())
	return skills, config, hooks
}
