package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpgradeFileAppliesEachUpgradeAndWritesOnlyAChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pao.yaml")
	require.NoError(t, os.WriteFile(path, []byte("old_key: 1\n"), 0o600))
	rename := Upgrade{Name: "rename old_key", Apply: func(raw []byte) ([]byte, bool, error) {
		s := string(raw)
		if !strings.Contains(s, "old_key") {
			return nil, false, nil
		}
		return []byte(strings.ReplaceAll(s, "old_key", "new_key")), true, nil
	}}
	none := Upgrade{Name: "nothing", Apply: func([]byte) ([]byte, bool, error) { return nil, false, nil }}

	applied, err := upgradeFile(path, []Upgrade{none, rename})
	require.NoError(t, err)
	assert.Equal(t, []string{"rename old_key"}, applied)
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "new_key: 1\n", string(b))

	applied, err = upgradeFile(path, []Upgrade{rename})
	require.NoError(t, err)
	assert.Empty(t, applied, "an upgraded file needs nothing more")
}

func TestAFailedUpgradeWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pao.yaml")
	require.NoError(t, os.WriteFile(path, []byte("a: 1\n"), 0o600))
	change := Upgrade{Name: "change", Apply: func([]byte) ([]byte, bool, error) { return []byte("b: 2\n"), true, nil }}
	fail := Upgrade{Name: "fail", Apply: func([]byte) ([]byte, bool, error) { return nil, false, errors.New("cannot") }}
	_, err := upgradeFile(path, []Upgrade{change, fail})
	require.ErrorContains(t, err, "upgrade fail: cannot")
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "a: 1\n", string(b))
}

func TestThisBuildsUpgradesLeaveACurrentConfigurationAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pao.yaml")
	require.NoError(t, os.WriteFile(path, []byte("orchestrator:\n  node: n1\n"), 0o600))
	_, err := UpgradeFile(path)
	require.NoError(t, err)
}

func TestUpgradeFileKeepsASymlinkedConfigurationALink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "real.yaml"), filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(target, []byte("a: 1\n"), 0o600))
	require.NoError(t, os.Symlink(target, link))
	change := Upgrade{Name: "change", Apply: func([]byte) ([]byte, bool, error) { return []byte("b: 2\n"), true, nil }}
	_, err := upgradeFile(link, []Upgrade{change})
	require.NoError(t, err)
	got, err := os.Readlink(link)
	require.NoError(t, err, "still a link")
	assert.Equal(t, target, got)
	b, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "b: 2\n", string(b))
}
