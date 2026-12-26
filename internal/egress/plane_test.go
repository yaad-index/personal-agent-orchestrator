package egress

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

func testPlane(t *testing.T) (*Plane, config.Orchestrator) {
	t.Helper()
	state := t.TempDir()
	o := config.Orchestrator{StateDir: state, Secrets: []config.Secret{
		{Name: "token", Env: "X", Tags: []string{"acme"}, Inject: &config.SecretInject{Hosts: []string{"api.acme.example"}, Env: "ACME_TOKEN"}},
		{Name: "file-key", File: filepath.Join(t.TempDir(), "key")},
	}}
	e := &Plane{
		drv: &proxy.Driver{Dir: filepath.Join(state, "egress"), Secrets: core.SecretResolverFunc(func(string) ([]byte, error) {
			return []byte("the-real-value"), nil
		}), SystemBundle: writeRoots(t)},
		self:       "/opt/pao/bin/pao",
		home:       t.TempDir(),
		mask:       nodeMasks(o),
		keep:       []string{filepath.Join(state, SocketsDir)},
		mcpSock:    filepath.Join(state, SocketsDir, "mcp.sock"),
		runSecrets: filepath.Join(state, "run-secrets"),
		inbox:      filepath.Join(state, InboxDir),
		pending:    map[string]bool{},
		confined:   map[string]bool{},
		pass:       func(p core.Profile) []string { return p.Egress.Pass },
		secrets:    o.Secrets,
	}
	e.SetListen("127.0.0.1:7433")
	return e, o
}

// writeRoots is a stand-in for the system's root bundle.
func writeRoots(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "roots.pem")
	require.NoError(t, os.WriteFile(p, []byte("# no roots\n"), 0o600))
	return p
}

// TestAnAgentSetUnconfinedRunsBehindAnOpenEgress pins ADR-0109 point 1 for an
// agent whose file sets unconfined: its command is as before, and its https
// goes through an open egress that gives it each secret's placeholder.
func TestAnAgentSetUnconfinedRunsBehindAnOpenEgress(t *testing.T) {
	e, o := testPlane(t)
	cmd, env, err := e.wrap(core.Profile{Name: "standing", Unconfined: true, Tags: []string{"acme"}}, "claude --x", []string{"A=1"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = e.Stop("standing") })
	assert.Equal(t, "claude --x", cmd, "not sandboxed")
	vars := envVars(env)
	assert.Equal(t, "1", vars["A"])
	assert.True(t, strings.HasPrefix(vars["HTTPS_PROXY"], "http://127.0.0.1:"), vars["HTTPS_PROXY"])
	assert.Empty(t, vars["HTTP_PROXY"], "its plain http goes out as before")
	require.NotEmpty(t, vars["ACME_TOKEN"], "the placeholder of the secret pao injects")
	assert.NotContains(t, strings.Join(env, "\n"), "the-real-value")
	marker, err := os.ReadFile(filepath.Join(o.StateDir, "egress", "standing", againMarker))
	require.NoError(t, err)
	assert.Equal(t, openMarker, string(marker), "served again, open, if pao restarts while it runs")
}

// TestASecretReachesOnlyAnAgentCarryingOneOfItsTags pins that pao gives an
// agent the placeholder of an injected secret only through a tag it carries:
// none to an agent without one, and none of a secret that lists no tags.
func TestASecretReachesOnlyAnAgentCarryingOneOfItsTags(t *testing.T) {
	e, _ := testPlane(t)
	e.secrets = append(e.secrets, config.Secret{Name: "untagged", Env: "Y", Inject: &config.SecretInject{Hosts: []string{"api.other.example"}, Env: "OTHER_TOKEN"}})
	for name, tags := range map[string][]string{"carrier": {"acme"}, "other": {"lab"}, "bare": nil} {
		p := core.Profile{Name: name, Workdir: t.TempDir(), Tags: tags}
		names, files := e.ShellAccess(p)
		_, env, err := e.wrap(p, "claude", nil)
		for _, kv := range env {
			key, _, _ := strings.Cut(kv, "=")
			require.Contains(t, names, key)
		}
		require.Len(t, names, len(env))
		if name == "carrier" {
			require.ElementsMatch(t, files, []string{envVars(env)["SSL_CERT_FILE"], envVars(env)["NODE_EXTRA_CA_CERTS"]})
		} else {
			require.Empty(t, files)
		}
		require.NoError(t, err, name)
		t.Cleanup(func() { _ = e.Stop(name) })
		vars := envVars(env)
		assert.Equal(t, name == "carrier", vars["ACME_TOKEN"] != "", "%s: the tagged secret only to its carrier", name)
		assert.Empty(t, vars["OTHER_TOKEN"], "%s: a secret with no tags to no agent", name)
	}
}

func envVars(env []string) map[string]string {
	vars := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		vars[k] = v
	}
	return vars
}

func TestATaskAgentRunsConfinedBehindItsOwnProxy(t *testing.T) {
	e, o := testPlane(t)
	require.NoError(t, e.Register("one-1"))
	t.Cleanup(func() { _ = e.Stop("one-1") })
	workdir := filepath.Join(o.StateDir, "temp", "one-1")
	cmd, env, err := e.wrap(core.Profile{Name: "one-1", Workdir: workdir, Tags: []string{"acme"}, Egress: core.EgressProfile{Pass: []string{"api.model.example"}}}, "claude --x", []string{"A=1"})
	require.NoError(t, err)

	assert.True(t, strings.HasPrefix(cmd, "exec '/opt/pao/bin/pao' egress-exec --socket "), cmd)
	assert.True(t, strings.HasSuffix(cmd, " -- sh -c 'claude --x'"), cmd)
	for _, want := range []string{
		"--mask '" + o.StateDir + "'",
		"--read-only '" + filepath.Join(o.StateDir, SocketsDir) + "'",
		"--keep '" + workdir + "'",
		"--read-only '" + filepath.Join(o.StateDir, "egress", "one-1") + "'",
		"--keep '" + filepath.Join(o.StateDir, "inbox", "one-1") + "'",
		"--forward '127.0.0.1:7433=" + filepath.Join(o.StateDir, SocketsDir, "mcp.sock") + "'",
	} {
		assert.Contains(t, cmd, want)
	}
	assert.NotContains(t, cmd, "--read-only '"+filepath.Join(o.StateDir, "egress")+"' ", "only the agent's own proxy, not every agent's")
	assert.NotContains(t, cmd, "--keep '"+filepath.Join(o.StateDir, SocketsDir), "pao's sockets are reached, never changed")
	assert.Contains(t, cmd, "--mask '"+e.home+"'", "pao's home is hidden from it, as from every sandboxed agent")
	assert.True(t, e.ConfinedNow("one-1"), "held sandboxed")
	assert.Equal(t, core.ModeAsk, e.ModeInEffect(func(string) core.Mode { return core.ModeAsk })("one-1"), "in the mode it has")
	assert.NotContains(t, cmd, "--keep '"+filepath.Join(o.StateDir, "inbox")+"' ", "only the agent's own inbox, not every agent's")
	assert.DirExists(t, filepath.Join(o.StateDir, "inbox", "one-1"), "made at launch, so there is something to keep")

	vars := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		vars[k] = v
	}
	assert.Equal(t, "1", vars["A"])
	assert.Equal(t, "http://"+proxy.BridgeAddr, vars["HTTPS_PROXY"])
	require.NotEmpty(t, vars["ACME_TOKEN"])
	assert.NotContains(t, strings.Join(env, "\n"), "the-real-value", "the agent is given a placeholder, never the value")

	require.NoError(t, e.Stop("one-1"))
	_, err = os.Stat(filepath.Join(o.StateDir, "egress", "one-1"))
	assert.True(t, errors.Is(err, os.ErrNotExist), "its proxy is gone when its session ends")
	_, _, err = e.wrap(core.Profile{Name: "one-1", Workdir: workdir, Unconfined: true}, "claude --x", nil)
	require.NoError(t, err, "a stopped agent is no longer registered: it is not a task-agent, which is never unconfined")
	require.NoError(t, e.Stop("one-1"))
}

