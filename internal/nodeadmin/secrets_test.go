package nodeadmin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

const secretValue = "s3cr3t-value"

func TestASecretEntryIsWrittenAtRootAndTheOperatorIsToldWhereItsValueGoes(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	entry := "file: secrets/gh\ninject: {hosts: [api.github.com], env: GH_TOKEN}\ntags: [keys]\n"

	_, err := f.svc.Write(ctx, access.Agent("admin"), KindCreateSecret, config.EditSecret(config.Create, "gh", entry))
	require.ErrorIs(t, err, ErrForbidden, "a secret entry is a node-root change")
	out, err := f.svc.Write(ctx, access.Agent("root"), KindCreateSecret, config.EditSecret(config.Create, "gh", entry))
	require.NoError(t, err)
	assert.Equal(t, "pao.node_root.create_secret", out.Action)
	assert.Equal(t, config.NoteRestart, out.Result.Note)
	assert.Contains(t, f.read(t), "name: gh")

	f.warns = nil
	fill := f.svc.FillSecret(ctx, access.Agent("root"), KindCreateSecret, "gh")
	want := filepath.Join(f.dir, "secrets", "gh")
	assert.Contains(t, fill, want)
	assert.Contains(t, fill, "no trailing newline")
	require.Len(t, f.warns, 1, "the operator is told too")
	assert.Contains(t, f.warns[0], want)
	assert.Empty(t, f.svc.FillSecret(ctx, access.Agent("root"), KindRemoveSecret, "gh"))

	_, err = f.svc.Write(ctx, access.Agent("root"), KindCreateSecret, config.EditSecret(config.Create, "env", "env: GH_ENV\n"))
	require.NoError(t, err)
	fill = f.svc.FillSecret(ctx, access.Agent("root"), KindCreateSecret, "env")
	assert.Contains(t, fill, "GH_ENV")
	assert.Contains(t, fill, "restart the node")
}

func TestASecretCheckSaysWhatIsWrongAndNeverTheValue(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	write := func(entry string) {
		t.Helper()
		_, err := f.svc.Write(ctx, access.Agent("root"), KindCreateSecret, config.EditSecret(config.Create, "gh", entry))
		require.NoError(t, err)
	}
	write("file: secrets/gh\ninject: {hosts: [a.test, b.test], env: GH_TOKEN}\n")
	f.svc.Running = func(name string) (config.Secret, bool) {
		sec, err := f.svc.Store.SavedSecret(name)
		return sec, err == nil
	}
	statuses := map[string]int{"a.test": 200, "b.test": 200}
	var probed []string
	f.svc.Probe = func(_ context.Context, secret, host string) (int, bool, error) {
		probed = append(probed, secret+"@"+host)
		return statuses[host], false, nil
	}
	check := func() SecretCheck {
		t.Helper()
		res, err := f.svc.CheckSecret(ctx, access.Agent("root"), "gh")
		require.NoError(t, err)
		b, err := json.Marshal(res)
		require.NoError(t, err)
		assert.NotContains(t, string(b), secretValue, "the value is never returned")
		return res
	}
	file := filepath.Join(f.dir, "secrets", "gh")

	res := check()
	assert.False(t, res.OK)
	assert.Contains(t, strings.Join(res.Problems, "\n"), "does not exist")
	assert.Empty(t, probed, "no test request without a value")
	asked := len(f.gate.reqs)
	assert.Equal(t, "pao.node_root.check_secret", f.gate.reqs[asked-1].Tool)
	assert.Contains(t, string(f.gate.reqs[asked-1].Input), "a.test, b.test", "the gate is shown where the value goes")

	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	res = check()
	assert.Contains(t, strings.Join(res.Problems, "\n"), "is empty")

	require.NoError(t, os.WriteFile(file, []byte(secretValue+"\n"), 0o600))
	res = check()
	assert.False(t, res.OK)
	assert.Contains(t, strings.Join(res.Problems, "\n"), "newline")
	assert.Len(t, res.Hosts, 2, "a value with a stray newline is still tried")

	require.NoError(t, os.WriteFile(file, []byte(secretValue), 0o600))
	res = check()
	assert.True(t, res.OK, res.Problems)
	assert.Equal(t, "file "+file, res.Source)
	require.Len(t, res.Hosts, 2)
	assert.Equal(t, HostCheck{Host: "a.test", Status: 200}, res.Hosts[0])

	statuses["b.test"] = 403
	res = check()
	assert.False(t, res.OK)
	assert.True(t, res.Hosts[1].Refused)
	assert.Contains(t, strings.Join(res.Problems, "\n"), "b.test refused")

	f.svc.Probe = func(context.Context, string, string) (int, bool, error) {
		return 0, false, errors.New("no secret named \"gh\" is configured")
	}
	res = check()
	assert.Contains(t, strings.Join(res.Problems, "\n"), "next restart")

	_, err := f.svc.CheckSecret(ctx, access.Agent("admin"), "gh")
	require.ErrorIs(t, err, ErrForbidden, "a check is a node-root act")
	_, err = f.svc.CheckSecret(ctx, access.Agent("root"), "nope")
	require.ErrorIs(t, err, ErrInvalid)
	f.gate.d.Allow = false
	_, err = f.svc.CheckSecret(ctx, access.Agent("root"), "gh")
	require.ErrorIs(t, err, ErrDenied)
	assert.NotContains(t, f.log.String(), secretValue)
}

