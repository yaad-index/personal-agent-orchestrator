package comm

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

type echoFailure struct{ Channel }

func (c echoFailure) Send(_ context.Context, m core.Message) error {
	return errors.New(m.Text)
}

func TestSendPrivate(t *testing.T) {
	l, id, chs := permissionSetup(t)
	var notices levelLog
	notices.Root = t.TempDir()
	l.SetNoticeLog(notices)
	id.notifications = map[string]string{"alice": "team"}
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	const secret = "single-use test text"
	require.NoError(t, l.SendPrivate(t.Context(), "alice", secret))
	require.Equal(t, map[string]map[string][]string{"chat": {"op": {secret}}}, taken(chs))
	// A non-operator cannot normally read system notices.
	require.NoError(t, l.SendPrivate(t.Context(), "bob", secret))
	require.Equal(t, map[string]map[string][]string{"bobdm": {"pb": {secret}}}, taken(chs))

	l.channels = []Channel{echoFailure{chs["bobdm"]}}
	err := l.SendPrivate(t.Context(), "bob", secret)
	require.Error(t, err)
	require.NotContains(t, err.Error(), secret)
	require.NotContains(t, logs.String(), secret)
	require.Empty(t, filed(t, notices.Folders, "alice"))
	require.Empty(t, filed(t, notices.Folders, "bob"))
	// A notice stored without any agent scope would still consume an ID.
	first, err := l.store.Add(core.Message{Text: "ordinary"})
	require.NoError(t, err)
	require.Equal(t, "m1", first.ID)
}

func TestSendPrivateRefusesUnsafeDestinations(t *testing.T) {
	l, id, chs := permissionSetup(t)
	id.permission["alice"] = "team"
	for _, person := range []string{"alice", "unknown", ""} {
		require.Error(t, l.SendPrivate(t.Context(), person, "secret"))
	}
	delete(id.bound, "tg\x00pb")
	require.Error(t, l.SendPrivate(t.Context(), "bob", "secret"))
	id.bound["tg\x00-5"] = "bob"
	require.Error(t, l.SendPrivate(t.Context(), "bob", "secret"))
	delete(id.bound, "tg\x00-5")
	for _, handle := range []string{"", "42/7", "42"} {
		id.bound["tg\x00"+handle] = "bob"
		l.SetGroups(map[string]map[string]Group{"team": {"42": {Name: "team"}}})
		require.Error(t, l.SendPrivate(t.Context(), "bob", "secret"))
		delete(id.bound, "tg\x00"+handle)
	}
	require.Empty(t, taken(chs))
}