func TestATaskAgentsPassHostsIncludeItsBackendsOwn(t *testing.T) {
	e, _ := testPlane(t)
	var asked []string
	e.pass = func(p core.Profile) []string {
		asked = append(asked, p.Name)
		return append([]string{"api.model.example"}, p.Egress.Pass...)
	}
	require.NoError(t, e.Register("one-1"))
	t.Cleanup(func() { _ = e.Stop("one-1") })
	_, _, err := e.wrap(core.Profile{Name: "one-1", Workdir: t.TempDir()}, "claude", nil)
	require.NoError(t, err)
	// A pass host a secret is put into calls to is intercepted instead: a
	// call to it with no placeholder goes on untouched.
	require.NoError(t, e.Register("one-2"))
	t.Cleanup(func() { _ = e.Stop("one-2") })
	_, _, err = e.wrap(core.Profile{Name: "one-2", Workdir: t.TempDir(), Egress: core.EgressProfile{Pass: []string{"api.acme.example"}}}, "claude", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"one-1", "one-2"}, asked)
}

func TestATaskAgentWaitsForTheMCPAddress(t *testing.T) {
	e, _ := testPlane(t)
	e.SetListen("")
	require.NoError(t, e.Register("one-1"))
	_, _, err := e.wrap(core.Profile{Name: "one-1"}, "claude", nil)
	assert.Error(t, err)
}

// TestWhereTheNodeCannotSandbox pins that such a node starts only an agent
// whose file sets unconfined, and no task-agent, which never is.
func TestWhereTheNodeCannotSandbox(t *testing.T) {
	e, _ := testPlane(t)
	e.why = errors.New("no user namespaces")

	err := e.Register("one-1")
	require.ErrorIs(t, err, errCannotSandbox, "a task-agent is not started")
	assert.ErrorContains(t, err, "no user namespaces", "and the reason says why the node cannot")
	_, _, err = e.wrap(core.Profile{Name: "careful", Workdir: t.TempDir()}, "claude", nil)
	require.ErrorIs(t, err, errCannotSandbox, "nor an agent whose file does not set unconfined")
	assert.False(t, e.ConfinedNow("careful"))

	cmd, env, err := e.wrap(core.Profile{Name: "standing", Workdir: t.TempDir(), Unconfined: true, Tags: []string{"acme"}}, "claude", nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = e.Stop("standing") })
	assert.Equal(t, "claude", cmd, "one that sets it runs as it is")
	assert.NotEmpty(t, envVars(env)["ACME_TOKEN"], "behind an open egress, its secrets still put in there (ADR-0109)")
}

// TestAnUnsandboxedNodeRunsEveryAgentOutsideTheSandbox pins the switch pao's
// own tests run with: every agent, a task-agent too, runs as it is, behind an
// open egress.
func TestAnUnsandboxedNodeRunsEveryAgentOutsideTheSandbox(t *testing.T) {
	for name, why := range map[string]error{"can sandbox": nil, "cannot": errors.New("no user namespaces")} {
		t.Run(name, func(t *testing.T) {
			e, o := testPlane(t)
			e.why, e.off = why, true
			err := e.Register("one-1")
			require.ErrorIs(t, err, ErrUnconfined, "a task-agent runs, declared unconfined")
			t.Cleanup(func() { _ = e.Stop("one-1") })
			cmd, env, err := e.wrap(core.Profile{Name: "one-1", Workdir: t.TempDir(), Tags: []string{"acme"}}, "claude", nil)
			require.NoError(t, err)
			assert.Equal(t, "claude", cmd)
			assert.NotEmpty(t, envVars(env)["ACME_TOKEN"])
			cmd, _, err = e.wrap(core.Profile{Name: "careful", Workdir: t.TempDir()}, "claude", nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = e.Stop("careful") })
			assert.Equal(t, "claude", cmd, "an agent whose file says nothing too")
			marker, err := os.ReadFile(filepath.Join(o.StateDir, "egress", "careful", againMarker))
			require.NoError(t, err)
			assert.Equal(t, openMarker, string(marker))
		})
	}
}

// TestATemporaryAgentIsNeverUnconfined pins that a temporary agent or a
// task-agent whose profile says unconfined is not started.
func TestATemporaryAgentIsNeverUnconfined(t *testing.T) {
	e, _ := testPlane(t)
	_, _, err := e.wrap(core.Profile{Name: "temp-1", Workdir: t.TempDir(), Provisioned: true, Unconfined: true}, "claude", nil)
	assert.ErrorContains(t, err, "never unconfined")
	require.NoError(t, e.Register("one-1"))
	t.Cleanup(func() { _ = e.Stop("one-1") })
	_, _, err = e.wrap(core.Profile{Name: "one-1", Workdir: t.TempDir(), Unconfined: true}, "claude", nil)
	assert.ErrorContains(t, err, "never unconfined")
}

