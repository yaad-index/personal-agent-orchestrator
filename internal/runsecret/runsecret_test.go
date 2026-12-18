package runsecret

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const value = "sk-THE-SECRET-VALUE"

type values struct {
	mu sync.Mutex
	m  map[string]string
}

func (v *values) resolve(name string) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if x, ok := v.m[name]; ok {
		return []byte(x), nil
	}
	return nil, errors.New("no secret " + name)
}

func store(t *testing.T) (*Store, *values) {
	t.Helper()
	v := &values{m: map[string]string{"report-api": value, "deploy-key": "KEY", "empty": ""}}
	return &Store{Dir: filepath.Join(t.TempDir(), "run-secrets"), Resolve: v.resolve}, v
}

func TestASecretIsAFileOnlyTheNodeUserReadsWhileTheAgentCarriesItsTag(t *testing.T) {
	s, _ := store(t)
	require.NoError(t, s.Open("tmp-a"))
	require.NoError(t, s.Sync("tmp-a", []string{"report-api"}))
	path, err := s.Path("tmp-a", "report-api")
	require.NoError(t, err)
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, value, string(b))
	for p, mode := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700, s.Dir: 0o700} {
		info, err := os.Stat(p)
		require.NoError(t, err)
		assert.Equal(t, mode, info.Mode().Perm(), p)
	}

	// Granted another, revoked the first: in step, no relaunch.
	require.NoError(t, s.Sync("tmp-a", []string{"deploy-key"}))
	assert.NoFileExists(t, path, "revoked: gone")
	assert.FileExists(t, filepath.Join(filepath.Dir(path), "deploy-key"), "granted: there")
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temporary file is left")
}

func TestTheAgentIsGivenEveryPathAtLaunchWhetherTheFileIsThereOrNot(t *testing.T) {
	s, _ := store(t)
	env := s.Env("tmp-a", []string{"report-api", "deploy-key"})
	assert.Equal(t, []string{
		"PAO_SECRET_DEPLOY_KEY=" + filepath.Join(s.Dir, "tmp-a", "deploy-key"),
		"PAO_SECRET_REPORT_API=" + filepath.Join(s.Dir, "tmp-a", "report-api"),
	}, env, "the paths, never the values")
	assert.Equal(t, "PAO_SECRET_REPORT_API", EnvName("report-api"))
}

func TestAChangedValueIsWrittenAfresh(t *testing.T) {
	s, v := store(t)
	require.NoError(t, s.Open("tmp-a"))
	require.NoError(t, s.Sync("tmp-a", []string{"report-api"}))
	v.mu.Lock()
	v.m["report-api"] = "rotated"
	v.mu.Unlock()
	require.NoError(t, s.Sync("tmp-a", []string{"report-api"}))
	b, err := os.ReadFile(filepath.Join(s.Dir, "tmp-a", "report-api"))
	require.NoError(t, err)
	assert.Equal(t, "rotated", string(b))
}

func TestASecretThatCannotBeResolvedHasNoFileAndTheOthersStill(t *testing.T) {
	s, v := store(t)
	require.NoError(t, s.Open("tmp-a"))
	require.NoError(t, s.Sync("tmp-a", []string{"report-api"}))
	v.mu.Lock()
	delete(v.m, "report-api")
	v.mu.Unlock()
	err := s.Sync("tmp-a", []string{"report-api", "deploy-key", "empty"})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), value)
	assert.NoFileExists(t, filepath.Join(s.Dir, "tmp-a", "report-api"), "a value it cannot read now is not kept")
	assert.NoFileExists(t, filepath.Join(s.Dir, "tmp-a", "empty"))
	assert.FileExists(t, filepath.Join(s.Dir, "tmp-a", "deploy-key"))
}

func TestAnAgentNotRunningIsLeftAlone(t *testing.T) {
	s, _ := store(t)
	require.NoError(t, s.Sync("tmp-a", []string{"report-api"}))
	assert.NoDirExists(t, filepath.Join(s.Dir, "tmp-a"), "no directory, no session: nothing written")
	assert.Empty(t, s.Agents())
	require.NoError(t, s.Open("tmp-a"))
	assert.Equal(t, []string{"tmp-a"}, s.Agents())
}

func TestOpenStartsEmpty(t *testing.T) {
	s, _ := store(t)
	require.NoError(t, s.Open("tmp-a"))
	require.NoError(t, s.Sync("tmp-a", []string{"report-api"}))
	require.NoError(t, s.Open("tmp-a"))
	assert.NoFileExists(t, filepath.Join(s.Dir, "tmp-a", "report-api"), "what an earlier session left is gone")
}

func TestNamesCannotNameAPathOutsideTheStore(t *testing.T) {
	s, _ := store(t)
	assert.Error(t, s.Open("../x"))
	assert.Error(t, s.Sync("../x", nil))
	require.NoError(t, s.Open("tmp-a"))
	assert.Error(t, s.Sync("tmp-a", []string{"../x"}))
	assert.Error(t, s.Wipe("../x"))
	assert.Empty(t, s.Env("../x", []string{"report-api"}))
	assert.Empty(t, s.Env("tmp-a", []string{"../x"}))
}

func TestWipeAndSweepRemoveTheSecrets(t *testing.T) {
	s, _ := store(t)
	for _, a := range []string{"tmp-a", "tmp-b"} {
		require.NoError(t, s.Open(a))
		require.NoError(t, s.Sync(a, []string{"report-api"}))
	}
	require.NoError(t, s.Wipe("tmp-a"))
	assert.NoDirExists(t, filepath.Join(s.Dir, "tmp-a"))
	assert.DirExists(t, filepath.Join(s.Dir, "tmp-b"))
	require.NoError(t, s.Wipe("tmp-a"), "wiping twice is not an error")
	require.NoError(t, s.Sweep())
	assert.NoDirExists(t, filepath.Join(s.Dir, "tmp-b"))
	require.NoError(t, (&Store{Dir: filepath.Join(t.TempDir(), "never-made")}).Sweep(), "nothing to sweep")
}
