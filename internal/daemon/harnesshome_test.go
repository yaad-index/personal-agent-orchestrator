package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/claudecode"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// TestShowingTheUsersFilesLeavesNothingAtTheNextStart pins what is cleared
// from an agent's own home before it starts: a link to a user's file, and the
// empty file or folder a sandbox made to put one over, but nothing the agent
// wrote there itself.
func TestShowingTheUsersFilesLeavesNothingAtTheNextStart(t *testing.T) {
	dir := t.TempDir()
	at := func(n string) string { return filepath.Join(dir, n) }
	require.NoError(t, os.Symlink("/nowhere", at("link")))
	require.NoError(t, os.WriteFile(at("empty"), nil, 0o600))
	require.NoError(t, os.Mkdir(at("emptydir"), 0o700))
	require.NoError(t, os.WriteFile(at("own"), []byte("{}"), 0o600))
	require.NoError(t, os.MkdirAll(at("owndir/x"), 0o700))

	require.NoError(t, clearShown([]string{at("link"), at("empty"), at("emptydir"), at("own"), at("owndir"), at("missing")}))
	for _, gone := range []string{"link", "empty", "emptydir"} {
		_, err := os.Lstat(at(gone))
		assert.ErrorIs(t, err, os.ErrNotExist, gone)
	}
	assert.FileExists(t, at("own"), "what the agent wrote stays")
	assert.DirExists(t, at("owndir/x"))
}

func TestAnUnconfinedAgentIsShownTheUsersFilesByALink(t *testing.T) {
	dir, user := t.TempDir(), t.TempDir()
	from := filepath.Join(user, "settings.json")
	require.NoError(t, os.WriteFile(from, []byte("{}"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("mine"), 0o600))
	linkShown("a", []backend.Shown{{From: from, At: filepath.Join(dir, "settings.json")}, {From: from, At: filepath.Join(dir, "CLAUDE.md")}})
	target, err := os.Readlink(filepath.Join(dir, "settings.json"))
	require.NoError(t, err)
	assert.Equal(t, from, target)
	b, err := os.ReadFile(filepath.Join(dir, "CLAUDE.md"))
	require.NoError(t, err)
	assert.Equal(t, "mine", string(b), "a file of the agent's own there is left as it is")
}

// ownHomeAgent reports, from inside its pane, the backend home it was told to
// keep its state in and what of the user's it finds there.
const ownHomeAgent = `echo 'READY>'
while IFS= read -r line; do
  cfg=${CLAUDE_CONFIG_DIR:-none}
  shown=$(cat "$cfg/settings.json" 2>/dev/null || echo none)
  wrote=unchecked
  [ "$CHECK_WRITE" = 1 ] && { echo x >> "$cfg/settings.json" 2>/dev/null && wrote=yes || wrote=no; }
  touch "$cfg/mine" 2>/dev/null && mine=yes || mine=no
  [ -e "$HOME/.claude/settings.json" ] && [ -s "$HOME/.claude/settings.json" ] && user=visible || user=hidden
  printf '{"type":"assistant","uuid":"h","message":{"role":"assistant","content":[{"type":"text","text":"home cfg=%s shown=%s wrote=%s mine=%s user=%s"}]}}\n' "$cfg" "$shown" "$wrote" "$mine" "$user" >> "$TRANSCRIPT"
done
`

// TestAnAgentKeepsItsBackendStateInItsOwnHome pins the node's side of an
// agent's own backend home: its backend told to keep its state there and the
// user's settings its profile inherits shown there. Confined, they are only
// read, the rest of the home is its own to write, and the user's own Claude
// Code files are out of its sight; unconfined, they are shown by a link.
func TestAnAgentKeepsItsBackendStateInItsOwnHome(t *testing.T) {
	for _, confined := range []bool{true, false} {
		name := "unconfined"
		if confined {
			name = "confined"
		}
		t.Run(name, func(t *testing.T) {
			opt := func(*Options) {}
			if confined {
				var confines bool
				if opt, confines = confining(t); !confines {
					t.Skip("this node cannot confine")
				}
			}
			home := t.TempDir()
			t.Setenv("HOME", home)
			require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte("operator-settings"), 0o600))
			var workdir string
			n := startNodeWith(t, map[string]string{"a": ""}, func(dir, _ string, cfg *config.Config) {
				script := filepath.Join(dir, "ownhome.sh")
				require.NoError(t, os.WriteFile(script, []byte(ownHomeAgent), 0o700))
				p := &cfg.Profiles[0]
				p.Inherit = []string{"settings", "skills"}
				check := "0"
				if confined {
					check = "1"
				}
				p.Startup.Command = "env CHECK_WRITE=" + check + " TRANSCRIPT=" + p.Transcript.Path + " sh " + script
				workdir = p.Workdir
				// A link an earlier start left, to a file its profile no
				// longer inherits.
				own := claudecode.ConfigDir(home, core.Profile{Name: "a", Workdir: workdir})
				require.NoError(t, os.MkdirAll(own, 0o700))
				require.NoError(t, os.Symlink(filepath.Join(home, ".claude", "CLAUDE.md"), filepath.Join(own, "CLAUDE.md")))
			}, opt)
			_, err := n.client.Post(context.Background(), "human", "where", "name", "a")
			require.NoError(t, err)
			m := n.next(t)
			for ; !strings.Contains(m.Text, "home cfg="); m = n.next(t) {
			}
			got := map[string]string{}
			for _, f := range strings.Fields(strings.TrimPrefix(m.Text, "home ")) {
				k, v, _ := strings.Cut(f, "=")
				got[k] = v
			}
			own := claudecode.ConfigDir(home, core.Profile{Name: "a", Workdir: workdir})
			assert.Equal(t, own, got["cfg"], "its backend keeps its state in its own home")
			assert.Equal(t, "operator-settings", got["shown"], "the user's settings it inherits are there")
			assert.Equal(t, "yes", got["mine"], "the rest of its home is its own to write")
			assert.FileExists(t, filepath.Join(own, "mine"), "what it writes there is kept")
			_, err = os.Lstat(filepath.Join(own, "CLAUDE.md"))
			assert.ErrorIs(t, err, os.ErrNotExist, "what an earlier start showed is taken away")
			if confined {
				assert.Equal(t, "no", got["wrote"], "and only read")
				assert.Equal(t, "hidden", got["user"], "the user's own Claude Code files are out of its sight")
			} else {
				target, err := os.Readlink(filepath.Join(own, "settings.json"))
				require.NoError(t, err, "shown by a link")
				assert.Equal(t, filepath.Join(home, ".claude", "settings.json"), target)
			}
			b, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
			require.NoError(t, err)
			assert.Equal(t, "operator-settings", string(b))
		})
	}
}