func TestAnInjectRuleIsTheSecretsOwnConfiguration(t *testing.T) {
	_, o := testPlane(t)
	r := InjectRule(o, "token")
	require.NotNil(t, r)
	assert.Equal(t, core.InjectRule{Secret: "token", Hosts: []string{"api.acme.example"}, Env: "ACME_TOKEN"}, *r)
	assert.Nil(t, InjectRule(o, "file-key"), "a secret without inject is given as a file")
	assert.Nil(t, InjectRule(o, "nope"))
}

func TestTheNodesMasksHideItsStateAndTheHostsSockets(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "/tmp/agent.sock")
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/elsewhere")
	t.Setenv("DOCKER_HOST", "unix:///srv/docker.sock")
	t.Setenv("TMUX_TMPDIR", "/var/tmux")
	_, o := testPlane(t)
	m := nodeMasks(o)
	uid := strconv.Itoa(os.Getuid())
	for _, want := range []string{
		o.StateDir, o.Secrets[1].File,
		"/run/user/" + uid, "/run/user/elsewhere",
		"/var/tmux/tmux-" + uid,
		"/var/run/docker.sock", "/run/docker.sock", "/srv/docker.sock",
		"/tmp/agent.sock",
	} {
		assert.Contains(t, m, want)
	}
}

// autoPlane is testPlane with an agent in auto mode, a home of its own and a
// backend that keeps files in it.
func autoPlane(t *testing.T) (*Plane, config.Orchestrator) {
	t.Helper()
	e, o := testPlane(t)
	e.home = t.TempDir()
	e.kept = []string{".claude"}
	e.binds = func(core.Profile) (rw, ro []string) {
		return []string{filepath.Join(e.home, ".claude"), filepath.Join(e.home, ".claude.json")}, []string{filepath.Join(e.home, ".claude", "settings.json")}
	}
	e.mode = func(agent string) core.Mode {
		if strings.HasPrefix(agent, "auto") {
			return core.ModeAuto
		}
		if strings.HasPrefix(agent, "skip") {
			return core.ModeSkip
		}
		return core.ModeAsk
	}
	return e, o
}

func TestAnAutoAgentSeesNoneOfPaosHomeButWhatItNeeds(t *testing.T) {
	e, o := autoPlane(t)
	workdir := t.TempDir()
	cmd, env, err := e.wrap(core.Profile{Name: "auto-1", Workdir: workdir, Egress: core.EgressProfile{Pass: []string{"api.model.example"}}}, "claude --x", []string{"A=1"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = e.Stop("auto-1") })

	assert.True(t, strings.HasPrefix(cmd, "exec '/opt/pao/bin/pao' egress-exec --socket "), cmd)
	for _, want := range []string{
		"--mask '" + o.StateDir + "'",
		"--mask '" + e.home + "'",
		"--keep '" + workdir + "'",
		"--keep '" + filepath.Join(e.home, ".claude") + "'",
		"--keep '" + filepath.Join(e.home, ".claude.json") + "'",
		"--read-only '/opt/pao/bin/pao'",
		"--read-only '" + filepath.Join(e.home, ".claude", "settings.json") + "'",
		"--read-only '" + filepath.Join(workdir, ".claude") + "'",
		"--read-only '" + filepath.Join(o.StateDir, SocketsDir) + "'",
	} {
		assert.Contains(t, cmd, want)
	}
	assert.DirExists(t, filepath.Join(workdir, ".claude"), "made, so that none can be made with settings in it")
	assert.Contains(t, env, "HTTPS_PROXY=http://"+proxy.BridgeAddr, "its network is its proxy's")
	assert.Contains(t, env, "A=1")
	assert.True(t, e.ConfinedNow("auto-1"))
	assert.Equal(t, core.ModeAuto, e.ModeInEffect(e.mode)("auto-1"))
	assert.FileExists(t, filepath.Join(o.StateDir, "egress", "auto-1", againMarker), "served again if pao restarts")

	require.NoError(t, e.Stop("auto-1"))
	assert.False(t, e.ConfinedNow("auto-1"))
	assert.Equal(t, core.ModeAsk, e.ModeInEffect(e.mode)("auto-1"), "auto only while a confined session runs")
}

func TestASkipAgentIsConfinedAsAnAutoAgentIs(t *testing.T) {
	e, o := autoPlane(t)
	cmd, _, err := e.wrap(core.Profile{Name: "skip-1", Workdir: t.TempDir()}, "claude", nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = e.Stop("skip-1") })
	assert.Contains(t, cmd, "--mask '"+e.home+"'")
	assert.Contains(t, cmd, "--mask '"+o.StateDir+"'")
	assert.Equal(t, core.ModeSkip, e.ModeInEffect(e.mode)("skip-1"))
	require.NoError(t, e.Stop("skip-1"))
	assert.Equal(t, core.ModeAsk, e.ModeInEffect(e.mode)("skip-1"), "skip only while a confined session runs")

	e.why = errors.New("no user namespaces")
	cmd, _, err = e.wrap(core.Profile{Name: "skip-1", Workdir: t.TempDir(), Unconfined: true}, "claude", nil)
	require.NoError(t, err)
	assert.Equal(t, "claude", cmd)
	assert.Equal(t, core.ModeAsk, e.ModeInEffect(e.mode)("skip-1"), "unconfined, it is asked")
}

// TestAnAgentInAskModeIsSandboxedAsAnAutoAgentIs pins that the mode decides
// what an agent is asked, not what it sees: pao's home and state are hidden
// from it, and it is served again if pao restarts, but it is still asked.
func TestAnAgentInAskModeIsSandboxedAsAnAutoAgentIs(t *testing.T) {
	e, o := autoPlane(t)
	workdir := t.TempDir()
	cmd, _, err := e.wrap(core.Profile{Name: "careful", Workdir: workdir}, "claude", nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = e.Stop("careful") })
	assert.True(t, strings.HasPrefix(cmd, "exec '/opt/pao/bin/pao' egress-exec --socket "), cmd)
	for _, want := range []string{
		"--mask '" + e.home + "'",
		"--mask '" + o.StateDir + "'",
		"--keep '" + workdir + "'",
		"--keep '" + filepath.Join(e.home, ".claude") + "'",
		"--read-only '" + filepath.Join(workdir, ".claude") + "'",
	} {
		assert.Contains(t, cmd, want)
	}
	marker, err := os.ReadFile(filepath.Join(o.StateDir, "egress", "careful", againMarker))
	require.NoError(t, err)
	assert.Empty(t, marker, "served again if pao restarts, sandboxed")
	assert.Equal(t, core.ModeAsk, e.ModeInEffect(e.mode)("careful"), "still asked")
}

