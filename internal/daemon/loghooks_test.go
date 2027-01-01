package daemon

import (
	"context"
	"io"
	"testing"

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
	h := logHooks{
		orch: func() config.Orchestrator { return o },
		agents: func() []registry.AgentView {
			return []registry.AgentView{{Profile: core.Profile{Name: "watcher", User: "owner"}}}
		},
		carried: func(string) []string { return tags },
		person:  func(string) (bool, []string) { return admin, nil },
		send:    func(_ context.Context, _ registry.AgentView, m core.Message) { messages = append(messages, m.Text) },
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
	delete(o.Tags, "watch")
	logger.Error("removed")
	poll()
	require.Len(t, messages, 2)
}
