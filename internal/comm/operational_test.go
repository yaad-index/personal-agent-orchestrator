package comm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/operational"
)

// levelLog is the operational folders with each person's chat level by name.
type levelLog struct {
	operational.Folders
	levels map[string]core.NoticeLevel
}

// ChatLevel is person's level, or the default, warn, for one who set none.
func (l levelLog) ChatLevel(person string) core.NoticeLevel {
	if v, ok := l.levels[person]; ok {
		return v
	}
	return core.DefaultChatLevel
}

// filed is the notice texts in person's notices.jsonl, oldest first.
func filed(t *testing.T, f operational.Folders, person string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.Root, person, operational.NoticesFile))
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func noticeOf(kind, text string) core.Message {
	return core.Message{Sender: core.Pao, Text: text, Notice: core.NewNotice(kind)}
}

func operationalSetup(t *testing.T) (*Layer, levelLog, map[string]*convChannel) {
	t.Helper()
	l, _, chs := permissionSetup(t)
	n := levelLog{Folders: operational.Folders{Root: filepath.Join(t.TempDir(), "operational")}, levels: map[string]core.NoticeLevel{}}
	l.SetNoticeLog(n)
	return l, n, chs
}

// A person who set no chat level gets warn and error in chat, and info only in
// the folder; once they choose info, they get it in chat too (ADR-0148 point 3).
func TestAtTheDefaultChatLevelInfoIsInTheFolderAloneUntilInfoIsChosen(t *testing.T) {
	l, n, chs := operationalSetup(t)
	ctx := context.Background()
	_, err := l.NotifyOperators(ctx, noticeOf(core.NoticeTaskPickedUp, "picked up"))
	require.NoError(t, err)
	_, err = l.NotifyOperators(ctx, noticeOf(core.NoticeTaskFailed, "failed"))
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"failed"}}}, taken(chs), "info is below the default, warn")
	got := filed(t, n.Folders, "alice")
	require.Len(t, got, 2)
	assert.Contains(t, got[0], `"level":"info","kind":"task-picked-up"`)
	assert.Contains(t, got[0], `"text":"picked up"`)

	n.levels["alice"] = core.NoticeInfo
	_, err = l.NotifyOperators(ctx, noticeOf(core.NoticeTaskDone, "done"))
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"done"}}}, taken(chs), "info, chosen, reaches chat")
	assert.Len(t, filed(t, n.Folders, "alice"), 3)
}

func TestAtChatLevelWarnInfoStaysInTheFolderAndWarnAndErrorGoToBoth(t *testing.T) {
	l, n, chs := operationalSetup(t)
	n.levels["alice"] = core.NoticeWarn
	ctx := context.Background()
	for _, m := range []core.Message{
		noticeOf(core.NoticeTaskPickedUp, "picked up"),
		noticeOf(core.NoticeTaskDone, "done"),
		noticeOf(core.NoticeTaskBlocked, "blocked"),
		noticeOf(core.NoticeTaskFailed, "failed"),
		noticeOf(core.NoticeReminder, "stretch"),
	} {
		_, err := l.NotifyOperators(ctx, m)
		require.NoError(t, err)
	}
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"blocked", "failed", "stretch"}}}, taken(chs), "a reminder, warn, still arrives")
	got := filed(t, n.Folders, "alice")
	require.Len(t, got, 5, "the folder keeps every level")
	for i, want := range []string{"picked up", "done", "blocked", "failed", "stretch"} {
		assert.Contains(t, got[i], `"text":"`+want+`"`)
	}
}

func TestAnAgentsNoticeFollowsEachPersonsOwnChatLevel(t *testing.T) {
	l, n, chs := operationalSetup(t)
	// Bob's agent's notices reach the operators too, each by their own level.
	n.levels["alice"] = core.NoticeError
	_, err := l.NotifyAgent(context.Background(), "b", noticeOf(core.NoticeAgentFailed, "b failed"))
	require.NoError(t, err)
	_, err = l.NotifyAgent(context.Background(), "b", noticeOf(core.NoticeReminder, "stretch"))
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"b failed"}}}, taken(chs), "the operator, at error, is shown only the error")
	assert.Len(t, filed(t, n.Folders, "bob"), 2)
	assert.Len(t, filed(t, n.Folders, "alice"), 2)
}