func TestAnAutoAgentWhoseWorkdirHoldsHomeIsRefused(t *testing.T) {
	e, _ := autoPlane(t)
	for _, wd := range []string{e.home, filepath.Dir(e.home), ""} {
		_, _, err := e.wrap(core.Profile{Name: "auto-1", Workdir: wd}, "claude", nil)
		require.Error(t, err, wd)
		assert.Contains(t, err.Error(), "sandbox", wd)
		assert.False(t, e.ConfinedNow("auto-1"))
	}
	_, _, err := e.wrap(core.Profile{Name: "careful"}, "claude", nil)
	assert.ErrorContains(t, err, "set workdir in its file", "an agent with no working directory is told what to set")
	inside := filepath.Join(e.home, "agents", "a")
	require.NoError(t, os.MkdirAll(inside, 0o700))
	cmd, _, err := e.wrap(core.Profile{Name: "auto-1", Workdir: inside}, "claude", nil)
	require.NoError(t, err, "a workdir inside home is bound back like any other")
	t.Cleanup(func() { _ = e.Stop("auto-1") })
	assert.Contains(t, cmd, "--keep '"+inside+"'")
}

func TestAnAgentInAutoModeSetUnconfinedRunsAsBeforeAndIsAsked(t *testing.T) {
	e, _ := autoPlane(t)
	e.why = errors.New("no user namespaces")
	cmd, env, err := e.wrap(core.Profile{Name: "auto-1", Workdir: t.TempDir(), Unconfined: true}, "claude", []string{"A=1"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = e.Stop("auto-1") })
	assert.Equal(t, "claude", cmd)
	assert.Equal(t, "1", envVars(env)["A"])
	assert.False(t, e.ConfinedNow("auto-1"))
	assert.Equal(t, core.ModeAsk, e.ModeInEffect(e.mode)("auto-1"))
	assert.Equal(t, core.ModePlan, e.ModeInEffect(func(string) core.Mode { return core.ModePlan })("auto-1"), "a narrower mode needs no confinement")
}

func TestAnAgentInAutoModeIsServedAgainAfterARestart(t *testing.T) {
	e, o := autoPlane(t)
	p := core.Profile{Name: "auto-1", Workdir: t.TempDir()}
	_, _, err := e.wrap(p, "claude", nil)
	require.NoError(t, err)
	require.NoError(t, e.Register("one-1"))
	_, _, err = e.wrap(core.Profile{Name: "one-1", Workdir: t.TempDir()}, "claude", nil)
	require.NoError(t, err)
	_, _, err = e.wrap(core.Profile{Name: "auto-2", Workdir: t.TempDir()}, "claude", nil)
	require.NoError(t, err)
	sock := filepath.Join(o.StateDir, "egress", "auto-1", "proxy.sock")

	// a restart: this run's proxies die with it, and the next run starts.
	// Closing removes a directory a dying process would leave, so it is made
	// again, and that is the one the agent's confinement still sees: taken
	// before it, the "same directory" check would hold only when the
	// filesystem gave the new one the old one's inode.
	for _, a := range []string{"auto-1", "one-1", "auto-2"} {
		require.NoError(t, e.drv.Close(a))
		require.NoError(t, os.MkdirAll(filepath.Join(o.StateDir, "egress", a), 0o700))
	}
	dirBefore, err := os.Stat(filepath.Dir(sock))
	require.NoError(t, err)
	kept := filepath.Join(filepath.Dir(sock), "kept")
	require.NoError(t, os.WriteFile(kept, nil, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(o.StateDir, "egress", "auto-1", againMarker), nil, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(o.StateDir, "egress", "auto-2", againMarker), nil, 0o600))
	next, _ := autoPlane(t)
	next.drv.Dir = e.drv.Dir
	require.NoError(t, next.Sweep())
	assert.NoDirExists(t, filepath.Join(o.StateDir, "egress", "one-1"), "a task-agent's is not served again")
	assert.DirExists(t, filepath.Join(o.StateDir, "egress", "auto-2"), "left until the agents still running are known")

	ok, err := next.Adopt(p)
	require.NoError(t, err)
	assert.True(t, ok)
	t.Cleanup(func() { _ = next.Stop("auto-1") })
	assert.True(t, next.ConfinedNow("auto-1"), "it runs in the confinement it was started in")
	dirAfter, err := os.Stat(filepath.Dir(sock))
	require.NoError(t, err)
	assert.True(t, os.SameFile(dirBefore, dirAfter), "the same directory, which the agent's confinement still sees")
	assert.FileExists(t, kept, "not one made anew: a new inode number cannot show that, since a filesystem reuses a freed one at once")
	fi, err := os.Stat(sock)
	require.NoError(t, err)
	assert.NotZero(t, fi.Mode()&os.ModeSocket, "its proxy is served there again")

	ok, err = next.Adopt(core.Profile{Name: "careful"})
	require.NoError(t, err)
	assert.False(t, ok, "an agent not started confined is not")
	require.NoError(t, next.Prune(func(a string) bool { return a == "auto-1" }))
	assert.NoDirExists(t, filepath.Join(o.StateDir, "egress", "auto-2"), "not taken back, so not served again")
	assert.DirExists(t, filepath.Join(o.StateDir, "egress", "auto-1"))
}

func TestASocketsFormerPlaceLinksToIt(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, SocketsDir, "gate.sock")
	require.NoError(t, os.MkdirAll(filepath.Dir(sock), 0o700))
	old := filepath.Join(dir, "gate.sock")
	require.NoError(t, LinkSocket(sock, old))
	require.NoError(t, LinkSocket(sock, old), "made again on the next start")
	got, err := os.Readlink(old)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(SocketsDir, "gate.sock"), got, "relative, so it holds wherever the state is")

	notMine := filepath.Join(dir, "mcp.sock")
	require.NoError(t, os.WriteFile(notMine, []byte("x"), 0o600))
	assert.Error(t, LinkSocket(sock, notMine))
	b, err := os.ReadFile(notMine)
	require.NoError(t, err)
	assert.Equal(t, "x", string(b), "anything else is left alone")
}

