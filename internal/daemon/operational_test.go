package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	"github.com/yaad-index/personal-agent-orchestrator/internal/operational"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// notices reads a person's notices.jsonl as kind and text, oldest first.
func notices(t *testing.T, n *node, person string) []operational.Entry {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(n.stateDir, "operational", person, operational.NoticesFile))
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	var out []operational.Entry
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e operational.Entry
		require.NoError(t, json.Unmarshal([]byte(line), &e), line)
		out = append(out, e)
	}
	return out
}

func sorted(s []string) []string {
	slices.Sort(s)
	return s
}

func filedKinds(t *testing.T, n *node, person, task string) []string {
	t.Helper()
	var out []string
	for _, e := range notices(t, n, person) {
		if e.Task == task || (task == "" && e.Task == "") {
			out = append(out, e.Kind+" "+e.Level.String())
		}
	}
	return out
}

// At the default chat level, warn, a task's whole life, picked up to done, is
// kept in the owner's operational folder alone; a failed task is in both, and
// a reminder reaches chat. Once the owner chooses info, a task's pickup reaches
// chat too (ADR-0148 point 3).
func TestAtTheDefaultChatLevelATasksLifeIsInTheFolderAloneAndAFailureInBoth(t *testing.T) {
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *testConfig) {
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Profiles[0].Account = "local"
		// The owner is new, with no chat level set.
		ids, err := identity.Open(filepath.Join(cfg.Orchestrator.StateDir, "identity.db"))
		require.NoError(t, err)
		require.NoError(t, ids.Close())
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()
	assert.DirExists(t, filepath.Join(n.stateDir, "operational", "alice"), "the owner has a folder without configuring anything")
	subs, err := n.client.Subjects(ctx)
	require.NoError(t, err)
	require.Len(t, subs, 1)
	assert.Equal(t, "warn", subs[0].ChatLevel, "the owner set none, so the default")
	assert.Equal(t, filepath.Join(n.stateDir, "operational", "alice"), subs[0].OperationalDir)

	var cs *mcp.ClientSession
	run := func(title, status string) string {
		t.Helper()
		created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "writer", Title: title, Description: "Write it.", Done: "Posted.", Tags: []string{"team"}})
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			got, err := n.client.Task(ctx, created.ID)
			return err == nil && got.Assignee == "a"
		}, 10*time.Second, 20*time.Millisecond)
		if cs == nil {
			require.Eventually(t, func() bool {
				b, err := os.ReadFile(filepath.Join(n.stateDir, "agent-tokens", "a"))
				return err == nil && mcpStatus(t, n.url, string(b)) == 200
			}, 10*time.Second, 50*time.Millisecond)
			cs = mcpSession(t, n, agentToken(t, n, "a"))
		}
		for _, s := range []string{"running", status} {
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "report_task", Arguments: map[string]string{"id": created.ID, "status": s}})
			require.NoError(t, err)
			require.False(t, res.IsError, "%v", res.Content)
		}
		return created.ID
	}
	ok := run("Weekly report", "done")
	failed := run("Monthly report", "failed")

	// The stream shows the failure, and nothing pao said of the task that
	// went well, nor of the failed one's pickup.
	for {
		m := n.next(t)
		if m.Sender != "pao" {
			continue
		}
		assert.NotContains(t, m.Text, ok, "the task that went well is not in chat")
		assert.NotContains(t, m.Text, "picked up", "a pickup is not in chat")
		if strings.Contains(m.Text, failed) {
			assert.Contains(t, m.Text, "reported it failed")
			break
		}
	}
	// A pickup is told beside the dispatch pass, so it may be written after
	// a quick report.
	assert.Eventually(t, func() bool {
		return assert.ObjectsAreEqual([]string{"task-done info", "task-picked-up info"}, sorted(filedKinds(t, n, "alice", ok))) &&
			assert.ObjectsAreEqual([]string{"task-failed error", "task-picked-up info"}, sorted(filedKinds(t, n, "alice", failed)))
	}, 10*time.Second, 50*time.Millisecond, "the whole life is in the folder: %q, %q", filedKinds(t, n, "alice", ok), filedKinds(t, n, "alice", failed))

	_, err = n.client.SetTrigger(ctx, trigger.Trigger{Name: "stretch", Signal: trigger.Signal{Kind: trigger.SignalManual}, Notify: "stand up and stretch"})
	require.NoError(t, err)
	_, err = n.client.FireTrigger(ctx, "stretch", trigger.FireInput{})
	require.NoError(t, err)
	for {
		if m := n.next(t); m.Sender == "pao" && strings.Contains(m.Text, "Reminder (stretch): stand up and stretch") {
			break
		}
	}
	var reminder []string
	for _, e := range notices(t, n, "alice") {
		if e.Trigger == "stretch" {
			reminder = append(reminder, e.Kind+" "+e.Level.String())
		}
	}
	assert.Equal(t, []string{"reminder warn"}, reminder, "and in the folder")

	// Info, chosen, reaches chat as well as the folder.
	require.NoError(t, n.client.SetChatLevel(ctx, "alice", "info"))
	subs, err = n.client.Subjects(ctx)
	require.NoError(t, err)
	assert.Equal(t, "info", subs[0].ChatLevel)
	daily := run("Daily report", "done")
	for {
		if m := n.next(t); m.Sender == "pao" && strings.Contains(m.Text, daily) && strings.Contains(m.Text, "picked up") {
			break
		}
	}
}
