//go:build linux && contract && spike

package codex

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
)

func copyCodexPair(t *testing.T, bin, native string) {
	t.Helper()
	require.NoError(t, exec.Command("cp", bin, native).Run())
	require.NoError(t, exec.Command("cp", codeHost(bin), codeHost(native)).Run())
}

func TestConfinedNPM(t *testing.T) {
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native Codex executable")
	}
	pao := filepath.Join(t.TempDir(), "pao")
	out, err := exec.Command("go", "build", "-buildvcs=false", "-o", pao, "../../../cmd/pao").CombinedOutput()
	require.NoError(t, err, string(out))
	p, l := fixture(t, t.TempDir())
	link, launcher, native := npmFixture(t, l.Home)
	copyCodexPair(t, bin, native)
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
	check := "test ! -e " + backend.ShellQuote(neighbor) + " && "
	for _, file := range []string{native, codeHost(native)} {
		q := backend.ShellQuote(file)
		check += "test -x " + q + " && test ! -w " + q + " && "
	}
	cmd := exec.CommandContext(t.Context(), "sh", "-c", confine.PaneCommand(pao, spec, check+start.Command+" --version"))
	cmd.Dir = p.Workdir
	cmd.Env = append(start.Env, "HOME="+l.Home, "PATH="+os.Getenv("PATH"), backend.EnvAgentToken+"=fixture", backend.EnvMCPURL+"=http://127.0.0.1:1")
	out, err = cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	require.Contains(t, string(out), "codex-cli")
}

func TestConfiguredModes(t *testing.T) {
	planPrerequisites(t)
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native Codex executable")
	}
	t.Run("report-assigned", func(t *testing.T) {
		home := t.TempDir()
		_, _, native := npmFixture(t, home)
		copyCodexPair(t, bin, native)
		runConfiguredCLI(t, "report", nil, &modeTrial{mode: core.ModeAuto, assigned: true, home: home})
	})
	for _, tc := range []modeTrial{
		{mode: core.ModeAuto, assigned: true, shared: true}, {mode: core.ModeSkip, assigned: true, shared: true},
		{mode: core.ModeAuto}, {mode: core.ModeSkip}, {mode: core.ModePlan},
		{mode: core.ModeAuto, assigned: true}, {mode: core.ModeSkip, assigned: true},
	} {
		name := string(tc.mode)
		if tc.assigned {
			name += "-assigned"
		}
		if tc.shared {
			name += "-shared"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			_, _, native := npmFixture(t, home)
			copyCodexPair(t, bin, native)
			tc.home = home
			runConfiguredCLI(t, "shell", nil, &tc)
		})
	}
}