func TestTheProgramAnAutoAgentStartsIsBoundBackReadOnlyButNeverHome(t *testing.T) {
	home := t.TempDir()
	versions := filepath.Join(home, ".local", "share", "tool", "versions")
	bin := filepath.Join(home, ".local", "bin")
	for _, d := range []string{versions, bin} {
		require.NoError(t, os.MkdirAll(d, 0o700))
	}
	require.NoError(t, os.WriteFile(filepath.Join(versions, "1.2"), []byte("#!/bin/sh\n"), 0o700))
	require.NoError(t, os.Symlink(filepath.Join(versions, "1.2"), filepath.Join(bin, "tool")))
	require.NoError(t, os.WriteFile(filepath.Join(home, "loose"), []byte("#!/bin/sh\n"), 0o700))
	require.NoError(t, os.Symlink(filepath.Join(home, "loose"), filepath.Join(bin, "loose")))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	assert.Equal(t, []string{filepath.Join(bin, "tool"), versions},
		program(core.Profile{Startup: core.Startup{Command: "tool --x"}}, home), "the name it is found by, and where it really is")
	assert.Equal(t, []string{filepath.Join(bin, "loose"), filepath.Join(home, "loose")},
		program(core.Profile{Startup: core.Startup{Command: "loose"}}, home), "a program in home itself is bound alone, never home")
	assert.Empty(t, program(core.Profile{Startup: core.Startup{Command: "sh -c x"}}, home), "a program outside home needs nothing")
	assert.Empty(t, program(core.Profile{Startup: core.Startup{Command: "no-such-tool"}}, home))
	assert.Empty(t, program(core.Profile{}, home))
}

func TestAnAutoAgentsSSHDirectoryIsPutAtItsHomesSSH(t *testing.T) {
	e, _ := autoPlane(t)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	block, err := ssh.MarshalPrivateKey(priv, "")
	require.NoError(t, err)
	keyFile := filepath.Join(t.TempDir(), "agent-ssh")
	require.NoError(t, os.WriteFile(keyFile, pem.EncodeToMemory(block), 0o600))
	hostKey, err := ssh.NewPublicKey(priv.Public())
	require.NoError(t, err)
	node := config.Orchestrator{StateDir: t.TempDir(), Secrets: []config.Secret{{Name: "agent-ssh", File: keyFile}},
		SSH: &config.SSHKey{Key: "agent-ssh", KnownHosts: "h " + string(ssh.MarshalAuthorizedKey(hostKey))}, Tags: map[string]config.Bundle{"lab": {SSH: []string{"192.168.1.9"}}}}
	// The key is read as the daemon's own plane reads it.
	built := NewPlane(Options{Config: fixed(node), Self: e.self, SocketDir: t.TempDir()}).drv
	e.drv.Secrets, e.drv.SSHKey = built.Secrets, built.SSHKey
	e.ssh = SSHFor(fixed(node), e.self)

	cmd, _, err := e.wrap(core.Profile{Name: "auto-1", Workdir: t.TempDir(), Tags: []string{"lab"}}, "claude", nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = e.Stop("auto-1") })
	sshDir := filepath.Join(e.drv.Dir, "auto-1", "ssh")
	assert.Contains(t, cmd, "--place '"+sshDir+"="+filepath.Join(e.home, ".ssh")+"'")
	assert.FileExists(t, filepath.Join(sshDir, "config"))

	cmd, _, err = e.wrap(core.Profile{Name: "careful", Workdir: t.TempDir(), Tags: []string{"lab"}}, "claude", nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = e.Stop("careful") })
	assert.Contains(t, cmd, "--place '"+filepath.Join(e.drv.Dir, "careful", "ssh")+"="+filepath.Join(e.home, ".ssh")+"'", "an agent in ask mode is given the same, its own ssh hidden")

	require.NoError(t, e.Register("task-1"))
	cmd, _, err = e.wrap(core.Profile{Name: "task-1", Workdir: t.TempDir(), Tags: []string{"lab"}}, "claude", nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = e.Stop("task-1") })
	assert.Contains(t, cmd, "egress-exec", "a task-agent runs confined")
	assert.NotContains(t, cmd, "--place", "but is given no ssh")
	assert.NoDirExists(t, filepath.Join(e.drv.Dir, "task-1", "ssh"))
}

func TestTheNodesSSHKeyIsResolvedForAnAgentsSSHAndForNoRun(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "agent-ssh")
	require.NoError(t, os.WriteFile(keyFile, []byte("key"), 0o600))
	o := config.Orchestrator{StateDir: t.TempDir(), Secrets: []config.Secret{{Name: "agent-ssh", File: keyFile}, {Name: "api", Env: "X_API"}},
		SSH: &config.SSHKey{Key: "agent-ssh"}}
	drv := NewPlane(Options{Config: fixed(o), FromEnv: map[string]string{"api": "v"}, SocketDir: t.TempDir()}).drv

	v, err := drv.SSHKey.Resolve("agent-ssh")
	require.NoError(t, err)
	assert.Equal(t, "key", string(v))
	_, err = drv.Secrets.Resolve("agent-ssh")
	require.Error(t, err, "no inject rule is given the ssh key")
	_, err = drv.SSHKey.Resolve("api")
	require.Error(t, err, "the ssh key's resolver gives no other secret")
	v, err = drv.Secrets.Resolve("api")
	require.NoError(t, err)
	assert.Equal(t, "v", string(v))
}

// skillPlane is autoPlane with the hides and the unconfined refusal of the
// built-in backends, as the node wires them.
func skillPlane(t *testing.T) *Plane {
	t.Helper()
	e, _ := autoPlane(t)
	e.hides = func(p core.Profile) []string { return builtin.Table().HomeHides(p, e.home) }
	e.unconfined = builtin.Table().CheckUnconfined
	return e
}

// TestAConfinedAgentNotInheritingSkillsFindsTheUsersSkillsHidden pins ADR-0117
// point 2: a confined agent whose profile does not inherit skills has the
// user's skills and commands folders hidden, made first where there are none,
// and one that inherits skills has them as they are.
func TestAConfinedAgentNotInheritingSkillsFindsTheUsersSkillsHidden(t *testing.T) {
	e := skillPlane(t)
	skills, commands := filepath.Join(e.home, ".claude", "skills"), filepath.Join(e.home, ".claude", "commands")
	require.NoError(t, os.MkdirAll(skills, 0o700))
	hide := []string{"--hide '" + skills + "'", "--hide '" + commands + "'"}

	for _, inherit := range [][]string{nil, {"settings"}} {
		cmd, _, err := e.wrap(core.Profile{Name: "auto-1", Backend: "claude-code", Workdir: t.TempDir(), Inherit: inherit}, "claude", nil)
		require.NoError(t, err, inherit)
		for _, want := range hide {
			assert.Contains(t, cmd, want, inherit)
		}
		require.NoError(t, e.Stop("auto-1"))
	}
	assert.DirExists(t, commands, "made, so one made while the agent runs is hidden too")

	require.NoError(t, e.Register("one-1"))
	cmd, _, err := e.wrap(core.Profile{Name: "one-1", Backend: "claude-code", Workdir: t.TempDir()}, "claude", nil)
	require.NoError(t, err)
	require.NoError(t, e.Stop("one-1"))
	assert.Contains(t, cmd, hide[0], "a task-agent, confined without auto mode, too")

	cmd, _, err = e.wrap(core.Profile{Name: "auto-2", Backend: "claude-code", Workdir: t.TempDir(), Inherit: []string{"skills"}}, "claude", nil)
	require.NoError(t, err)
	require.NoError(t, e.Stop("auto-2"))
	assert.NotContains(t, cmd, "--hide", "inheriting skills, it has the user's")
}

