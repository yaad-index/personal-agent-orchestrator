package claudecode

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// A subscription's login is taken at pao's proxy: filled for the model host,
// the agent holding a placeholder in the variable Claude Code reads a
// long-lived token from (ADR-0111).
func TestASubscriptionsLoginIsTheModelHostsToken(t *testing.T) {
	l := Adapter{}.Meters()[SubscriptionReader].Login
	require.NotNil(t, l)
	assert.Equal(t, "api.anthropic.com", l.Host)
	assert.Equal(t, "CLAUDE_CODE_OAUTH_TOKEN", l.Env)
	assert.Equal(t, 365, int(l.Lasts.Hours()/24))
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

// An agent given its login at the proxy may hold no other credential in its
// view: no interactive login, no saved API key, no key helper (ADR-0111
// points 2 and 5).
func TestAnAgentGivenItsLoginHoldsNoOtherCredential(t *testing.T) {
	clean := func(t *testing.T) (string, string) {
		home, wd := t.TempDir(), t.TempDir()
		writeFile(t, filepath.Join(home, ".claude.json"), `{"hasCompletedOnboarding":true,"primaryApiKey":null}`)
		writeFile(t, filepath.Join(home, ".claude", "settings.json"), `{"apiKeyHelper":""}`)
		return home, wd
	}
	home, wd := clean(t)
	assert.NoError(t, Adapter{}.CheckLogin(home, wd), "nothing else there: null and empty set nothing")
	assert.NoError(t, Adapter{}.CheckLogin(t.TempDir(), ""), "nor in a home with no files at all")

	for name, c := range map[string]struct {
		file, body, want string
		inWorkdir        bool
	}{
		"interactive login": {".claude/.credentials.json", `{}`, "holds an interactive login", false},
		"saved API key":     {".claude.json", `{"primaryApiKey":"x"}`, "holds a saved API key", false},
		"user key helper":   {".claude/settings.json", `{"apiKeyHelper":"get-key"}`, "sets apiKeyHelper", false},
		"project helper":    {".claude/settings.json", `{"apiKeyHelper":"get-key"}`, "sets apiKeyHelper", true},
		"local helper":      {".claude/settings.local.json", `{"apiKeyHelper":"get-key"}`, "sets apiKeyHelper", true},
		"not an object":     {".claude.json", `[1]`, "cannot be checked: it is not a JSON object", false},
	} {
		home, wd := clean(t)
		dir := home
		if c.inWorkdir {
			dir = wd
		}
		writeFile(t, filepath.Join(dir, c.file), c.body)
		assert.ErrorContains(t, Adapter{}.CheckLogin(home, wd), c.want, name)
	}

	home, _ = clean(t)
	require.NoError(t, os.Symlink("/nonexistent", filepath.Join(home, ".claude", ".credentials.json")))
	assert.ErrorContains(t, Adapter{}.CheckLogin(home, ""), "holds an interactive login", "a dangling link is still there to replace")
}

// Every variable that would outrank the injected login, or move the agent's
// calls off its host, is unset by the shell the pane runs, before anything
// the profile starts; only an agent given its login is scrubbed.
func TestAnAgentGivenItsLoginHasTheOutrankingVariablesUnset(t *testing.T) {
	run := func(login bool) string {
		p := core.Profile{Name: "a", Backend: Name, Workdir: "/srv/agents/a"}
		p.Startup.Command = `printf '%s|' "${ANTHROPIC_API_KEY-unset}" "${ANTHROPIC_AUTH_TOKEN-unset}" "${ANTHROPIC_BASE_URL-unset}" "${CLAUDE_CODE_USE_BEDROCK-unset}" "${CLAUDE_CODE_USE_VERTEX-unset}" "${CLAUDE_CODE_OAUTH_TOKEN-unset}"; true`
		l := launch
		l.Login = login
		s, err := Adapter{}.Command(p, l)
		require.NoError(t, err)
		cmd := exec.Command("sh", "-c", s.Command)
		cmd.Env = append(os.Environ(), "ANTHROPIC_API_KEY=k", "ANTHROPIC_AUTH_TOKEN=a", "ANTHROPIC_BASE_URL=https://elsewhere.test", "CLAUDE_CODE_USE_BEDROCK=1", "CLAUDE_CODE_USE_VERTEX=1", "CLAUDE_CODE_OAUTH_TOKEN=pao-placeholder-x")
		out, err := cmd.Output()
		require.NoError(t, err, s.Command)
		return strings.SplitN(string(out), "\x00", 2)[0]
	}
	assert.Equal(t, "unset|unset|unset|unset|unset|pao-placeholder-x|", run(true), "the placeholder stays")
	assert.Equal(t, "k|a|https://elsewhere.test|1|1|pao-placeholder-x|", run(false), "an agent not given its login is left as it is")
	assert.ElementsMatch(t, []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX"}, Adapter{}.LoginScrub())
}
