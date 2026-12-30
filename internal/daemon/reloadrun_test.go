package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
)

// reloadingNode runs a node from a configuration file it loaded itself, so a
// reload of the same file reads what the node runs.
func reloadingNode(t *testing.T, fixed ...string) (*node, func(extra string)) {
	t.Helper()
	var path, base string
	n := startNodeWith(t, map[string]string{}, func(dir, _ string, cfg *testConfig) {
		path = filepath.Join(dir, "pao.yaml")
		base = "node: n1\nowner: alice\nstate_dir: " + cfg.Orchestrator.StateDir + "\ntmux_socket: " + cfg.Orchestrator.TmuxSocket +
			"\ntoken_env: PAO_TEST_RELOAD_TOKEN\nmanaged: none\nprofiles_dir: " + filepath.Join(dir, "profiles") + "\n" + strings.Join(fixed, "")
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(base), 0o600))
		loaded, _, err := config.LoadForStartup(path)
		require.NoError(t, err)
		cfg.Config = loaded
		// Keep the default chat level instead of seeding the owner at info.
		ids, err := identity.Open(filepath.Join(cfg.Orchestrator.StateDir, "identity.db"))
		require.NoError(t, err)
		require.NoError(t, ids.Close())
	}, func(o *Options) { o.ConfigPath = path })
	return n, func(extra string) { require.NoError(t, os.WriteFile(path, []byte(base+extra), 0o600)) }
}

func TestReloadAndSIGHUP(t *testing.T) {
	n, write := reloadingNode(t)
	ctx := context.Background()

	got, err := n.client.Reload(ctx)
	require.NoError(t, err)
	assert.Empty(t, got.Applied, "the file the node runs changes nothing")

	write("level: 3\ntags:\n  ops: {}\n")
	got, err = n.client.Reload(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"level", "tags"}, got.Applied)
	assert.Contains(t, filedKinds(t, n, "alice", ""), "config-reloaded info")
	require.NoError(t, n.client.SetChatLevel(ctx, "alice", "info"))

	write("level: 3\ntags:\n  ops: {}\nmessage_window: 9\n")
	_, err = n.client.Reload(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "message_window", "a restart-only setting is named and nothing is taken")

	write("level: 2\ntags:\n  ops: {}\n")
	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGHUP))
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m := <-n.events:
			assert.NotContains(t, m.Text, "level, tags changed", "the first reload belongs only in the operational folder")
			if strings.Contains(m.Text, "the configuration was reloaded: level changed") {
				return
			}
		case <-deadline:
			t.Fatal("the second reload did not reach chat at info")
		}
	}
}

func TestAReloadPutsTheTagsInEffectInTheBundlesPage(t *testing.T) {
	n, write := reloadingNode(t)
	ctx := context.Background()

	write("tags:\n  ops: {}\n")
	got, err := n.client.Reload(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"tags"}, got.Applied)
	bundles, err := n.client.Bundles(ctx)
	require.NoError(t, err)
	declared := false
	for _, b := range bundles {
		declared = declared || b.Name == "ops" && b.Declared
	}
	assert.True(t, declared, "the tag the reload declared is on the bundles page")
}

func TestAReloadThatChangesChannelsIsRefusedWhole(t *testing.T) {
	n, write := reloadingNode(t, "providers:\n  - name: chat\n    kind: bot\n    credential_env: PAO_TEST_RELOAD_NO_BOT\n    options:\n      endpoint: \"http://127.0.0.1:1/bot{token}/{method}\"\n      poll_timeout: 0\n")
	ctx := context.Background()
	before, err := n.client.Channels(ctx)
	require.NoError(t, err)

	write("level: 2\nchannels:\n  - id: 1\n    name: mine\n    provider: chat\n    owner: alice\n    target: private\n")
	_, err = n.client.Reload(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "channels")
	after, err := n.client.Channels(ctx)
	require.NoError(t, err)
	assert.Equal(t, before, after, "nothing of the refused reload is taken")

	write("level: 2\n")
	got, err := n.client.Reload(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"level"}, got.Applied, "the level alone, with no channel change, is taken")
}

func TestAReloadPutsTheSkillsSourceInEffectOnTheSkillsPage(t *testing.T) {
	n, write := reloadingNode(t)
	ctx := context.Background()
	dir := skillDir(t)

	write("skills: " + dir + "\n")
	got, err := n.client.Reload(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"skills"}, got.Applied)
	v, err := n.client.Skills(ctx)
	require.NoError(t, err)
	assert.Equal(t, dir, v.Node.Dir, "the skills page lists the source the reload set")
	write("skills: " + t.TempDir() + "\n")
	_, err = n.client.Reload(ctx)
	require.ErrorContains(t, err, "index.yaml")
	v, err = n.client.Skills(ctx)
	require.NoError(t, err)
	assert.Equal(t, dir, v.Node.Dir)
}

func TestReloadingTagsKeepsLaunchSettings(t *testing.T) {
	n, write := reloadingNode(t)
	rdir := n.cfg.Orchestrator.ProfilesDir
	require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(goodProfileYAML("fake")), 0o600))

	ctx := context.Background()

	write("tags:\n  temp: {}\n")
	got, err := n.client.Reload(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"tags"}, got.Applied)
	r, err := n.client.LaunchProfile(ctx, "fake")
	require.NoError(t, err)
	assert.Equal(t, "claude-code", r.Backend)
}

func TestNodeStartsWithMissingSkillButRefusesReload(t *testing.T) {
	n, _ := reloadingNode(t, "skills: "+skillDir(t, "indexed")+"\ntags:\n  books:\n    skills: [missing]\n")
	_, err := n.client.Reload(context.Background())
	require.ErrorContains(t, err, `tag "books" names unknown skill "missing"`)
}