func TestANoticeHeldBackFromEveryChatIsNoError(t *testing.T) {
	l, n, chs := operationalSetup(t)
	n.levels["alice"] = core.NoticeError
	_, err := l.NotifyAgent(context.Background(), "a", noticeOf(core.NoticeTaskDone, "done"))
	require.NoError(t, err, "a notice in the folder alone is delivered")
	assert.Empty(t, taken(chs))
	assert.Len(t, filed(t, n.Folders, "alice"), 1)
}

func TestAPermissionAskAlwaysGoesToChat(t *testing.T) {
	l, n, chs := operationalSetup(t)
	n.levels["alice"] = core.NoticeError
	_, err := l.AskAgent(context.Background(), "a", question)
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"allow?"}}}, taken(chs))
	assert.Empty(t, filed(t, n.Folders, "alice"), "a question is not a notice")
}

func TestAFailedWriteFallsBackToChatAndSaysSoOnce(t *testing.T) {
	l, n, chs := operationalSetup(t)
	n.levels["alice"] = core.NoticeError
	// The folder's root is a file, so no folder can be made under it.
	require.NoError(t, os.WriteFile(n.Root, []byte("in the way"), 0o600))
	ctx := context.Background()
	for _, text := range []string{"one", "two"} {
		_, err := l.NotifyOperators(ctx, noticeOf(core.NoticeTaskPickedUp, text))
		require.NoError(t, err)
	}
	got := taken(chs)["chat"]["op"]
	require.Len(t, got, 3, "both notices whatever their level, and one message that the folder fails: %q", got)
	assert.Equal(t, "one", got[0])
	assert.Contains(t, got[1], "pao cannot write to your operational folder "+filepath.Join(n.Root, "alice"))
	assert.Contains(t, got[1], "Every notice comes to this chat")
	assert.Equal(t, "two", got[2])

	// Once it writes again, the chat level holds again; a new failure is told
	// anew.
	require.NoError(t, os.Remove(n.Root))
	_, err := l.NotifyOperators(ctx, noticeOf(core.NoticeTaskPickedUp, "three"))
	require.NoError(t, err)
	assert.Empty(t, taken(chs))
	assert.Len(t, filed(t, n.Folders, "alice"), 1)
	require.NoError(t, os.RemoveAll(n.Root))
	require.NoError(t, os.WriteFile(n.Root, nil, 0o600))
	_, err = l.NotifyOperators(ctx, noticeOf(core.NoticeTaskPickedUp, "four"))
	require.NoError(t, err)
	assert.Len(t, taken(chs)["chat"]["op"], 2)
}

func TestAMessageThatIsNoNoticeIsNeitherFiledNorHeldBack(t *testing.T) {
	l, n, chs := operationalSetup(t)
	n.levels["alice"] = core.NoticeError
	_, err := l.NotifyOperators(context.Background(), core.Message{Sender: core.Pao, Text: "view paused"})
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"view paused"}}}, taken(chs))
	assert.Empty(t, filed(t, n.Folders, "alice"))
}

// The channels no one owns, such as the local channel, are the node owner's:
// they follow the owner's chat level, and the owner's folder keeps the notice
// though no channel is theirs (ADR-0148).
func TestTheLocalChannelFollowsTheNodeOwnersChatLevel(t *testing.T) {
	l, n, chs := operationalSetup(t)
	local := &recChannel{name: "local"}
	l.AddChannel(local)
	l.SetLocalPerson("olive")
	n.levels["olive"] = core.NoticeWarn
	n.levels["alice"] = core.NoticeInfo
	took := func() []string {
		local.mu.Lock()
		defer local.mu.Unlock()
		var out []string
		for _, m := range local.got {
			out = append(out, m.Text)
		}
		local.got = nil
		return out
	}
	ctx := context.Background()
	_, err := l.NotifyOperators(ctx, noticeOf(core.NoticeTaskDone, "done"))
	require.NoError(t, err)
	assert.Empty(t, took(), "info is below the owner's level")
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"done"}}}, taken(chs), "alice, who chose info, is shown it")
	_, err = l.NotifyOperators(ctx, noticeOf(core.NoticeTaskFailed, "failed"))
	require.NoError(t, err)
	assert.Equal(t, []string{"failed"}, took())
	taken(chs)
	assert.Len(t, filed(t, n.Folders, "olive"), 2, "the owner's folder keeps both, though no channel is theirs")
	assert.Len(t, filed(t, n.Folders, "alice"), 2, "each person's notice is written once")

	_, err = l.NotifyOperators(ctx, core.Message{Sender: core.Pao, Text: "no notice"})
	require.NoError(t, err)
	assert.Equal(t, []string{"no notice"}, took(), "what is no notice still shows")
}

