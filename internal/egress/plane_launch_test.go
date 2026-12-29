package egress

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
)

// Keep this launch matrix across the plane move. Compare the entire spec so
// that adding a peer's directory or widening a read-only bind fails too.
func TestPlaneLaunch(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TMUX_TMPDIR", "/tmp")
	t.Setenv("XDG_RUNTIME_DIR", "/run/fixture")
	t.Setenv("SSH_AUTH_SOCK", "/run/fixture/ssh")
	t.Setenv("DOCKER_HOST", "unix:///run/fixture/docker")
	e, o := testPlane(t)
	uid := strconv.Itoa(os.Getuid())
	masks := []string{
		o.StateDir, o.Secrets[1].File, "/run/user/" + uid, "/tmp/tmux-" + uid,
		"/var/run/docker.sock", "/run/docker.sock", "/run/containerd/containerd.sock",
		"/run/fixture", "/run/fixture/ssh", "/run/fixture/docker",
		e.home, filepath.Join(root, "data"), filepath.Join(root, "docs"),
	}
	e.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	e.secrets = append(e.secrets, config.Secret{Name: "docs-key", Env: "Y", Tags: []string{"docs"}, Inject: &config.SecretInject{Hosts: []string{"docs.example"}, Env: "DOCS_KEY"}})
	homes := t.TempDir()
	e.harness = func(p core.Profile) (backend.HarnessHome, bool, error) {
		dir := filepath.Join(homes, p.Name)
		return backend.HarnessHome{Dir: dir, Env: []string{"STATE=" + dir}}, true, nil
	}
	for _, tc := range []struct {
		name       string
		mode       core.Mode
		tags       []string
		task, open bool
		folder     string
		writable   bool
		secret     string
	}{
		{name: "ask", mode: core.ModeAsk, tags: []string{"docs"}, folder: "docs", secret: "DOCS_KEY"},
		{name: "plan", mode: core.ModePlan},
		{name: "auto", mode: core.ModeAuto, tags: []string{"acme", "data-rw"}, folder: "data", writable: true, secret: "ACME_TOKEN"},
		{name: "skip", mode: core.ModeSkip, tags: []string{"acme"}, secret: "ACME_TOKEN"},
		{name: "task", mode: core.ModeAsk, task: true, tags: []string{"docs"}, folder: "docs", secret: "DOCS_KEY"},
		{name: "open", mode: core.ModeAsk, open: true, tags: []string{"acme"}, secret: "ACME_TOKEN"},
		{name: "refused", mode: core.ModeAsk, open: true, task: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := core.Profile{Name: tc.name, Workdir: t.TempDir(), Tags: tc.tags, Unconfined: tc.open}
			e.mode = func(string) core.Mode { return tc.mode }
			if tc.task {
				require.NoError(t, e.Register(p.Name))
			}
			t.Cleanup(func() {
				require.NoError(t, e.Stop(p.Name))
				assert.False(t, e.ConfinedNow(p.Name))
			})
			cmd, env, err := e.WrapStart(p, backend.Start{Command: "agent"})
			if tc.task && tc.open {
				require.ErrorContains(t, err, "never unconfined")
				assert.False(t, e.ConfinedNow(p.Name))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, !tc.open, e.ConfinedNow(p.Name))
			vars := envVars(env)
			for _, key := range []string{"ACME_TOKEN", "DOCS_KEY"} {
				assert.Equal(t, key == tc.secret, vars[key] != "", key)
			}
			assert.NotContains(t, cmd+strings.Join(env, "\n"), "the-real-value")
			home := filepath.Join(homes, p.Name)
			assert.Equal(t, home, vars["STATE"])
			if tc.open {
				assert.Equal(t, "agent", cmd)
				return
			}
			proxy := filepath.Join(o.StateDir, "egress", p.Name)
			want := confine.Spec{Home: e.home,
				Socket:   filepath.Join(proxy, "proxy.sock"),
				Mask:     masks,
				Keep:     []string{p.Workdir, filepath.Join(o.StateDir, "run-secrets", p.Name), filepath.Join(o.StateDir, InboxDir, p.Name), home},
				ReadOnly: []string{filepath.Join(o.StateDir, SocketsDir), proxy, e.self},
				Forwards: []confine.Forward{{Addr: "127.0.0.1:7433", Socket: e.mcpSock}},
				PidFile:  filepath.Join(proxy, nsPidFile),
			}
			if !tc.task {
				id := fmt.Sprintf("%x", sha256.Sum256([]byte("\x00"+p.Name)))
				for _, dir := range []string{".cache", "go"} {
					want.Places = append(want.Places, confine.Place{From: filepath.Join(o.StateDir, "agent-caches", id, dir), At: filepath.Join(e.home, dir), Write: true})
				}
			}
			if tc.folder != "" {
				for _, base := range []string{p.Workdir, e.home} {
					want.Places = append(want.Places, confine.Place{From: filepath.Join(root, tc.folder), At: filepath.Join(base, tc.folder), Write: tc.writable})
				}
			}
			assert.Equal(t, confine.PaneCommand(e.self, want, "agent"), cmd)
		})
	}
}
