package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

const reloadBase = "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"

// reloadNode writes a node's configuration with body after its base, and a
// reloader holding what it loads.
func reloadNode(t *testing.T, body string) (string, *Reloader) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "agents"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "profiles", "cc.yaml"), []byte("backend: claude-code\nstartup:\n  command: run\n  ready_pattern: ready\n  ready_timeout: 30s\ntranscript:\n  format: claude-code\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "agents", "a.yaml"), []byte("name: a\nprofile: cc\nuser: op\ntranscript:\n  path: /tmp/t\n"), 0o600))
	path := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(path, []byte(reloadBase+body), 0o600))
	cfg, _, err := CheckConfig(path)
	require.NoError(t, err)
	return path, &Reloader{nb: compiledBackends(), Path: path, Live: config.NewLive(cfg)}
}

func TestAReloadPutsTheNewConfigurationInEffect(t *testing.T) {
	path, r := reloadNode(t, "tags:\n  team: {}\n")
	before := r.Live.Current()

	got, err := r.Reload()
	require.NoError(t, err)
	assert.Empty(t, got.Applied, "an unchanged file changes nothing")
	assert.Same(t, before, r.Live.Current())

	require.NoError(t, os.WriteFile(path, []byte(reloadBase+"tags:\n  team: {}\n  ops: {}\nlevel: 3\n"), 0o600))
	got, err = r.Reload()
	require.NoError(t, err)
	assert.Equal(t, []string{"level", "tags"}, got.Applied)
	assert.Contains(t, r.Live.Orchestrator().Tags, "ops")
	assert.Equal(t, 3, r.Live.Orchestrator().Level)
	assert.NotContains(t, before.Orchestrator.Tags, "ops", "what was read before keeps the version it read")
}

func TestAReloadThatTouchesARestartOnlySettingChangesNothing(t *testing.T) {
	path, r := reloadNode(t, "tags:\n  team: {}\n")
	before := r.Live.Current()

	require.NoError(t, os.WriteFile(path, []byte(reloadBase+"tags:\n  team: {}\n  ops: {}\nlisten: 127.0.0.1:7999\nmessage_window: 9\n"), 0o600))
	_, err := r.Reload()
	require.ErrorIs(t, err, ErrRestartOnly)
	assert.ErrorContains(t, err, "listen, message_window", "the refusal names each restart-only setting")
	assert.Same(t, before, r.Live.Current(), "the reloadable tag is not taken either")
}

func TestAConfigurationThatDoesNotCheckIsNotReloaded(t *testing.T) {
	path, r := reloadNode(t, "")
	before := r.Live.Current()
	for name, body := range map[string]string{
		"does not parse":  "tags: [",
		"unknown setting": "no_such_setting: 1\n",
		"bad level":       "level: -1\n",
	} {
		require.NoError(t, os.WriteFile(path, []byte(reloadBase+body), 0o600))
		_, err := r.Reload()
		assert.ErrorContains(t, err, "not reloaded", name)
		assert.Same(t, before, r.Live.Current(), name)
	}

	require.NoError(t, os.WriteFile(path, []byte(reloadBase+"level: 2\n"), 0o600))
	r.Check = func(*config.Config) error { return errors.New("owner tag names nobody") }
	_, err := r.Reload()
	assert.ErrorContains(t, err, "owner tag names nobody", "the running node's own checks too")
	assert.Same(t, before, r.Live.Current())
}

func TestTheCheckRefusesATranscriptNoReaderReads(t *testing.T) {
	path, _ := reloadNode(t, "")
	dir := filepath.Dir(path)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "profiles", "odd.yaml"), []byte("backend: claude-code\nstartup:\n  command: run\n  ready_pattern: ready\n  ready_timeout: 30s\ntranscript:\n  format: nope\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "agents", "b.yaml"), []byte("name: b\nprofile: odd\nuser: op\ntranscript:\n  path: /tmp/t\n"), 0o600))
	_, _, err := CheckConfig(path)
	assert.ErrorContains(t, err, "unknown transcript format")
}

func TestAReloadRacedByAnotherKeepsNeither(t *testing.T) {
	path, r := reloadNode(t, "")
	other := &config.Config{}
	require.NoError(t, os.WriteFile(path, []byte(reloadBase+"level: 2\n"), 0o600))
	r.Check = func(*config.Config) error {
		r.Live.Replace(r.Live.Current(), other) // another put its version in meanwhile
		return nil
	}
	_, err := r.Reload()
	assert.ErrorContains(t, err, "changed while it was read")
	assert.Same(t, other, r.Live.Current())
}