func TestTheOwnerIsToldOnTheLocalChannelThatTheirFolderFails(t *testing.T) {
	l, n, chs := operationalSetup(t)
	local := &recChannel{name: "local"}
	l.AddChannel(local)
	l.SetLocalPerson("olive")
	n.levels["olive"] = core.NoticeError
	require.NoError(t, os.WriteFile(n.Root, nil, 0o600))
	_, err := l.NotifyOperators(context.Background(), noticeOf(core.NoticeTaskDone, "done"))
	require.NoError(t, err)
	taken(chs)
	local.mu.Lock()
	defer local.mu.Unlock()
	require.Len(t, local.got, 2, "the notice, and olive's message; alice's goes to her own chat")
	assert.Equal(t, "done", local.got[0].Text)
	assert.Contains(t, local.got[1].Text, "operational folder "+filepath.Join(n.Root, "olive"))
}

// Every operator's folder keeps the node's notices, an operator who owns no
// channel too: owning a channel decides only chat (ADR-0148 point 2).
func TestAnOperatorWithNoChannelStillHasEveryNoticeFiled(t *testing.T) {
	l, n, chs := operationalSetup(t)
	id := l.identity.(*fakeIdentity)
	id.operators["olive"] = true
	_, err := l.NotifyOperators(context.Background(), noticeOf(core.NoticeTaskDone, "done"))
	require.NoError(t, err, "a notice filed with no chat to show it is delivered")
	_, err = l.NotifyOperators(context.Background(), noticeOf(core.NoticeTaskFailed, "failed"))
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string][]string{"chat": {"op": {"failed"}}}, taken(chs), "chat is still by channel")
	assert.Len(t, filed(t, n.Folders, "olive"), 2, "olive owns no channel, yet their folder keeps both")
	assert.Len(t, filed(t, n.Folders, "alice"), 2)

	// So does a notice about an agent whose user is not an operator.
	_, err = l.NotifyAgent(context.Background(), "b", noticeOf(core.NoticeAgentFailed, "b failed"))
	require.NoError(t, err)
	assert.Len(t, filed(t, n.Folders, "olive"), 3)
	assert.Len(t, filed(t, n.Folders, "bob"), 1)

	// A notice about an agent whose user is an operator is that user's alone:
	// the other operators are not told, so their folders don't keep it.
	id.operators["bob"] = true
	_, err = l.NotifyAgent(context.Background(), "b", noticeOf(core.NoticeAgentFailed, "b failed again"))
	require.NoError(t, err)
	assert.Len(t, filed(t, n.Folders, "bob"), 2, "the agent's user keeps it")
	assert.Len(t, filed(t, n.Folders, "olive"), 3, "another operator doesn't")
	assert.Len(t, filed(t, n.Folders, "alice"), 3)

	// But an operator user pao reaches on no channel of theirs is told on the
	// channels no one owns, which are the node owner's: so the owner's folder
	// keeps it too, when it passes the user's chat level (ADR-0148 point 2).
	local := &recChannel{name: "local"}
	l.AddChannel(local)
	l.SetLocalPerson("alice")
	l.SetScopes(map[string]Scope{"chat": {Owner: "alice"}, "team": {Owner: "alice", Conversation: "-5"}, "bobdm": {Owner: "olive"}})
	_, err = l.NotifyAgent(context.Background(), "b", noticeOf(core.NoticeAgentFailed, "b failed once more"))
	require.NoError(t, err)
	assert.Len(t, filed(t, n.Folders, "bob"), 3, "the agent's user keeps it")
	assert.Len(t, filed(t, n.Folders, "alice"), 4, "the node owner, who reads the local channel, keeps it")
	assert.Contains(t, filed(t, n.Folders, "alice")[3], "b failed once more")
	assert.Len(t, filed(t, n.Folders, "olive"), 3, "another operator still doesn't")
	shownLocally := func() []string {
		local.mu.Lock()
		defer local.mu.Unlock()
		var out []string
		for _, m := range local.got {
			out = append(out, m.Text)
		}
		local.got = nil
		return out
	}
	assert.Equal(t, []string{"b failed once more"}, shownLocally())

	// Below the user's chat level it is in the user's folder alone.
	n.levels["bob"] = core.NoticeError
	_, err = l.NotifyAgent(context.Background(), "b", noticeOf(core.NoticeTaskTakenBack, "b's task taken back"))
	require.NoError(t, err)
	assert.Len(t, filed(t, n.Folders, "bob"), 4)
	assert.Len(t, filed(t, n.Folders, "alice"), 4, "nothing was shown on the local channel")
	assert.Empty(t, shownLocally())

	// Passing the user's chat level but below the node owner's, it is filed in
	// both folders and shown nowhere: that is its delivery, not an error.
	n.levels["bob"] = core.NoticeWarn
	n.levels["alice"] = core.NoticeError
	_, err = l.NotifyAgent(context.Background(), "b", noticeOf(core.NoticeReminder, "b's reminder"))
	require.NoError(t, err, "held back by the owner's chat level is delivered")
	assert.Len(t, filed(t, n.Folders, "bob"), 5)
	assert.Len(t, filed(t, n.Folders, "alice"), 5, "the owner's folder keeps what the local channel holds back")
	assert.Empty(t, shownLocally(), "below the owner's chat level")

	// So is a notice about an agent whose user is not an operator, reached on
	// no channel, when it passes the user's chat level but every operator's
	// holds it back: it is filed in every folder and shown nowhere.
	delete(id.operators, "bob")
	taken(chs)
	n.levels["olive"] = core.NoticeError
	_, err = l.NotifyAgent(context.Background(), "b", noticeOf(core.NoticeReminder, "b's other reminder"))
	require.NoError(t, err, "held back by the operators' chat levels is delivered")
	assert.Len(t, filed(t, n.Folders, "bob"), 6)
	assert.Len(t, filed(t, n.Folders, "alice"), 6)
	assert.Len(t, filed(t, n.Folders, "olive"), 4)
	assert.Empty(t, shownLocally())
	assert.Empty(t, taken(chs), "no chat shows it")
}

