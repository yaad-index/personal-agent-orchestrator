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

type echoFailure struct{ *convChannel }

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

	original := l.channels
	l.channels = []Channel{echoFailure{chs["bobdm"]}}
	err := l.SendPrivate(t.Context(), "bob", secret)
	l.channels = original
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
	id.bound["tg\x00second"] = "bob"
	require.Error(t, l.SendPrivate(t.Context(), "bob", "secret"))
	delete(id.bound, "tg\x00second")
	delete(id.bound, "tg\x00pb")
	require.Error(t, l.SendPrivate(t.Context(), "bob", "secret"))
	l.SetGroups(nil)
	for _, handle := range []string{"-9", "9/1"} {
		id.bound["tg\x00"+handle] = "bob"
		require.Error(t, l.SendPrivate(t.Context(), "bob", "secret"), handle)
		delete(id.bound, "tg\x00"+handle)
	}
	for _, handle := range []string{"", "42/7", "42"} {
		id.bound["tg\x00"+handle] = "bob"
		l.SetGroups(map[string]map[string]Group{"team": {"42": {Name: "team"}}})
		require.Error(t, l.SendPrivate(t.Context(), "bob", "secret"))
		delete(id.bound, "tg\x00"+handle)
	}
	require.Empty(t, taken(chs))
}

type privateNative struct{ *convChannel }

func (privateNative) SendNative(context.Context, core.Message) ([]string, error) {
	return nil, errors.New("unexpected native send")
}

func TestSendPrivateNativeChannelIgnoresGroupOnOtherProvider(t *testing.T) {
	l, _, chs := permissionSetup(t)
	l.SetProviders(map[string]string{"bobdm": "tg", "team": "other"})
	l.SetGroups(map[string]map[string]Group{"team": {"pb": {Name: "team"}}})
	l.channels = []Channel{privateNative{chs["bobdm"]}}
	require.NoError(t, l.SendPrivate(t.Context(), "bob", "secret"))
	require.Equal(t, map[string]map[string][]string{"bobdm": {"pb": {"secret"}}}, taken(chs))
}

type skipDestination struct{ *convChannel }

func (skipDestination) Send(context.Context, core.Message) error { return nil }

func TestSendPrivateRequiresDestination(t *testing.T) {
	l, _, chs := permissionSetup(t)
	l.channels = []Channel{skipDestination{chs["bobdm"]}}
	require.ErrorContains(t, l.SendPrivate(t.Context(), "bob", "secret"), "no private conversation")
}

func TestSendPrivateRefusesEmptyPersonEvenWithBinding(t *testing.T) {
	l, id, chs := permissionSetup(t)
	l.SetScopes(map[string]Scope{"chat": {}})
	id.bound["tg\x00op"] = ""
	require.Error(t, l.SendPrivate(t.Context(), "", "secret"))
	require.Empty(t, taken(chs))
}

type unbindOnSend struct {
	*convChannel
	id *fakeIdentity
}

func (c unbindOnSend) Send(ctx context.Context, m core.Message) error {
	delete(c.id.bound, "tg\x00pb")
	return c.convChannel.Send(ctx, m)
}

func TestSendPrivateRequiresInScopeDestination(t *testing.T) {
	l, id, chs := permissionSetup(t)
	l.channels = []Channel{unbindOnSend{chs["bobdm"], id}}
	require.ErrorContains(t, l.SendPrivate(t.Context(), "bob", "secret"), "no private conversation")
	require.Empty(t, taken(chs))
}

// broadcastChannel shows every message to all who follow it, as the local
// channel does, without asking the layer where it goes, and does not say it
// delivers privately.
type broadcastChannel struct {
	Channel
	sent *[]string
}

func (c broadcastChannel) Send(_ context.Context, m core.Message) error {
	*c.sent = append(*c.sent, m.Text)
	return nil
}

// A channel that does not say it delivers privately, such as a broadcasting
// one or a wrapper around a private one, is never handed the text.
func TestSendPrivateNeverHandsABroadcastChannelTheText(t *testing.T) {
	l, _, chs := permissionSetup(t)
	var sent []string
	l.channels = []Channel{broadcastChannel{chs["bobdm"], &sent}}
	require.ErrorContains(t, l.SendPrivate(t.Context(), "bob", "secret"), "no private conversation")
	require.Empty(t, sent)
}
