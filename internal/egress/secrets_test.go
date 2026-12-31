package egress

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

func TestTheProxyReadsASecretsDirectoryFileWithinIt(t *testing.T) {
	dir := t.TempDir()
	pao := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(pao, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\nsecrets:\n  - name: gh\n    file: secrets/gh\n    inject: {hosts: [a.test], env: GH_TOKEN}\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "secrets"), 0o700))
	outside := filepath.Join(dir, "elsewhere")
	require.NoError(t, os.WriteFile(outside, []byte("not-a-secret"), 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "secrets", "gh")))
	cfg, err := config.Load(pao)
	require.NoError(t, err)

	resolve := ProxySecret(cfg.Orchestrator, nil)
	_, err = resolve("gh")
	require.Error(t, err, "a link out of the secrets directory is not followed")
	assert.NotContains(t, err.Error(), "not-a-secret")

	require.NoError(t, os.Remove(filepath.Join(dir, "secrets", "gh")))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "secrets", "gh"), []byte("v"), 0o600))
	b, err := resolve("gh")
	require.NoError(t, err)
	assert.Equal(t, "v", string(b))
}