func TestTaskAcceptanceFilesTheWaitAndAnswerAndOnlyChatsTheAsk(t *testing.T) {
	l, id, chs := twoProviders(t)
	id.asks = map[string]string{"alice": "dcdm"}
	n := levelLog{Folders: operational.Folders{Root: t.TempDir()}, levels: map[string]core.NoticeLevel{"alice": core.NoticeInfo}}
	l.SetNoticeLog(n)
	ctx := t.Context()
	l.RecordOperators(ctx, noticeOf(core.NoticeTaskWaiting, "full description"))
	_, err := l.AskOperators(ctx, question)
	require.NoError(t, err)
	l.RecordOperators(ctx, noticeOf(core.NoticeTaskStatus, "accepted"))
	assert.Equal(t, map[string]map[string][]string{"dcdm": {"od": {"allow?"}}}, taken(chs))
	lines := filed(t, n.Folders, "alice")
	require.Len(t, lines, 2)
	assert.Contains(t, lines[0], "full description")
	assert.Contains(t, lines[1], "accepted")
	_, err = l.NotifyOperators(ctx, noticeOf(core.NoticeTaskWaiting, "no agent"))
	require.NoError(t, err)
	assert.Contains(t, taken(chs)["chat"]["op"], "no agent")
}

func TestNoticePolicy(t *testing.T) {
	l, n, _ := operationalSetup(t)
	n.levels["one"] = core.NoticeInfo
	require.Error(t, l.SetNoticePolicy("bad", 2))
	require.NoError(t, l.SetNoticePolicy("", 2))
	for i, text := range []string{"a", "a", "b", "c"} {
		m := noticeOf(core.NoticeTaskPickedUp, text)
		assert.Equal(t, i == 0 || i == 2, l.chatWants("one", m))
	}
	assert.Len(t, filed(t, n.Folders, "one"), 4)
	require.NoError(t, l.SetNoticePolicy("22:00-07:00", 1))
	m := noticeOf(core.NoticeTaskPickedUp, "a")
	at := time.Date(2026, 1, 1, 7, 0, 0, 0, time.UTC)
	for _, alert := range []core.Message{noticeOf(core.NoticeTaskBlocked, "blocked"), noticeOf(core.NoticeTaskFailed, "failed")} {
		for range 2 {
			assert.True(t, l.policy.allow("one", alert, at.Add(-time.Minute)))
			assert.True(t, l.policy.allow("one", alert, at))
		}
	}
	assert.False(t, l.policy.allow("one", m, at.Add(-time.Minute)))
	assert.False(t, l.policy.allow("one", m, at.Add(15*time.Hour)))
	assert.True(t, l.policy.allow("one", m, at))
	assert.True(t, l.policy.allow("two", m, at))
	assert.True(t, l.policy.allow("one", m, at.Add(time.Minute)))
	assert.NotContains(t, l.policy.people, "two")
	assert.True(t, l.chatWants("one", core.Message{}))
}
