package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// trustingAgent writes a fake backend that first asks whether to trust its folder,
// as Claude Code does on a new working directory, and is ready only once
// answered. It writes the arguments it was started with, one per line, to a file
// named for the agent's working directory beside the script.
func trustingAgent(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "trust.sh")
	// As Claude Code does, it draws the question with the cursor on No, moves the
	// cursor to Yes on Down (redrawing in place), and takes Enter as the answer.
	require.NoError(t, os.WriteFile(path, []byte(`[ -z "$BASH_VERSION" ] && exec bash "$0" "$@"
printf '%s\n' "$@" > "$0.$(basename "$PWD").args"
printf 'Quick safety check: Is this a project you created or one you trust?\n ❯ No, exit\n   Yes, I trust this folder\n'
IFS= read -rsn3 down
printf '\033[2J\033[H'
printf 'Quick safety check: Is this a project you created or one you trust?\n   No, exit\n ❯ Yes, I trust this folder\n'
IFS= read -rs answer
printf '\033[2J\033[H'
echo 'READY>'
exec cat
`), 0o700))
	return path
}

func TestATrustQuestionIsAnsweredForAConfiguredAgentAndForATemporaryOneWithItsSettingsShutOut(t *testing.T) {
	script := trustingAgent(t)
	n := startNodeWith(t, map[string]string{"bee": "sh " + script}, func(dir, _ string, cfg *config.Config) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "cloned.yaml"), []byte(tempProfileYAML(script, "cloned", "READY>", "claude-code")), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
	}, func(o *Options) { o.PromptSettle = 30 * time.Millisecond })
	ctx := context.Background()

	require.NoError(t, n.client.AgentAction(ctx, "bee", "start"), "the operator's own agent: answered, and ready")
	_, err := n.client.Spawn(ctx, "cloned", "tmp-a", "")
	require.NoError(t, err, "a temporary agent: answered too, since its directory's settings are shut out")

	args := func(workdir string) []string {
		b, err := os.ReadFile(script + "." + workdir + ".args")
		require.NoError(t, err)
		return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	}
	tmp := args("tmp-a")
	i := slices.Index(tmp, "--setting-sources")
	require.GreaterOrEqual(t, i, 0, "%q", tmp)
	assert.Equal(t, "", tmp[i+1], "the temporary agent loads no setting source")
}
