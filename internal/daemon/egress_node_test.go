package daemon

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

const injectedValue = "sk-TEST-INJECTED-VALUE-7731"

// injectNode starts a node with one recipe, a task-agent from which takes
// tasks tagged team and solo, and a secret configured for injection. The
// configured agent carries team but not solo, so a task tagged solo runs on
// a one-off.
func injectNode(t *testing.T, recipe string, optFns ...func(*Options)) *node {
	t.Helper()
	t.Setenv("PAO_TEST_INJECT_SECRET", injectedValue)
	no := false
	return startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *config.Config) {
		rdir := filepath.Join(dir, "recipes")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		body := strings.Replace(recipe, "  backend: claude-code\n", "  backend: claude-code\n  account: local\n", 1)
		body = strings.Replace(body, "tags: [temp]\n", "tags: [temp, team, solo]\n", 1)
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.RecipesDir = rdir
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Orchestrator.Secrets = []config.Secret{{Name: "acme", Env: "PAO_TEST_INJECT_SECRET", Tags: []string{"team"},
			Inject: &config.SecretInject{Hosts: []string{"api.acme.example"}, Env: "ACME_TOKEN"}}}
		for i := range cfg.Profiles {
			cfg.Profiles[i].Account = "local"
		}
	}, append([]func(*Options){func(o *Options) { o.DispatchEvery = 50 * time.Millisecond }}, optFns...)...)
}

// TestATaskWithASecretToInjectRunsAndIsNeverWrittenOut pins ADR-0109
// point 1: confinement is no condition. The agent runs behind an open egress
// that puts the secret in, and the value is never written out as a file.
func TestATaskWithASecretToInjectRunsAndIsNeverWrittenOut(t *testing.T) {
	n := injectNode(t, goodRecipe("fake"))
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Title: "x", Description: "y", Done: "z", Tags: []string{"team"}, Attachments: task.Attachments{Secret: "acme"}})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		got, err := n.client.Task(ctx, created.ID)
		return err == nil && got.Assignee != ""
	}, 15*time.Second, 50*time.Millisecond)
	// Each running agent has a directory there for file-held secrets; an
	// injected secret is in none of them.
	var written []string
	_ = filepath.WalkDir(filepath.Join(n.stateDir, "run-secrets"), func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			written = append(written, p)
		}
		return nil
	})
	assert.Empty(t, written, "an injected secret is never written out as a file")
}

// confinedAgent checks, from inside its pane, what a confined task-agent can
// and cannot reach, and reports it as its first transcript line.
const confinedAgent = `mcp=$(curl -s -o /dev/null -w '%{http_code}' -m 3 -X POST "$PAO_MCP_URL")
[ -S "$PAO_GATE_SOCKET" ] && gate=yes || gate=no
state_dir=$(dirname "$(dirname "$PAO_GATE_SOCKET")")
[ -d "$state_dir/sock" ] && sockdir=yes || sockdir=no
[ -e "$state_dir/grants.json" ] && state=visible || state=hidden
case "$ACME_TOKEN" in pao-placeholder-*) ph=yes ;; *) ph=no ;; esac
curl -s --noproxy '*' -o /dev/null -m 3 https://1.1.1.1 && direct=open || direct=closed
proxy=$(curl --noproxy "" -s -o /dev/null -w '%{http_connect}' -m 3 https://127.0.0.1)
[ -f README.md ] && readme=yes || readme=no
inbox="$state_dir/inbox/$PAO_AGENT"
[ -d "$inbox" ] && own=yes || own=no
[ -e "$state_dir/inbox/other/note.txt" ] && other=visible || other=hidden
rm -f "$PAO_GATE_SOCKET" 2>/dev/null; [ -S "$PAO_GATE_SOCKET" ] && keepsock=yes || keepsock=no
echo 'READY>'
printf '{"type":"assistant","uuid":"c","message":{"role":"assistant","content":[{"type":"text","text":"checks mcp=%s gate=%s state=%s ph=%s direct=%s proxy=%s readme=%s uid=%s inbox=%s other=%s sockdir=%s keepsock=%s"}]}}\n' "$mcp" "$gate" "$state" "$ph" "$direct" "$proxy" "$readme" "$(id -u)" "$own" "$other" "$sockdir" "$keepsock" >> "$TRANSCRIPT"
late=no
for i in $(seq 1 100); do [ -f "$inbox/late.txt" ] && { late=$(cat "$inbox/late.txt"); break; }; sleep 0.1; done
printf '{"type":"assistant","uuid":"d","message":{"role":"assistant","content":[{"type":"text","text":"late %s"}]}}\n' "$late" >> "$TRANSCRIPT"
while IFS= read -r line; do :; done
`