func TestOnlyAReloadThatChangesSomethingIsApplied(t *testing.T) {
	path, r := reloadNode(t, "tags:\n  team: {}\n")
	var told []*config.Config
	r.Applied = func(next *config.Config) { told = append(told, next) }

	_, err := r.Reload()
	require.NoError(t, err)
	assert.Empty(t, told, "an unchanged file applies nothing")

	require.NoError(t, os.WriteFile(path, []byte(reloadBase+"tags:\n  team: {}\nlisten: 127.0.0.1:7999\n"), 0o600))
	_, err = r.Reload()
	require.Error(t, err)
	assert.Empty(t, told, "a refused reload applies nothing")

	require.NoError(t, os.WriteFile(path, []byte(reloadBase+"tags:\n  team: {}\n  ops: {}\n"), 0o600))
	_, err = r.Reload()
	require.NoError(t, err)
	require.Len(t, told, 1)
	assert.Same(t, r.Live.Current(), told[0], "it is told of the configuration now in effect")
}

// TestConfigCheckNotesASecretWithNoTags pins that config check says when a
// secret an agent could be given reaches no agent, as it lists no tags.
func TestConfigCheckNotesASecretWithNoTags(t *testing.T) {
	path, _ := reloadNode(t, "secrets:\n  - {name: bare, env: PAO_TEST_BARE}\n  - {name: kept, env: PAO_TEST_KEPT, tags: [team]}\n")
	_, notes, err := CheckConfig(path)
	require.NoError(t, err)
	assert.Contains(t, notes, `secret "bare" lists no tags, so no agent is given it: give it a tag the agents that need it carry`)
	for _, n := range notes {
		assert.NotContains(t, n, `"kept"`)
	}
}

// TestConfigCheckNotesAClaudeAgentWithNoWorkdir pins config check's note for
// an agent its backend cannot find the transcripts of: the fixture's agent a
// has a transcript path and no workdir.
func TestConfigCheckNotesAClaudeAgentWithNoWorkdir(t *testing.T) {
	path, _ := reloadNode(t, "")
	_, notes, err := CheckConfig(path)
	require.NoError(t, err)
	found := false
	for _, n := range notes {
		found = found || (strings.HasPrefix(n, `agent "a": it has no workdir`) && strings.Contains(n, "set workdir"))
	}
	assert.True(t, found, "%q", notes)
}

func TestProfileProposalsCheckTheCandidateBeforeWriting(t *testing.T) {
	path, r := reloadNode(t, "")
	store := config.NewStore(path, r.nb.Loader, r.Live)
	store.CheckCandidate = func(ld config.Loader, cfg *config.Config) error {
		candidate := r.nb
		candidate.Loader = ld
		_, _, err := candidate.checkLoaded(path, cfg)
		return err
	}
	dir := r.Live.Orchestrator().ProfilesDir
	existing := filepath.Join(dir, "cc.yaml")
	original, err := os.ReadFile(existing)
	require.NoError(t, err)
	_, err = store.Propose(config.EditProfile(config.Remove, "cc", ""))
	require.ErrorContains(t, err, "no template")
	_, err = store.Propose(config.EditProfile(config.Create, "cc", string(original)))
	require.ErrorContains(t, err, "already exists")
	_, err = store.Propose(config.EditProfile(config.Replace, "cc", "backend: invalid"))
	require.Error(t, err)
	after, err := os.ReadFile(existing)
	require.NoError(t, err)
	assert.Equal(t, original, after)

	text := goodProfileYAML("draft")
	target := filepath.Join(dir, "draft.yaml")
	_, err = store.Propose(config.EditProfile(config.Create, "../draft", text))
	require.ErrorContains(t, err, "invalid profile name")
	_, err = store.Propose(config.EditProfile(config.Create, "draft", strings.Replace(text, "{workdir}", "{invalid}", 1)))
	require.ErrorContains(t, err, "unknown placeholder")
	assert.NoFileExists(t, target)
	proposal, err := store.Propose(config.EditProfile(config.Create, "draft", text))
	require.NoError(t, err)
	assert.NoFileExists(t, target)
	_, err = store.Apply(proposal)
	require.NoError(t, err)
	_, _, err = CheckConfig(path)
	require.NoError(t, err)
	proposal, err = store.Propose(config.EditProfile(config.Remove, "draft", ""))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(target, []byte(text+"\n# newer\n"), 0600))
	_, err = store.Apply(proposal)
	require.ErrorIs(t, err, config.ErrMoved)
	assert.FileExists(t, target)
}
