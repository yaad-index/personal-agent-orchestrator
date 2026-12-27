package daemon

import (
	"context"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// TestAnAgentIsGivenNoneOfPaosOwnEnvironmentButWhatItNeedsToRun pins the
// agents' tmux server's environment: none of pao's own variables, whether pao
// starts the server or finds one left with them, but the path, home and
// locale a program needs.
func TestAnAgentIsGivenNoneOfPaosOwnEnvironmentButWhatItNeedsToRun(t *testing.T) {
	for name, leftBefore := range map[string]bool{"a server pao starts": false, "a server found running": true} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("PAO_TEST_LEAK", "from-pao")
			t.Setenv("LC_TIME", "C")
			n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
				if leftBefore {
					// A server an earlier pao left, started with the whole
					// environment, as one was before this change.
					require.NoError(t, exec.Command("tmux", "-L", cfg.Orchestrator.TmuxSocket, "new-session", "-d", "-s", "left", "sleep 60").Run())
				}
			}, func(o *Options) { o.ServerEnvKept = nil })
			_, err := n.client.Post(context.Background(), "human", "hello", "name", "a")
			require.NoError(t, err)
			for m := n.next(t); m.Sender != "a"; m = n.next(t) {
			}
			env := paneEnv(t, n, "a")
			assert.NotContains(t, env, "PAO_TEST_LEAK", "none of pao's own variables")
			assert.Contains(t, env, "\nPATH=")
			assert.Contains(t, env, "LC_TIME=C\n", "the locale it reads and prints text in")
			assert.Contains(t, env, "PAO_AGENT=a\n", "and what pao gives the session itself")
		})
	}
}

func TestServerEnvKeepsOnlyWhatItNames(t *testing.T) {
	got := serverEnv([]string{"PATH=/bin", "HOME=/h", "LC_ALL=C", "SSH_AUTH_SOCK=/s", "GH_TOKEN=x", "XDG_CONFIG_HOME=/c", "NOEQUALS"}, paneEnvKept)
	assert.Equal(t, []string{"PATH=/bin", "HOME=/h", "LC_ALL=C"}, got)
}

func TestTagEnvSessions(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": "", "b": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Tags = map[string]config.Bundle{
			"base":     {Env: map[string]string{"FOO": "bar", "ENDPOINT": "default"}},
			"override": {Env: map[string]string{"ENDPOINT": "$HOME literal=a"}},
		}
		for i, p := range cfg.Profiles {
			if p.Name == "a" {
				cfg.Profiles[i].Tags = append(p.Tags, "override", "base")
			}
		}
	})
	for _, name := range []string{"a", "b"} {
		_, err := n.client.Post(context.Background(), "human", "hello", "name", name)
		require.NoError(t, err)
		for m := n.next(t); m.Sender != name; m = n.next(t) {
		}
		env := paneEnv(t, n, name)
		if name == "a" {
			assert.Contains(t, env, "FOO=bar\n")
			assert.Contains(t, env, "ENDPOINT=$HOME literal=a\n")
		} else {
			assert.NotContains(t, env, "FOO=")
			assert.NotContains(t, env, "ENDPOINT=")
		}
	}
}