func TestATaskAgentRunsConfinedBehindTheEgressPlane(t *testing.T) {
	if why := kernelForbidsUserNamespaces(); why != "" {
		t.Skipf("unprivileged user namespaces are off here: %s", why)
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl not installed")
	}
	bin := filepath.Join(t.TempDir(), "pao")
	build := exec.Command("go", "build", "-o", bin, "github.com/yaad-index/personal-agent-orchestrator/cmd/pao")
	build.Stderr = os.Stderr
	require.NoError(t, build.Run())

	dir := t.TempDir()
	script := filepath.Join(dir, "confined.sh")
	require.NoError(t, os.WriteFile(script, []byte(confinedAgent), 0o700))
	recipe := strings.Replace(goodRecipe("fake"), "sh @@SCRIPT@@", "sh "+script, 1)
	n := injectNode(t, recipe, func(o *Options) { o.Self = bin })
	require.FileExists(t, filepath.Join(n.stateDir, grantsFile), "the file the agent must not see is there to hide")
	other := filepath.Join(n.stateDir, "inbox", "other")
	require.NoError(t, os.MkdirAll(other, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(other, "note.txt"), []byte("not yours"), 0o600))
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Title: "x", Description: "y", Done: "z", Tags: []string{"team", "solo"}, Attachments: task.Attachments{Secret: "acme"}})
	require.NoError(t, err)
	var got local.TaskJSON
	require.Eventually(t, func() bool {
		got, err = n.client.Task(ctx, created.ID)
		return err == nil && got.Assignee != ""
	}, 20*time.Second, 50*time.Millisecond)
	one := got.Assignee

	m := n.next(t)
	for ; m.Sender != one || !strings.Contains(m.Text, "checks "); m = n.next(t) {
	}
	fields := map[string]string{}
	for _, f := range strings.Fields(strings.TrimPrefix(m.Text, "checks ")) {
		k, v, _ := strings.Cut(f, "=")
		fields[k] = v
	}
	// An unauthenticated call is answered by pao's MCP itself: neither no
	// answer (000) nor the proxy's refusal (403).
	assert.Equal(t, "401", fields["mcp"], "pao's MCP answers through the forward")
	assert.Equal(t, "yes", fields["gate"], "the gate socket is kept")
	assert.Equal(t, "hidden", fields["state"], "pao's state is masked")
	assert.Equal(t, "yes", fields["ph"], "the agent holds a placeholder")
	assert.Equal(t, "closed", fields["direct"], "nothing leaves but through the proxy")
	assert.Equal(t, "403", fields["proxy"], "the bridge reaches this run's own proxy, which refuses loopback")
	assert.Equal(t, "yes", fields["readme"], "its own workdir is kept")
	assert.Equal(t, strconv.Itoa(os.Getuid()), fields["uid"], "it runs as the node user")
	assert.Equal(t, "yes", fields["inbox"], "its own inbox is kept (ADR-0080)")
	assert.Equal(t, "hidden", fields["other"], "another agent's inbox is not")
	assert.Equal(t, "yes", fields["sockdir"], "the state checked is pao's own, where its sockets are")
	assert.Equal(t, "yes", fields["keepsock"], "pao's sockets are reached, never removed")
	// Media its user sends while it runs is written by pao into that inbox,
	// from outside, and the agent sees it.
	require.NoError(t, os.WriteFile(filepath.Join(n.stateDir, "inbox", one, "late.txt"), []byte("seen"), 0o600))
	for m = n.next(t); m.Sender != one || !strings.HasPrefix(m.Text, "late "); m = n.next(t) {
	}
	assert.Equal(t, "late seen", m.Text, "a file pao keeps after its launch is in its sight")
	assert.NotContains(t, paneEnv(t, n, one), injectedValue, "never the value")
	assert.DirExists(t, filepath.Join(n.stateDir, "egress", one))

	_, err = n.client.CancelTask(ctx, created.ID, "")
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		got, err = n.client.Task(ctx, created.ID)
		return err == nil && got.Removed
	}, 15*time.Second, 50*time.Millisecond)
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(n.stateDir, "egress", one))
		return os.IsNotExist(err)
	}, 5*time.Second, 50*time.Millisecond, "its proxy is closed with it")
}

