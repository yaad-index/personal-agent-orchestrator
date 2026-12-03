package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// menuBackend draws a menu with its cursor on red, moves to blue on Down and
// takes the choice on Enter, then becomes ready.
const menuBackend = `#!/bin/bash
printf 'Choose a colour\n\n\xe2\x9d\xaf red\n  blue\n'
choice=red
while IFS= read -rsn1 c; do
  if [ "$c" = $'\e' ]; then IFS= read -rsn2 rest; [ "$rest" = "[B" ] && choice=blue; continue; fi
  [ -z "$c" ] && break
done
echo "picked $choice"
echo "READY>"
exec sleep 300
`

func startMenuNode(t *testing.T) *node {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	return startNodeWith(t, map[string]string{"bee": ""}, func(dir, _ string, cfg *config.Config) {
		script := filepath.Join(dir, "menu.sh")
		require.NoError(t, os.WriteFile(script, []byte(menuBackend), 0o700))
		cfg.Profiles[0].Startup.Command = "bash " + script
		cfg.Profiles[0].Startup.ReadyTimeout = 15 * time.Second
		cfg.Profiles[0].Blocking = `(?m)^\s*❯ `
	}, func(o *Options) {
		// the watch of running agents looks often, and must leave a starting
		// agent's menu to the start
		o.MenuWatch = 10 * time.Millisecond
		o.MenuStall = time.Millisecond
	})
}

func waitPrompt(t *testing.T, n *node) local.PromptQuestionJSON {
	t.Helper()
	var qs []local.PromptQuestionJSON
	require.Eventually(t, func() bool {
		var err error
		qs, err = n.client.Prompts(context.Background())
		return err == nil && len(qs) == 1
	}, 10*time.Second, 20*time.Millisecond, "the menu is put to the operator")
	return qs[0]
}

// TestAMenuAnAgentStopsAtIsAnsweredByTheOperator starts an agent whose backend
// stops at a menu no prompt answers: the operator is asked, chooses the second
// option, and its keys reach the menu (ADR-0067 point 3).
func TestAMenuAnAgentStopsAtIsAnsweredByTheOperator(t *testing.T) {
	n := startMenuNode(t)
	ctx := context.Background()
	started := make(chan error, 1)
	go func() { started <- n.client.AgentAction(ctx, "bee", "start") }()

	q := waitPrompt(t, n)
	time.Sleep(200 * time.Millisecond)
	qs, err := n.client.Prompts(ctx)
	require.NoError(t, err)
	assert.Len(t, qs, 1, "asked once, by the start, not again by the watch of running agents")
	assert.Equal(t, "bee", q.Agent)
	assert.Contains(t, q.Text, "> Choose a colour")
	assert.Contains(t, q.Text, "red   (sends: Enter)")
	assert.Contains(t, q.Text, "blue   (sends: Down Enter)")

	err = n.client.Choose(ctx, q.ID, "3")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "400")

	require.NoError(t, n.client.Choose(ctx, q.ID, "2"))
	require.NoError(t, <-started, "the agent became ready")
	pane, err := exec.Command("tmux", "-L", n.sock, "capture-pane", "-p", "-t", "=pao-bee:").Output()
	require.NoError(t, err)
	assert.Contains(t, string(pane), "picked blue")
	// long enough for the watch of running agents to look many times
	time.Sleep(500 * time.Millisecond)

	qs, err = n.client.Prompts(ctx)
	require.NoError(t, err)
	assert.Empty(t, qs)
	err = n.client.Choose(ctx, q.ID, "1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "404")
}

func TestStoppingAnAgentAtAMenuEndsItsStart(t *testing.T) {
	n := startMenuNode(t)
	ctx := context.Background()
	started := make(chan error, 1)
	go func() { started <- n.client.AgentAction(ctx, "bee", "start") }()
	q := waitPrompt(t, n)
	require.NoError(t, n.client.Choose(ctx, q.ID, "stop"))
	err := <-started
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the operator stopped it")
	assert.Error(t, exec.Command("tmux", "-L", n.sock, "has-session", "-t", "=pao-bee").Run(), "no session left")
}

// laterMenuBackend becomes ready, then stops at a menu, as a backend may ask
// something mid-run.
const laterMenuBackend = `#!/bin/bash
echo "READY>"
sleep 1
printf 'Allow this?\n\n\xe2\x9d\xaf no\n  yes\n'
choice=no
while IFS= read -rsn1 c; do
  if [ "$c" = $'\e' ]; then IFS= read -rsn2 rest; [ "$rest" = "[B" ] && choice=yes; continue; fi
  [ -z "$c" ] && break
done
echo "answered $choice"
exec sleep 300
`

// TestAMenuARunningAgentStopsAtIsAnsweredByTheOperator: a running agent that
// stops at a menu and goes quiet is asked about (ADR-0067 point 4).
func TestAMenuARunningAgentStopsAtIsAnsweredByTheOperator(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	n := startNodeWith(t, map[string]string{"bee": ""}, func(dir, _ string, cfg *config.Config) {
		script := filepath.Join(dir, "later.sh")
		require.NoError(t, os.WriteFile(script, []byte(laterMenuBackend), 0o700))
		cfg.Profiles[0].Startup.Command = "bash " + script
		cfg.Profiles[0].Blocking = `(?m)^\s*❯ `
	}, func(o *Options) {
		o.MenuWatch = 20 * time.Millisecond
		o.MenuStall = 300 * time.Millisecond
	})
	ctx := context.Background()
	require.NoError(t, n.client.AgentAction(ctx, "bee", "start"))
	qs, err := n.client.Prompts(ctx)
	require.NoError(t, err)
	assert.Empty(t, qs, "nothing asked while it starts: it was ready")

	q := waitPrompt(t, n)
	assert.Contains(t, q.Text, "> Allow this?")
	assert.Contains(t, q.Text, "yes   (sends: Down Enter)")
	require.NoError(t, n.client.Choose(ctx, q.ID, "2"))
	require.Eventually(t, func() bool {
		pane, err := exec.Command("tmux", "-L", n.sock, "capture-pane", "-p", "-t", "=pao-bee:").Output()
		return err == nil && strings.Contains(string(pane), "answered yes")
	}, 5*time.Second, 20*time.Millisecond)
}
