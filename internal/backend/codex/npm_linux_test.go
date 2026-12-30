package codex

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
)

func npmFixture(t *testing.T, home string) (string, string, string) {
	t.Helper()
	bin := filepath.Join(home, "bin")
	pkg := filepath.Join(home, "lib/node_modules/@openai/codex")
	launcher := filepath.Join(pkg, "bin/codex.js")
	platform := "codex-linux-x64/vendor/x86_64-unknown-linux-musl"
	if runtime.GOARCH == "arm64" {
		platform = "codex-linux-arm64/vendor/aarch64-unknown-linux-musl"
	} else if runtime.GOARCH != "amd64" {
		t.Skip("requires a supported npm platform")
	}
	native := filepath.Join(pkg, "node_modules/@openai", platform, "bin/codex")
	for _, dir := range []string{bin, filepath.Dir(launcher), filepath.Dir(native)} {
		require.NoError(t, os.MkdirAll(dir, 0700))
	}
	require.NoError(t, os.WriteFile(launcher, []byte("#!/bin/sh\nexit 99\n"), 0700))
	link := filepath.Join(bin, "codex")
	require.NoError(t, os.Symlink(launcher, link))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return link, launcher, native
}

func TestHomeNPM(t *testing.T) {
	p, l := fixture(t, filepath.Join(t.TempDir(), "user's [home]"))
	_, _, native := npmFixture(t, l.Home)
	a := Adapter{}
	_, err := a.Command(p, l)
	require.ErrorContains(t, err, "unique native")
	unrelated := filepath.Join(l.Home, "private")
	require.NoError(t, os.WriteFile(unrelated, nil, 0700))
	require.NoError(t, os.Symlink(unrelated, native))
	_, err = a.Command(p, l)
	require.ErrorContains(t, err, "without symlinks")
	resolved, err := sandboxBinary()
	require.NoError(t, err)
	require.Equal(t, unrelated, resolved)
	require.NoError(t, os.Remove(native))
	require.NoError(t, os.WriteFile(native, nil, 0700))
	host := codeHost(native)
	for _, setup := range []func() error{
		func() error { return nil },
		func() error { return os.Symlink(unrelated, host) },
		func() error { return os.WriteFile(host, nil, 0600) },
	} {
		require.NoError(t, setup())
		_, err = a.Command(p, l)
		require.ErrorContains(t, err, "codex-code-mode-host")
		_, ro := a.SessionBinds(p, l.Home)
		require.NotContains(t, ro, host)
		_ = os.Remove(host)
	}
	require.NoError(t, os.WriteFile(host, nil, 0700))
	p.Startup.Command += editOption + shellOption
	start, err := a.Command(p, l)
	require.NoError(t, err)
	require.Contains(t, start.Command, "exec "+backend.ShellQuote(native)+chatLogin+" --model")
	_, ro := a.SessionBinds(p, l.Home)
	require.Equal(t, []string{filepath.Join(p.Transcript.Path, "live/hooks.json"), native, host}, ro)
	_, ro = a.SessionBinds(p, t.TempDir())
	require.Len(t, ro, 1)
	other := filepath.Join(filepath.Dir(native), "../../other/bin/codex")
	require.NoError(t, os.MkdirAll(filepath.Dir(other), 0700))
	require.NoError(t, os.WriteFile(other, nil, 0700))
	_, err = a.Command(p, l)
	require.ErrorContains(t, err, "unique native")
}

func TestHomeNPMHoisted(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	_, _, native := npmFixture(t, l.Home)
	hoisted := strings.Replace(native, "/codex/node_modules/@openai/", "/", 1)
	require.NoError(t, os.MkdirAll(filepath.Dir(hoisted), 0700))
	require.NoError(t, os.WriteFile(codeHost(hoisted), nil, 0700))
	require.NoError(t, os.WriteFile(hoisted, nil, 0700))
	a := Adapter{}
	start, err := a.Command(p, l)
	require.NoError(t, err)
	require.Contains(t, start.Command, "exec "+backend.ShellQuote(hoisted)+chatLogin+" --model")
	other := filepath.Join(filepath.Dir(hoisted), "../../unknown/bin/codex")
	require.NoError(t, os.MkdirAll(filepath.Dir(other), 0700))
	require.NoError(t, os.Rename(hoisted, other))
	_, err = a.Command(p, l)
	require.ErrorContains(t, err, "platform executable")
}

func TestHomeStandalone(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	t.Setenv("PATH", l.Home)
	native := filepath.Join(l.Home, "codex")
	require.NoError(t, os.WriteFile(native, nil, 0700))
	require.NoError(t, os.WriteFile(codeHost(native), nil, 0700))
	a := Adapter{}
	start, err := a.Command(p, l)
	require.NoError(t, err)
	require.Contains(t, start.Command, "exec "+backend.ShellQuote(native)+chatLogin+" --model")
	_, ro := a.SessionBinds(p, l.Home)
	require.Equal(t, []string{filepath.Join(p.Transcript.Path, "live/hooks.json"), native, codeHost(native)}, ro)
}

func TestHomeNPMAlias(t *testing.T) {
	real := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	require.NoError(t, os.Symlink(real, alias))
	p, l := fixture(t, alias)
	link, _, native := npmFixture(t, real)
	require.NoError(t, os.WriteFile(codeHost(native), nil, 0700))
	require.NoError(t, os.WriteFile(native, nil, 0700))
	for _, dir := range []string{filepath.Dir(link), filepath.Join(alias, "bin")} {
		t.Setenv("PATH", dir)
		a := Adapter{}
		start, err := a.Command(p, l)
		require.NoError(t, err)
		require.Contains(t, start.Command, "exec "+backend.ShellQuote(native)+chatLogin+" --model")
		_, ro := a.SessionBinds(p, l.Home)
		require.Contains(t, ro, native)
	}
}