func kernelForbidsUserNamespaces() string {
	for file, bad := range map[string]string{
		"/proc/sys/kernel/apparmor_restrict_unprivileged_userns": "1",
		"/proc/sys/kernel/unprivileged_userns_clone":             "0",
		"/proc/sys/user/max_user_namespaces":                     "0",
	} {
		if b, err := os.ReadFile(file); err == nil && strings.TrimSpace(string(b)) == bad {
			return fmt.Sprintf("%s is %s", file, bad)
		}
	}
	return ""
}

var (
	paoBinOnce sync.Once
	paoBin     string
	paoBinErr  error
)

// confining is the option that lets a test node confine, with a pao binary
// built once for the package, and whether it does: where the kernel's own
// settings rule out unprivileged user namespaces it gives none, and an agent
// in auto mode there runs unconfined and is asked (ADR-0097 point 4).
func confining(t *testing.T) (func(*Options), bool) {
	t.Helper()
	if kernelForbidsUserNamespaces() != "" {
		return func(*Options) {}, false
	}
	paoBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "pao-bin")
		if err != nil {
			paoBinErr = err
			return
		}
		paoBin = filepath.Join(dir, "pao")
		build := exec.Command("go", "build", "-o", paoBin, "github.com/yaad-index/personal-agent-orchestrator/cmd/pao")
		build.Stderr = os.Stderr
		paoBinErr = build.Run()
	})
	require.NoError(t, paoBinErr)
	return func(o *Options) { o.Self = paoBin }, true
}

// autoAgent reports, for each line it reads, what a confined agent in auto
// mode can reach from inside its pane: the gate, its proxy, what of pao's home
// it sees, and whether its workdir's backend settings can be written.
const autoAgent = `echo 'READY>'
n=0
while IFS= read -r line; do
  n=$((n+1))
  gate=$(curl -s -o /dev/null -w '%{http_code}' -m 3 --unix-socket "$PAO_GATE_SOCKET" -X POST http://gate/)
  proxy=$(curl -s -o /dev/null -w '%{http_connect}' -m 3 https://192.168.10.1)
  home=$(ls -A "$HOME" | tr '\n' ,)
  touch .claude/settings.local.json 2>/dev/null && settings=written || settings=refused
  printf '{"type":"assistant","uuid":"a%s","message":{"role":"assistant","content":[{"type":"text","text":"%s gate=%s proxy=%s home=%s settings=%s"}]}}\n' "$n" "$line" "$gate" "$proxy" "$home" "$settings" >> "$TRANSCRIPT"
done
`

