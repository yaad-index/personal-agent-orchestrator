package daemon

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodelog"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

func TestLogHooks(t *testing.T) {
	o := config.Orchestrator{StateDir: t.TempDir(), Tags: map[string]config.Bundle{}}
	hook := &config.LogHook{Scope: "user", Level: "warn"}
	bundle := config.Bundle{Hooks: config.TagHooks{Logs: hook}}
	o.Tags["watch"] = bundle
	tags := []string{"watch"}
	var messages []string
	admin := false
	state := core.Running
	h := logHooks{
		orch: func() config.Orchestrator { return o },
		agents: func() []registry.AgentView {
			return []registry.AgentView{{State: state, Profile: core.Profile{Name: "watcher", User: "owner"}}}
		},
		carried: func(string) []string { return tags },
		person:  func(string) (bool, []string) { return admin, nil },
		send: func(ctx context.Context, _ registry.AgentView, m core.Message) {
			deadline, ok := ctx.Deadline()
			require.True(t, ok, "log hook delivery needs a deadline")
			require.LessOrEqual(t, time.Until(deadline), 10*time.Second)
			messages = append(messages, m.Text)
		},
	}
	poll := func() { h.poll(t.Context()) }
	folders := operationalFolders(o)
	notice := func(person, text, agent, actor string, level core.NoticeLevel) {
		require.NoError(t, folders.Write(person, core.Message{Text: text, Notice: &core.Notice{Level: level, Agent: agent, Actor: actor}}))
	}
	notice("owner", "history", "", "", core.NoticeError)
	poll()
	notice("other", "private", "", "", core.NoticeError)
	notice("owner", "quiet", "", "", core.NoticeInfo)
	notice("owner", "own", "watcher", "", core.NoticeError)
	notice("owner", "edit", "other", "watcher", core.NoticeWarn)
	notice("owner", "first", "other", "", core.NoticeWarn)
	folders.MaxSize = 1 // rotate within the same window
	notice("owner", "second", "", "", core.NoticeError)
	poll()
	require.Len(t, messages, 1)
	for _, want := range []string{"first", "second"} {
		require.Contains(t, messages[0], want)
	}
	for _, bad := range []string{"history", "private", "quiet", "watcher", "edit"} {
		require.NotContains(t, messages[0], bad)
	}
	tags = nil
	notice("owner", "removed", "", "", core.NoticeWarn)
	poll()
	require.Len(t, messages, 1)
	tags = []string{"watch"}
	hook.Scope = "node"
	policy := access.TagPolicy{Person: h.person, AdminOnly: func(tag string) bool { return o.Tags[tag].IsAdminOnly() }}
	_, restricted := policy.Restricted("owner", tags)
	require.True(t, restricted)
	logger := nodelog.New(o.StateDir, io.Discard)
	poll()
	logger.Error("restricted")
	poll()
	require.Len(t, messages, 1)
	admin = true
	poll()
	logger.Info("low")
	logger.Warn("own", "agent", "watcher")
	logger.Error("other record", "agent", "other")
	logger.Warn("another record containing agent=watcher as data")
	logger.Warn("own call", "caller", "agent:watcher")
	poll()
	require.Len(t, messages, 2)
	require.Contains(t, messages[1], "other record")
	require.Contains(t, messages[1], "another record")
	for _, bad := range []string{"low", "restricted", "msg=own", "own call"} {
		require.NotContains(t, messages[1], bad)
	}
	poll()
	admin = false
	logger.Error("demoted")
	poll()
	admin = true
	poll()
	calls := 0
	original := h.carried
	h.carried = func(string) []string {
		calls++
		if calls == 1 {
			return tags
		}
		return nil
	}
	logger.Error("revoked before send")
	poll()
	require.Len(t, messages, 2)
	h.carried = original
	state = core.Stopped
	logger.Error("while stopped")
	poll()
	require.Empty(t, h.cursors)
	state = core.Running
	poll()
	require.Len(t, messages, 2)
	logger.Error("kept")
	logger.Error(strings.Repeat("x", maxLogRecordBytes))
	logger.Error(strings.Repeat("y", maxLogRecordBytes))
	logger.Error("fits after oversized record")
	poll()
	require.Len(t, messages, 3)
	require.Contains(t, messages[2], "kept")
	require.Contains(t, messages[2], "fits after oversized record")
	require.Contains(t, messages[2], "2 more records dropped")
	require.Less(t, len(messages[2]), maxLogRecordBytes)
	path := filepath.Join(o.StateDir, "node.log")
	logger.Error("unread tail")
	require.NoError(t, os.Rename(path, path+".1"))
	require.NoError(t, os.WriteFile(path, nil, 0600))
	poll()
	require.Len(t, messages, 4)
	require.Contains(t, messages[3], "unread tail")
	logger.Error(strings.Repeat("x", maxLogRecordBytes))
	poll()
	require.Len(t, messages, 5)
	require.Contains(t, messages[4], "1 more record dropped")
	messages = nil
	require.NoError(t, os.Rename(path, path+".expired"))
	require.NoError(t, os.WriteFile(path, []byte("time=x level=ERROR msg=history\n"), 0600))
	poll()
	require.Empty(t, messages)
	require.NoError(t, os.Rename(path, path+".saved"))
	// Force a read error with a symlink loop, then verify recovery starts at EOF.
	require.NoError(t, os.Symlink(path, path))
	poll()
	require.Empty(t, h.cursors)
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.WriteFile(path, []byte("time=x level=ERROR msg=missed\n"), 0600))
	poll()
	require.Empty(t, messages)
	logger.Error("after recovery")
	poll()
	require.Len(t, messages, 1)
	require.Contains(t, messages[0], "after recovery")
	require.NotContains(t, messages[0], "missed")
	messages = nil
	delete(o.Tags, "watch")
	logger.Error("removed")
	poll()
	require.Empty(t, messages)
}