// TestASessionKeepingItsBackendStateInTheUsersHomeIsNotTakenBack pins the
// upgrade to an agent's own backend home: a session started before it, whose
// backend keeps its state, and its transcript, in the user's home, is not
// taken back as if pao followed it, but left for the operator to restart.
func TestASessionKeepingItsBackendStateInTheUsersHomeIsNotTakenBack(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := t.Context()
	require.NoError(t, n.client.AgentAction(ctx, "a", "start"))
	pid := panePID(t, n, "a")
	n.stop(t)
	// The label a session had before the agent had a home of its own.
	before := sessionLabel(n.cfg.Profiles[0])
	require.NoError(t, exec.Command("tmux", "-L", n.sock, "set-environment", "-t", "=pao-a", "PAO_SESSION_LABEL", before).Run())

	n.runAt(t, strings.TrimPrefix(n.url, "http://"))
	assert.ErrorContains(t, n.client.AgentAction(ctx, "a", "start"), "session")
	assert.Equal(t, pid, panePID(t, n, "a"), "the old session is left running")
	require.NoError(t, n.client.AgentAction(ctx, "a", "restart"))
	assert.NotEqual(t, pid, panePID(t, n, "a"))
	out, err := exec.Command("tmux", "-L", n.sock, "show-environment", "-t", "=pao-a", "PAO_SESSION_LABEL").Output()
	require.NoError(t, err)
	assert.NotContains(t, string(out), before, "restarted in a home of its own")
}