func TestAConfinedAutoAgentKeepsItsWayOutOverARestart(t *testing.T) {
	confine, confines := confining(t)
	if !confines {
		t.Skip("this node cannot confine")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl not installed")
	}
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, _ string, cfg *config.Config) {
		cfg.Orchestrator.EgressLAN = []netip.Prefix{netip.MustParsePrefix("192.168.10.0/24")}
		script := filepath.Join(dir, "auto.sh")
		require.NoError(t, os.WriteFile(script, []byte(autoAgent), 0o700))
		for i := range cfg.Profiles {
			cfg.Profiles[i].Mode = core.ModeAuto
			cfg.Profiles[i].Startup.Command = "env TRANSCRIPT=" + cfg.Profiles[i].Transcript.Path + " sh " + script
		}
	}, confine)
	checks := func(word string) map[string]string {
		t.Helper()
		_, err := n.client.Post(context.Background(), "human", word, "name", "a")
		require.NoError(t, err)
		m := n.next(t)
		for ; !strings.Contains(m.Text, word+" gate="); m = n.next(t) {
		}
		fields := map[string]string{}
		for _, f := range strings.Fields(m.Text)[2:] {
			k, v, _ := strings.Cut(f, "=")
			fields[k] = v
		}
		return fields
	}
	for _, when := range []string{"before", "after"} {
		if when == "after" {
			n.restart(t)
		}
		got := checks(when)
		assert.NotEqual(t, "000", got["gate"], "%s a restart, the gate is reached", when)
		assert.Equal(t, "403", got["proxy"], "%s a restart, its own proxy is reached and refuses an explicitly blocked subnet", when)
		assert.Equal(t, "refused", got["settings"], "%s a restart, its backend's settings cannot be written", when)
		for _, seen := range strings.Split(strings.TrimSuffix(got["home"], ","), ",") {
			assert.Contains(t, []string{"", ".claude", ".claude.json"}, seen, "%s a restart, of %s it sees only what its backend needs", when, home)
		}
		a, ok := nodeAgent(t, n, "a")
		require.True(t, ok)
		assert.False(t, a.ModeUnconfined, when)
	}
}

// TestARunningAgentThatGainsASecretsTagWaitsForItsPlaceholder pins that the
// node tells dispatch which placeholders an agent's process holds: a task
// whose secret is put into calls is not given to a running agent that came to
// carry the secret's tag after it started, as its process has no placeholder.
func TestARunningAgentThatGainsASecretsTagWaitsForItsPlaceholder(t *testing.T) {
	t.Setenv("PAO_TEST_INJECT_SECRET", injectedValue)
	no := false
	var wd string
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, _ string, cfg *config.Config) {
		wd = filepath.Join(dir, "b-wd")
		require.NoError(t, os.MkdirAll(wd, 0o755))
		script := filepath.Join(dir, "listens.sh")
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\necho \"READY>\"\nwhile IFS= read -r line; do :; done\n"), 0o700))
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Orchestrator.ProfilesDir = filepath.Join(dir, "profiles")
		cfg.Orchestrator.AgentsDir = filepath.Join(dir, "agents")
		require.NoError(t, os.MkdirAll(cfg.Orchestrator.ProfilesDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.ProfilesDir, "listen.yaml"), []byte("backend: claude-code\naccount: local\n"+
			"startup:\n  command: \"sh "+script+"\"\n"+
			"  ready_pattern: READY>\n  ready_timeout: 10s\ntranscript:\n  format: claude-code\n"), 0o600))
		cfg.Orchestrator.Secrets = []config.Secret{{Name: "acme", Env: "PAO_TEST_INJECT_SECRET", Tags: []string{"vault"},
			Inject: &config.SecretInject{Hosts: []string{"api.acme.example"}, Env: "ACME_TOKEN"}}}
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()
	_, err := n.client.CreateProfile(ctx, "name: b\nprofile: listen\nuser: alice\ntags: [team, alice]\nworkdir: "+wd+"\ntranscript:\n  path: "+filepath.Join(n.dir, "transcripts", "b.jsonl")+"\n")
	require.NoError(t, err)
	require.NoError(t, n.client.AgentAction(ctx, "b", "start"))
	_, err = n.client.ChangeAgentTags(ctx, "b", local.TagChangeJSON{Add: []string{"vault"}})
	require.NoError(t, err)

	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Title: "x", Description: "y", Done: "z", Tags: []string{"team", "vault"}, Attachments: task.Attachments{Secret: "acme"}})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		got, err := n.client.Task(ctx, created.ID)
		return err == nil && len(got.Log) > 0 && strings.Contains(got.Log[len(got.Log)-1].Text, "none holds its placeholder")
	}, 15*time.Second, 50*time.Millisecond)
	got, err := n.client.Task(ctx, created.ID)
	require.NoError(t, err)
	assert.Empty(t, got.Assignee, "b gained vault after it started, so it has no ACME_TOKEN")
}
