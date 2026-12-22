//go:build linux && contract && spike

package codex

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
)

func TestConfinedNPM(t *testing.T) {
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native Codex executable")
	}
	pao := filepath.Join(t.TempDir(), "pao")
	out, err := exec.Command("go", "build", "-o", pao, "../../../cmd/pao").CombinedOutput()
	require.NoError(t, err, string(out))
	p, l := fixture(t, t.TempDir())
	link, launcher, native := npmFixture(t, l.Home)
	require.NoError(t, exec.Command("cp", bin, native).Run())
	neighbor := filepath.Join(filepath.Dir(native), "private")
	require.NoError(t, os.WriteFile(neighbor, nil, 0600))
	p.Startup.Command = "codex" + chatLogin + editOption + shellOption
	live := filepath.Join(p.Transcript.Path, "live")
	require.NoError(t, os.MkdirAll(live, 0700))
	nativeFixtureLogin(t, live, "synthetic", "fixture-refresh")
	a := Adapter{}
	start, err := a.Command(p, l)
	require.NoError(t, err)
	rw, ro := a.SessionBinds(p, l.Home)
	spec := confine.Spec{Socket: filepath.Join(t.TempDir(), "unused"), Mask: []string{l.Home}, Keep: rw, ReadOnly: append([]string{link, filepath.Dir(launcher)}, ro...)}
	check := "test ! -e " + backend.ShellQuote(neighbor) + " && test ! -w " + backend.ShellQuote(native) + " && "
	cmd := exec.CommandContext(t.Context(), "sh", "-c", confine.PaneCommand(pao, spec, check+start.Command+" --version"))
	cmd.Dir = p.Workdir
	cmd.Env = append(start.Env, "HOME="+l.Home, "PATH="+os.Getenv("PATH"), backend.EnvAgentToken+"=fixture", backend.EnvMCPURL+"=http://127.0.0.1:1")
	out, err = cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	require.Contains(t, string(out), "codex-cli")
}