func TestASecretCheckRefusesALinkOutOfTheSecretsDirectory(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, err := f.svc.Write(ctx, access.Agent("root"), KindCreateSecret, config.EditSecret(config.Create, "gh", "file: secrets/gh\n"))
	require.NoError(t, err)
	outside := filepath.Join(f.dir, "elsewhere")
	require.NoError(t, os.WriteFile(outside, []byte(secretValue), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(f.dir, "secrets"), 0o700))
	require.NoError(t, os.Symlink(outside, filepath.Join(f.dir, "secrets", "gh")))
	res, err := f.svc.CheckSecret(ctx, access.Agent("root"), "gh")
	require.NoError(t, err)
	assert.False(t, res.OK)
	assert.Contains(t, strings.Join(res.Problems, "\n"), "links out of the secrets directory")
}

func TestASecretCheckOfAVariableUsesWhatTheNodeReadAtStart(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, err := f.svc.Write(ctx, access.Agent("root"), KindCreateSecret, config.EditSecret(config.Create, "gh", "env: GH_ENV\n"))
	require.NoError(t, err)
	res, err := f.svc.CheckSecret(ctx, access.Agent("root"), "gh")
	require.NoError(t, err)
	assert.Contains(t, strings.Join(res.Problems, "\n"), "restart the node", "nothing was read at start")

	read := map[string]string{"GH_ENV": " " + secretValue}
	f.svc.SecretEnv = func(name, env string) (string, bool) { v, ok := read[env]; return v, ok }
	res, err = f.svc.CheckSecret(ctx, access.Agent("root"), "gh")
	require.NoError(t, err)
	assert.Equal(t, "variable GH_ENV", res.Source)
	assert.Contains(t, strings.Join(res.Problems, "\n"), "whitespace")
	read["GH_ENV"] = secretValue
	res, err = f.svc.CheckSecret(ctx, access.Agent("root"), "gh")
	require.NoError(t, err)
	assert.True(t, res.OK, res.Problems)
}

func TestASecretCheckSendsNothingUntilTheNodeTakesTheSavedEntry(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, err := f.svc.Write(ctx, access.Agent("root"), KindCreateSecret, config.EditSecret(config.Create, "gh", "file: secrets/a\ninject: {hosts: [a.test], env: GH_TOKEN}\n"))
	require.NoError(t, err)
	running, err := f.svc.Store.SavedSecret("gh")
	require.NoError(t, err)
	f.svc.Running = func(name string) (config.Secret, bool) { return running, name == running.Name }
	var probed []string
	f.svc.Probe = func(_ context.Context, secret, host string) (int, bool, error) {
		probed = append(probed, secret+"@"+host)
		return 200, false, nil
	}
	require.NoError(t, os.MkdirAll(filepath.Join(f.dir, "secrets"), 0o700))
	for _, name := range []string{"a", "b"} {
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, "secrets", name), []byte(secretValue), 0o600))
	}
	res, err := f.svc.CheckSecret(ctx, access.Agent("root"), "gh")
	require.NoError(t, err)
	assert.True(t, res.OK, res.Problems)
	assert.Equal(t, []string{"gh@a.test"}, probed)

	for _, entry := range []string{
		"file: secrets/b\ninject: {hosts: [new.test], env: GH_TOKEN}\n",
		"file: secrets/b\ninject: {hosts: [a.test], env: GH_TOKEN}\n",
		"file: secrets/a\ninject: {hosts: [new.test], env: GH_TOKEN}\n",
	} {
		_, err = f.svc.Write(ctx, access.Agent("root"), KindEditSecret, config.EditSecret(config.Replace, "gh", entry))
		require.NoError(t, err, entry)
		probed = nil
		res, err = f.svc.CheckSecret(ctx, access.Agent("root"), "gh")
		require.NoError(t, err)
		assert.Empty(t, probed, "no test request before restart: %s", entry)
		assert.False(t, res.OK)
		assert.Contains(t, strings.Join(res.Problems, "\n"), "restart_node")
		require.Len(t, res.Hosts, 1)
		assert.Contains(t, res.Hosts[0].Note, "next restart")
	}
}