// TestAnUnconfinedAgentInheritingSettingsButNotSkillsIsRefused pins ADR-0117
// point 3: with no namespace to hide the user's skills in and the user setting
// source read, nothing keeps them out, so the agent does not start, and the
// reason names the category.
func TestAnUnconfinedAgentInheritingSettingsButNotSkillsIsRefused(t *testing.T) {
	e := skillPlane(t)
	_, _, err := e.wrap(core.Profile{Name: "careful", Backend: "claude-code", Workdir: t.TempDir(), Unconfined: true, Inherit: []string{"settings"}}, "claude", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"careful" would run unconfined`)
	assert.Contains(t, err.Error(), "cannot shut out skills")

	e.off = true
	_, _, err = e.wrap(core.Profile{Name: "auto-1", Backend: "claude-code", Workdir: t.TempDir(), Inherit: []string{"settings"}}, "claude", nil)
	assert.ErrorContains(t, err, "cannot shut out skills", "on an unsandboxed node: refused as well")
	e.off = false

	for _, inherit := range [][]string{nil, {"settings", "skills"}, {"skills"}, {"mcp"}} {
		cmd, _, err := e.wrap(core.Profile{Name: "careful", Backend: "claude-code", Workdir: t.TempDir(), Unconfined: true, Inherit: inherit}, "claude", nil)
		require.NoError(t, err, inherit)
		assert.Equal(t, "claude", cmd, inherit)
		require.NoError(t, e.Stop("careful"))
	}
	for _, name := range []string{"auto-1", "careful"} {
		cmd, _, err := e.wrap(core.Profile{Name: name, Backend: "claude-code", Workdir: t.TempDir(), Inherit: []string{"settings"}}, "claude", nil)
		require.NoError(t, err, "sandboxed, whatever its mode, the hidden folders keep them out")
		require.NoError(t, e.Stop(name))
		assert.Contains(t, cmd, "--hide", name)
	}
}

func (e *Plane) wrap(p core.Profile, command string, env []string) (string, []string, error) {
	return e.WrapStart(p, backend.Start{Command: command, Env: env})
}

func TestDriverSettingsLifecycle(t *testing.T) {
	e, _ := autoPlane(t)
	e.kept = []string{".driver"}
	p := core.Profile{Name: "auto-local", Workdir: t.TempDir(), AssignedHome: true}
	project := &backend.ProjectSettings{Dir: ".driver", Command: "with-settings", ProvisionedMasks: []string{".extra"}, Files: map[string][]byte{"config": []byte("first"), "rules": []byte("policy")}}
	start := backend.Start{Command: "inline", Project: project}
	run := filepath.Join(e.drv.Dir, p.Name, "settings")
	at := filepath.Join(p.Workdir, project.Dir)
	cmd, _, err := e.WrapStart(p, start)
	require.NoError(t, err)
	require.Contains(t, cmd, "--place '"+run+"="+at+"'")
	require.Contains(t, cmd, "with-settings")
	require.NotContains(t, cmd, ".extra", "configured homes retain their own skill directories")
	require.NoDirExists(t, filepath.Join(p.Workdir, ".extra"))
	require.NotContains(t, cmd, "inline")
	for name, data := range project.Files {
		got, err := os.ReadFile(filepath.Join(run, name))
		require.NoError(t, err)
		require.Equal(t, data, got)
		require.NoFileExists(t, filepath.Join(at, name))
	}
	require.NoError(t, e.Stop(p.Name))
	require.NoDirExists(t, run)
	// A different template must see no generated file from the last run.
	cmd, _, err = e.WrapStart(p, backend.Start{Command: "other-driver"})
	require.NoError(t, err)
	require.NotContains(t, cmd, "--place ")
	require.NoDirExists(t, run)
	require.NoError(t, e.Stop(p.Name))
	// Leave any existing project configuration in place.
	require.NoError(t, os.WriteFile(filepath.Join(at, "config"), []byte("mine"), 0600))
	cmd, _, err = e.WrapStart(p, start)
	require.NoError(t, err)
	require.Contains(t, cmd, "inline")
	require.NotContains(t, cmd, "with-settings")
	require.NoDirExists(t, run)
	require.NoError(t, e.Stop(p.Name))
	got, err := os.ReadFile(filepath.Join(at, "config"))
	require.NoError(t, err)
	require.Equal(t, "mine", string(got))
}

func TestDriverSettingsRejectUnsafePaths(t *testing.T) {
	for _, tc := range []string{"link", "outside", "undeclared", "mount"} {
		t.Run(tc, func(t *testing.T) {
			e, _ := autoPlane(t)
			e.kept = []string{".driver"}
			p := core.Profile{Name: "auto-local", Workdir: t.TempDir(), AssignedHome: true}
			project := &backend.ProjectSettings{Dir: ".driver", Command: "with-settings", Files: map[string][]byte{"config": []byte("ok")}}
			target := t.TempDir()
			switch tc {
			case "link":
				require.NoError(t, os.Symlink(target, filepath.Join(p.Workdir, project.Dir)))
			case "outside":
				project.Files["../escape"] = []byte("bad")
			case "undeclared":
				project.Dir = "project"
			case "mount":
				e.mounts = NewTagMounts(fixed(config.Orchestrator{Tags: map[string]config.Bundle{"data": {Mounts: []config.TagMount{{Folder: target, Mode: config.MountReadWrite, At: ".driver/data"}}}}}))
				p.Tags = []string{"data"}
			}
			_, _, err := e.WrapStart(p, backend.Start{Command: "inline", Project: project})
			require.ErrorContains(t, err, "agent settings")
			require.NoDirExists(t, filepath.Join(e.drv.Dir, p.Name))
			entries, err := os.ReadDir(target)
			require.NoError(t, err)
			require.Empty(t, entries)
		})
	}
}

func TestProvisionedDriverSettings(t *testing.T) {
	paoBin, ok := egresstest.SandboxBinary(t)
	if !ok {
		t.Skip("requires user namespaces")
	}
	for _, name := range []string{"task", "auto-worker", "skip-worker"} {
		t.Run(name, func(t *testing.T) {
			e, o := autoPlane(t)
			e.kept = []string{".driver"}
			e.self = paoBin
			e.binds = nil
			prov := workdir.Provisioner{Root: filepath.Join(o.StateDir, "temp")}
			files := map[string][]byte{"AGENTS.md": []byte("instructions")}
			if name != "skip-worker" {
				files[".driver/config"] = []byte("repository")
				files[".driver/hooks"] = []byte("repository")
				files[".extra/skills/example"] = []byte("repository")
			}
			dir, err := prov.Provision(t.Context(), name, workdir.Source{Files: files})
			require.NoError(t, err)
			if name == "task" {
				require.NoError(t, e.Register(name))
			}
			t.Cleanup(func() { _ = e.Stop(name) })
			p := core.Profile{Name: name, Workdir: dir, Provisioned: true}
			start := backend.Start{Command: "exit 99", Project: &backend.ProjectSettings{
				Dir: ".driver", Files: map[string][]byte{"config": []byte("managed")}, ProvisionedMasks: []string{".extra"},
				Command: `set -eu
test "$(cat AGENTS.md)" = instructions
test "$(cat .driver/config)" = managed
test ! -e .driver/hooks
test ! -w .driver/config
test ! -w .driver
test -d .extra
test -z "$(ls -A .extra)"
test ! -w .extra
echo result > output`,
			}}
			command, env, err := e.WrapStart(p, start)
			require.NoError(t, err)
			cmd := exec.CommandContext(t.Context(), "sh", "-c", command)
			cmd.Dir = dir
			cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + e.home}, env...)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, string(out))
			require.NoError(t, e.Stop(name))
			require.NoDirExists(t, filepath.Join(e.drv.Dir, name, "settings"))
			require.FileExists(t, filepath.Join(dir, "output"))
			for file, data := range files {
				got, err := os.ReadFile(filepath.Join(dir, file))
				require.NoError(t, err)
				require.Equal(t, data, got)
			}
			if name == "skip-worker" {
				require.NoFileExists(t, filepath.Join(dir, ".driver", "config"))
			}
		})
	}
}

func TestProvisionedDriverSettingsRequireConfinement(t *testing.T) {
	e, _ := autoPlane(t)
	e.kept = []string{".driver"}
	start := backend.Start{Command: "inline", Project: &backend.ProjectSettings{Dir: ".driver", Command: "managed", Files: map[string][]byte{"config": []byte("ok")}}}
	p := core.Profile{Name: "worker", Workdir: t.TempDir(), Provisioned: true}
	e.off = true
	cmd, _, err := e.WrapStart(p, start)
	require.ErrorContains(t, err, "confined settings mount", "an unsandboxed node cannot run it")
	require.Empty(t, cmd)
	require.NoDirExists(t, filepath.Join(e.drv.Dir, p.Name))
	e.off = false
	e.why = errors.New("no user namespace")
	cmd, _, err = e.WrapStart(p, start)
	require.ErrorIs(t, err, errCannotSandbox, "nor a node that cannot sandbox")
	require.Empty(t, cmd)
	require.NoDirExists(t, filepath.Join(e.drv.Dir, p.Name))
	e.why = nil
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(p.Workdir, ".driver")))
	_, _, err = e.WrapStart(p, start)
	require.ErrorContains(t, err, "expected a settings directory")
	require.NoDirExists(t, filepath.Join(e.drv.Dir, p.Name))
}

func TestProvisionedMasks(t *testing.T) {
	for _, name := range []string{"link", "mount", "../escape", ".other/nested", "project", ".git", ".driver", "duplicate"} {
		t.Run(name, func(t *testing.T) {
			e, _ := autoPlane(t)
			e.kept = []string{".driver"}
			p := core.Profile{Name: "worker", Workdir: t.TempDir(), Provisioned: true}
			require.NoError(t, e.Register(p.Name))
			masks := []string{name}
			switch name {
			case "link":
				masks = []string{".extra"}
				require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(p.Workdir, ".extra")))
			case "mount":
				masks = []string{".extra"}
				e.mounts = NewTagMounts(fixed(config.Orchestrator{Tags: map[string]config.Bundle{"team": {Mounts: []config.TagMount{{Folder: t.TempDir(), Mode: config.MountReadWrite, At: ".extra/skills"}}}}}))
				p.Tags = []string{"team"}
			case "duplicate":
				masks = []string{".extra", ".extra"}
			}
			start := backend.Start{Project: &backend.ProjectSettings{Dir: ".driver", Command: "managed", Files: map[string][]byte{"config": []byte("ok")}, ProvisionedMasks: masks}}
			_, _, err := e.WrapStart(p, start)
			require.ErrorContains(t, err, "agent settings")
			require.NoDirExists(t, filepath.Join(e.drv.Dir, p.Name))
		})
	}
}

func TestLaunchProfilePolicyRequiresConfinedSettings(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		configured bool
	}{
		{"configured", "/etc/fixture/policy", true},
		{"escape", "/etc/fixture/../policy", false},
		{"nested", "/etc/fixture/nested/policy", false},
		{"relative", "etc/fixture/policy", false},
		{"other-root", "/tmp/fixture/policy", false},
		{"missing-file", "/etc/fixture/", false},
		{"empty", "/etc/fixture/policy", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _ := autoPlane(t)
			e.kept = []string{".driver"}
			p := core.Profile{Name: "worker", Workdir: t.TempDir(), Provisioned: !tc.configured}
			require.NoError(t, e.Register(p.Name))
			start := backend.Start{Command: "fallback", Project: &backend.ProjectSettings{
				Dir: ".driver", Command: "managed", Files: map[string][]byte{"config": []byte("ok")},
				Policy: &backend.SystemPolicy{Path: tc.path, Data: []byte("example")},
			}}
			if tc.name == "empty" {
				start.Project.Policy.Data = nil
			}
			cmd, _, err := e.WrapStart(p, start)
			require.ErrorContains(t, err, "system policy")
			require.Empty(t, cmd)
			require.NoDirExists(t, filepath.Join(e.drv.Dir, p.Name))
		})
	}
}

func TestLaunchProfilePolicyKeepsManualModeAndTagMounts(t *testing.T) {
	for _, mode := range []core.Mode{core.ModeAsk, core.ModePlan} {
		for _, kind := range []string{"manual", "task", "no-mounts"} {
			t.Run(string(mode)+"/"+kind, func(t *testing.T) {
				plane := func() *Plane {
					e, _ := autoPlane(t)
					e.mode = func(string) core.Mode { return mode }
					e.kept = []string{".driver"}
					e.binds = nil
					e.ssh = func(core.Profile) *core.SSHReach {
						if kind == "task" {
							t.Error("a task-agent requested ssh")
						}
						return nil
					}
					e.mounts = NewTagMounts(fixed(mountConfig()))
					return e
				}
				e := plane()
				p := core.Profile{Name: "worker", Workdir: t.TempDir(), Provisioned: true, Tags: []string{"docs"}}
				start := backend.Start{Command: "fallback", Project: &backend.ProjectSettings{
					Dir: ".driver", Command: "managed", Files: map[string][]byte{"config": []byte("ok")},
					Policy: &backend.SystemPolicy{Path: "/etc/fixture/policy", Data: []byte("example")},
				}}
				if kind == "no-mounts" {
					e.mounts = nil
				}
				e.why = errors.New("no user namespace")
				cmd, _, err := e.WrapStart(p, start)
				require.ErrorIs(t, err, errCannotSandbox)
				require.Empty(t, cmd)
				e.why = nil
				if kind == "task" {
					require.NoError(t, e.Register(p.Name))
				}
				cmd, _, err = e.WrapStart(p, start)
				require.NoError(t, err)
				require.Contains(t, cmd, "--mask '"+e.home+"'")
				require.Contains(t, cmd, "managed")
				require.Equal(t, mode, e.ModeInEffect(e.mode)(p.Name))
				dir := filepath.Join(e.drv.Dir, p.Name)
				require.Contains(t, cmd, "--pid-file '"+filepath.Join(dir, nsPidFile)+"'")
				if kind == "no-mounts" {
					require.NoError(t, e.Stop(p.Name))
					return
				}
				marker, err := os.ReadFile(filepath.Join(dir, againMarker))
				require.NoError(t, err)
				held, err := os.ReadFile(filepath.Join(dir, heldFile))
				require.NoError(t, err)
				require.NoError(t, e.Stop(p.Name))
				// Simulate the recorded proxy state surviving a daemon restart.
				next := plane()
				dir = filepath.Join(next.drv.Dir, p.Name)
				require.NoError(t, os.MkdirAll(dir, 0700))
				require.NoError(t, os.WriteFile(filepath.Join(dir, againMarker), marker, 0600))
				require.NoError(t, os.WriteFile(filepath.Join(dir, heldFile), held, 0600))
				p.Tags = append(p.Tags, "data-ro")
				ok, err := next.Adopt(p)
				require.NoError(t, err)
				require.True(t, ok)
				t.Cleanup(func() { require.NoError(t, next.Stop(p.Name)) })
				require.Equal(t, mode, next.ModeInEffect(next.mode)(p.Name))
				ms, _, known := next.HeldMounts(p.Name)
				require.True(t, known)
				require.Equal(t, next.mounts.Of([]string{"docs"}), ms)
			})
		}
	}
}

func fixed(o config.Orchestrator) func() config.Orchestrator {
	return func() config.Orchestrator { return o }
}

func TestPrivateHome(t *testing.T) {
	bin, ok := egresstest.SandboxBinary(t)
	if !ok {
		t.Skip("requires user namespaces")
	}
	e, o := testPlane(t)
	e.self = bin
	require.NoError(t, os.WriteFile(filepath.Join(e.home, "host-only"), []byte("private"), 0600))
	work := filepath.Join(e.home, "projects", "repo")
	require.NoError(t, os.MkdirAll(work, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(work, "main.go"), []byte("package main\nfunc main(){}\n"), 0600))
	user := "alice"
	run := func(name string, temporary bool, body string) {
		t.Helper()
		p := core.Profile{Name: name, User: user, Workdir: work, Provisioned: temporary}
		command, env, err := e.wrap(p, `set -eu
test ! -e "$HOME/host-only"
test ! -e "$HOME/.profile"
test -e main.go
echo fresh > "$HOME/.profile"
dd if=/dev/zero of="$HOME/large" bs=65536 count=1 2>/dev/null
`+body, nil)
		require.NoError(t, err)
		cmd := exec.CommandContext(t.Context(), "sh", "-c", command)
		cmd.Dir = work
		cmd.Env = append(env, "HOME="+e.home, "PATH="+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		require.NoError(t, e.Stop(name))
		require.NoDirExists(t, filepath.Join(o.StateDir, "egress", name))
		require.NoFileExists(t, filepath.Join(e.home, "large"))
	}
	const build = `go build -o example main.go
test -d "$HOME/.cache/go-build"
mkdir -p "$(go env GOMODCACHE)"
echo own > "$HOME/go/pkg/mod/marker"
echo own > "$HOME/.cache/marker"`
	const fresh = `test ! -e "$HOME/.cache/marker"
test ! -e "$HOME/go/pkg/mod/marker"`
	run("first", false, build)
	run("second", false, fresh)
	user = "bob"
	run("first", false, fresh)
	user = "alice"
	run("first", true, fresh+"\n"+build+"\n"+`chmod 0555 "$HOME/go/pkg/mod"`)
	run("first", true, fresh)
	run("first", false, `test -f "$HOME/.cache/marker"
test -f "$HOME/go/pkg/mod/marker"`)
}

func TestPrivateHomeRespectsNestedPaths(t *testing.T) {
	e, _ := testPlane(t)
	e.self = filepath.Join(e.home, ".cache", "bin", "pao")
	p := core.Profile{Name: "nested", User: "alice", Workdir: filepath.Join(e.home, "go", "src", "app")}
	cmd, _, err := e.wrap(p, "true", nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, e.Stop(p.Name)) })
	require.NotContains(t, cmd, "agent-caches")
}

func TestConfiguredPolicyWithoutProjectSettings(t *testing.T) {
	e, _ := autoPlane(t)
	p := core.Profile{Name: "careful", Workdir: t.TempDir()}
	start := backend.Start{Command: "interactive", Policy: &backend.SystemPolicy{Path: "/etc/fixture/requirements.toml", Data: []byte("managed")}}
	p.Unconfined = true
	_, _, err := e.WrapStart(p, start)
	require.Error(t, err)
	p.Unconfined = false
	cmd, _, err := e.WrapStart(p, start)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, e.Stop(p.Name)) })
	dir := filepath.Join(e.drv.Dir, p.Name)
	require.Contains(t, cmd, filepath.Join(dir, nsPidFile))
	require.Contains(t, cmd, "/etc/fixture")
	got, err := os.ReadFile(filepath.Join(dir, "policy", "requirements.toml"))
	require.NoError(t, err)
	require.Equal(t, start.Policy.Data, got)
}
