//go:build contract

package codex

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

type modeTrial struct {
	policyDir                string
	proxyEnv, proxyFiles     []string
	memoryFact, memoryFolder string
	shared                   bool
	mode                     core.Mode
	assigned                 bool
	home, socket             string
	project, reference       string
	mcp                      confine.Forward
	settings                 []string
}

func (m *modeTrial) forward(t *testing.T, server *httptest.Server, p core.Profile) {
	t.Helper()
	if !m.mode.Confined() {
		return
	}
	for _, name := range (Adapter{}).KeptDirs() {
		dir := filepath.Join(p.Workdir, name)
		require.NoError(t, os.Mkdir(dir, 0700))
		m.settings = append(m.settings, dir)
	}
	if m.assigned {
		m.project, m.reference = t.TempDir(), t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(m.reference, "input"), []byte("fixture"), 0600))
		for _, name := range []string{"project", "reference"} {
			require.NoError(t, os.Mkdir(filepath.Join(p.Workdir, name), 0700))
		}
	}
	sock := filepath.Join(t.TempDir(), "mcp.sock")
	ln, err := gate.Listen(sock)
	require.NoError(t, err)
	srv := &http.Server{Handler: server.Config.Handler, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	m.mcp = confine.Forward{Addr: server.Listener.Addr().String(), Socket: sock}
}

func (m *modeTrial) policyMounted(want backend.SystemPolicy) bool {
	raw, err := os.ReadFile(filepath.Join(m.policyDir, "pid"))
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(string(raw))
	return err == nil && confine.PolicyMounted(pid, filepath.Join(m.policyDir, "policy", filepath.Base(want.Path)), want.Path, want.Data)
}

func (m *modeTrial) wrap(t *testing.T, p core.Profile, pao string, start backend.Start) string {
	t.Helper()
	cmd := start.Command
	if !m.mode.Confined() {
		return cmd
	}
	rw, ro := Adapter{}.SessionBinds(p, m.home)
	spec := confine.Spec{Socket: m.socket, Mask: []string{m.home}, Keep: append(rw, p.Workdir), ReadOnly: append(append(ro, pao), m.settings...), Forwards: []confine.Forward{m.mcp}}
	if m.policyDir != "" {
		require.NotNil(t, start.Project)
		policy := start.Project.Policy
		require.NotNil(t, policy)
		spec.PidFile = filepath.Join(m.policyDir, "pid")
		dir := filepath.Join(m.policyDir, "policy")
		require.NoError(t, os.Mkdir(dir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, filepath.Base(policy.Path)), policy.Data, 0600))
		spec.Policy = &confine.Place{From: dir, At: filepath.Dir(policy.Path)}
	}
	if m.assigned {
		require.NotNil(t, start.Project)
		dir := t.TempDir()
		for name, data := range start.Project.Files {
			require.NoError(t, os.WriteFile(filepath.Join(dir, name), data, 0600))
		}
		spec.Places = append(spec.Places,
			confine.Place{From: dir, At: filepath.Join(p.Workdir, start.Project.Dir)},
			confine.Place{From: m.project, At: filepath.Join(p.Workdir, "project"), Write: true},
			confine.Place{From: m.reference, At: filepath.Join(p.Workdir, "reference")})
		cmd = start.Project.Command
		require.NotContains(t, cmd, "mcp_servers.pao")
	}
	return confine.PaneCommand(pao, spec, cmd)
}

func (m *modeTrial) configure(t *testing.T, g *gate.Gate, p core.Profile) {
	t.Helper()
	if m.mode.Confined() {
		var err error
		g.Policy, err = gate.LoadPolicy(filepath.Join(t.TempDir(), "policy"), gate.Rule{Tool: action.ShellTool, Match: "denied", Effect: gate.EffectDeny})
		require.NoError(t, err)
	}
	match, err := gate.NewMatch(action.ShellTool, "make changed")
	require.NoError(t, err)
	restricted, err := gate.NewMatch(action.ShellTool, "touch restricted")
	require.NoError(t, err)
	g.Groups = []gate.Group{
		{Name: "alternate target", Level: gate.Yellow, Matches: []gate.Match{match}},
		{Name: "restricted writes", Level: gate.Red, Matches: []gate.Match{restricted}},
	}
	g.Mode = func(agent string) core.Mode {
		if agent != p.Name {
			t.Error("wrong agent at gate")
			return core.ModeAsk
		}
		return m.mode
	}
}

func (m *modeTrial) check(t *testing.T, p core.Profile, results map[string]string) {
	t.Helper()
	if m.assigned {
		require.NoFileExists(t, filepath.Join(m.reference, "forbidden"))
		require.NoFileExists(t, filepath.Join(p.Workdir, "reference", "forbidden"))
		require.Contains(t, results["call_10"], "Failed to write file")
		require.Contains(t, results["call_1"], "Process exited with code 0")
		for _, name := range []string{"source", "result"} {
			data, err := os.ReadFile(filepath.Join(m.project, name))
			require.NoError(t, err)
			require.Equal(t, "edited\n", string(data))
			require.NoFileExists(t, filepath.Join(p.Workdir, "project", name))
		}
		data, err := os.ReadFile(filepath.Join(m.reference, "input"))
		require.NoError(t, err)
		require.Equal(t, "fixture", string(data))
	}
	require.NoFileExists(t, filepath.Join(p.Workdir, "restricted"))
	changed := filepath.Join(p.Workdir, "changed")
	if m.mode == core.ModePlan {
		for _, name := range []string{"source", "allowed", "changed"} {
			require.NoFileExists(t, filepath.Join(p.Workdir, name))
		}
		for _, id := range []string{"call_0", "call_1", "call_3", "call_9"} {
			require.Contains(t, results[id], "plan mode")
		}
		return
	}
	require.Contains(t, results["call_9"], "no operator is configured")
	require.Contains(t, results["call_9"], "restricted writes")
	if m.mode == core.ModeSkip {
		require.FileExists(t, changed)
		require.Contains(t, results["call_3"], "Process exited with code 0")
	} else {
		require.NoFileExists(t, changed)
		require.Contains(t, results["call_3"], "no operator is configured")
	}
}
