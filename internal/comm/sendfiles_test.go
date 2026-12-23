package comm

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/outfile"
)

// fileSend is one call of a fileConv's SendFiles.
type fileSend struct {
	conversation string
	m            core.Message
	files        []outfile.File
}

// fileConv is a channel that carries files up to limit bytes, recording each
// send.
type fileConv struct {
	fakeChannel
	limit int64
	sends []fileSend
	fail  error
}

func (c *fileConv) FileLimit(string) int64 { return c.limit }
func (c *fileConv) SendFiles(_ context.Context, conversation string, m core.Message, files []outfile.File) error {
	c.sends = append(c.sends, fileSend{conversation, m, files})
	return c.fail
}

// sendSetup is permissionSetup's layer with file channels: alice's private
// chat, alice's group team (-5) and bob's private bobdm, all on tg, and,
// last, alice's private text channel plain on its own provider, which
// carries no file. Agent a is alice's and b is bob's.
func sendSetup(t *testing.T) (*Layer, *fakeIdentity, map[string]*fileConv) {
	t.Helper()
	l, r, id, _ := chanSetup(t)
	r.agents["b"] = []string{"b"}
	r.agents["c"] = []string{"c"} // of no user
	r.users = map[string]string{"a": "alice", "b": "bob"}
	id.bound = map[string]string{"tg\x00op": "alice", "tg\x00pb": "bob", "txt\x00op2": "alice"}
	id.permission = map[string]string{}
	l.SetProviders(map[string]string{"chat": "tg", "team": "tg", "bobdm": "tg", "plain": "txt"})
	l.SetScopes(map[string]Scope{"plain": {Owner: "alice"}, "chat": {Owner: "alice"}, "team": {Owner: "alice", Conversation: "-5"}, "bobdm": {Owner: "bob"}})
	l.SetGroups(map[string]map[string]Group{"team": {"-5": {Name: "team", Policy: PolicyOperators}}})
	chs := map[string]*fileConv{}
	for _, n := range []string{"chat", "team", "bobdm"} {
		chs[n] = &fileConv{fakeChannel: fakeChannel{name: n}, limit: 20 << 20}
		l.AddChannel(chs[n])
	}
	l.AddChannel(&fakeChannel{name: "plain"})
	return l, id, chs
}

var (
	pngData = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	chart   = outfile.New("chart.png", pngData)
	notes   = outfile.New("notes.md", []byte("# notes\n"))
)

// sentTo is each channel's sends, by conversation, as the names of the files.
func sentTo(chs map[string]*fileConv) map[string][]string {
	out := map[string][]string{}
	for n, c := range chs {
		for _, s := range c.sends {
			var names []string
			for _, f := range s.files {
				names = append(names, f.Name)
			}
			out[n+"/"+s.conversation] = append(out[n+"/"+s.conversation], strings.Join(names, ","))
		}
	}
	return out
}

func setOrigin(l *Layer, agent, channel, conversation string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.origins[agent] = turn{at: origin{channel: channel, conversation: conversation}, requester: "x"}
}

func TestWithNothingElseFilesGoToTheUsersOwnChannelPrivately(t *testing.T) {
	l, _, chs := sendSetup(t)
	where, err := l.SendFiles(context.Background(), "a", "made this", []outfile.File{chart, notes})
	require.NoError(t, err)
	assert.Equal(t, "private:alice@chat", where)
	assert.Equal(t, map[string][]string{"chat/op": {"chart.png,notes.md"}}, sentTo(chs), "once, in one send, privately")
	s := chs["chat"].sends[0]
	assert.Equal(t, core.Message{Sender: "a", Kind: core.MessageContent, Format: core.FormatMarkdown, Text: "made this"}, s.m, "the agent's words, as its output")
}

func TestAChannelTheUserSetIsUsedAndItsGroupWithIt(t *testing.T) {
	l, id, chs := sendSetup(t)
	id.permission["alice"] = "team"
	where, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	require.NoError(t, err)
	assert.Equal(t, "group:team@team", where)
	assert.Equal(t, map[string][]string{"team/-5": {"chart.png"}}, sentTo(chs), "the group she chose")
}

func TestAGroupChannelThatIsMerelyTheFirstIsUsedPrivately(t *testing.T) {
	l, _, chs := sendSetup(t)
	l.SetScopes(map[string]Scope{"team": {Owner: "alice", Conversation: "-5"}, "bobdm": {Owner: "bob"}})
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"team/op": {"chart.png"}}, sentTo(chs), "her private conversation on the group channel's platform, not the group she did not choose")
}

func TestTheTurnsConversationComesFirst(t *testing.T) {
	l, _, chs := sendSetup(t)
	setOrigin(l, "a", "team", "-5")
	l.SetBindings([]Binding{{Agent: "a", Stream: StreamStdout, To: Dest{Kind: DestPrivate, Name: "alice", Channel: "chat"}}})
	require.NoError(t, l.Bind("a", "chat"))
	where, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	require.NoError(t, err)
	assert.Equal(t, "group:team@team", where)
	assert.Equal(t, map[string][]string{"team/-5": {"chart.png"}}, sentTo(chs))
}

func TestATurnFromSomeoneElsesChannelIsPassedOver(t *testing.T) {
	l, _, chs := sendSetup(t)
	setOrigin(l, "a", "bobdm", "pb")
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"chat/op": {"chart.png"}}, sentTo(chs), "never bob's")
}

func TestSomeoneElsesPrivateConversationOnTheUsersChannelIsPassedOver(t *testing.T) {
	l, _, chs := sendSetup(t)
	setOrigin(l, "a", "chat", "pb")
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"chat/op": {"chart.png"}}, sentTo(chs), "bob's own conversation is never where alice's files go")
}

func TestABoundChannelComesBeforeBindingsAndTheUsersChannel(t *testing.T) {
	l, _, chs := sendSetup(t)
	l.SetBindings([]Binding{{Agent: "a", Stream: StreamStdout, To: Dest{Kind: DestPrivate, Name: "alice", Channel: "chat"}}})
	require.NoError(t, l.Bind("a", "team"))
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"team/-5": {"chart.png"}}, sentTo(chs), "the channel bound as a whole: its group")
}

func TestAChannelBoundThatIsSomeoneElsesIsPassedOver(t *testing.T) {
	l, _, chs := sendSetup(t)
	require.NoError(t, l.Bind("a", "bobdm"))
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"chat/op": {"chart.png"}}, sentTo(chs))
}

func TestTheFirstStandingBindingOfTheUsersComesBeforeTheirChannel(t *testing.T) {
	l, _, chs := sendSetup(t)
	l.SetBindings([]Binding{
		{Agent: "a", Stream: StreamStderr, To: Dest{Kind: DestChannel, Name: "bobdm"}},
		{Agent: "b", Stream: StreamStdout, To: Dest{Kind: DestChannel, Name: "chat"}},
		{Agent: "a", Stream: StreamStdout, To: Dest{Kind: DestChannel, Name: "bobdm"}},
		{Agent: "a", Stream: StreamStdout, To: Dest{Kind: DestGroup, Name: "team"}},
		{Agent: "a", Stream: StreamStdout, To: Dest{Kind: DestChannel, Name: "chat"}},
	})
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"team/-5": {"chart.png"}}, sentTo(chs), "not stderr, not another agent's, not bob's: the first of hers")
}

func TestAPrivateChannelBoundAsAWholeIsTheUsersPrivateConversation(t *testing.T) {
	l, id, chs := sendSetup(t)
	id.permission["alice"] = "team"
	l.SetBindings([]Binding{{Agent: "a", Stream: StreamStdout, To: Dest{Kind: DestChannel, Name: "chat"}}})
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"chat/op": {"chart.png"}}, sentTo(chs))
}

func TestALogChannelNeverGetsAFile(t *testing.T) {
	l, _, chs := sendSetup(t)
	l.SetLogChannels(func() map[string]string { return map[string]string{"team": "a"} })
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"chat/op": {"chart.png"}}, sentTo(chs), "the log channel is the first binding, and is passed over")
}

func TestAChannelThatCannotCarryAFileIsPassedOver(t *testing.T) {
	l, _, chs := sendSetup(t)
	setOrigin(l, "a", "plain", "op2")
	l.SetBindings([]Binding{{Agent: "a", Stream: StreamStdout, To: Dest{Kind: DestChannel, Name: "plain"}}})
	where, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	require.NoError(t, err)
	assert.Equal(t, "private:alice@chat", where)
	assert.Equal(t, map[string][]string{"chat/op": {"chart.png"}}, sentTo(chs))
}

func TestAUsersOwnChannelThatCannotCarryAFileRefusesTheSend(t *testing.T) {
	l, id, chs := sendSetup(t)
	id.permission["alice"] = "plain"
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	assert.EqualError(t, err, `agent "a": its user alice has no conversation pao can send a file to`,
		"the one channel she is reached on, and no other of hers instead")
	assert.Empty(t, sentTo(chs))
}

func TestAGroupAReaderMayNotSeeIsPassedOver(t *testing.T) {
	l, _, chs := sendSetup(t)
	l.SetOperatorAccess(func(p core.Profile) bool { return p.Name != "a" })
	setOrigin(l, "a", "team", "-5")
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"chat/op": {"chart.png"}}, sentTo(chs), "her own private conversation instead")
}

func TestASendWithNowhereToGoIsRefused(t *testing.T) {
	l, _, chs := sendSetup(t)
	l.SetScopes(map[string]Scope{"bobdm": {Owner: "bob"}})
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	assert.EqualError(t, err, `agent "a": its user alice has no conversation pao can send a file to`)
	assert.Empty(t, sentTo(chs))
}

func TestAnAgentOfNoUserIsRefused(t *testing.T) {
	l, _, chs := sendSetup(t)
	_, err := l.SendFiles(context.Background(), "c", "", []outfile.File{chart})
	assert.EqualError(t, err, `agent "c" has no user to send a file to`)
	assert.Empty(t, sentTo(chs))
}

func TestFilesAreRefusedBeforeAnythingIsSent(t *testing.T) {
	zip := outfile.New("x.zip", []byte("PK\x03\x04"))
	big := outfile.New("big.pdf", append([]byte("%PDF-1.7\n"), make([]byte, 20<<20)...))
	for name, c := range map[string]struct {
		files []outfile.File
		want  string
	}{
		"none":      {nil, "no file to send"},
		"too many":  {[]outfile.File{chart, chart, chart, chart, chart, chart}, "6 files, more than the 5 one send takes"},
		"a type":    {[]outfile.File{chart, zip}, "x.zip: it is application/zip, which this node does not send"},
		"too large": {[]outfile.File{chart, big}, "big.pdf: it is 20.1 MB, more than the 20 MB this node sends"},
	} {
		t.Run(name, func(t *testing.T) {
			l, _, chs := sendSetup(t)
			_, err := l.SendFiles(context.Background(), "a", "", c.files)
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.want)
			assert.Empty(t, sentTo(chs))
		})
	}
}

func TestEmptyFileIsSent(t *testing.T) {
	l, _, chs := sendSetup(t)
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{outfile.New("e.txt", nil)})
	require.NoError(t, err, "an empty file is text")
	assert.Len(t, sentTo(chs), 1)
}

func TestTheNodesLimitsHold(t *testing.T) {
	l, _, chs := sendSetup(t)
	l.SetOutboundFiles(config.OutboundFiles{MaxPerCall: 1, Types: []string{"application/zip"}})
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	assert.ErrorContains(t, err, "chart.png: it is image/png, which this node does not send")
	_, err = l.SendFiles(context.Background(), "a", "", []outfile.File{outfile.New("a.zip", []byte("PK\x03\x04")), outfile.New("b.zip", []byte("PK\x03\x04"))})
	assert.ErrorContains(t, err, "2 files, more than the 1 one send takes")
	_, err = l.SendFiles(context.Background(), "a", "", []outfile.File{outfile.New("a.zip", []byte("PK\x03\x04"))})
	require.NoError(t, err)
	assert.Len(t, sentTo(chs), 1)
}

func TestAPhotoPastAPhotosLimitGoesAsADocument(t *testing.T) {
	l, _, chs := sendSetup(t)
	l.SetOutboundFiles(config.OutboundFiles{MaxMB: map[string]int{config.FileKindPhoto: 1, config.FileKindDocument: 2}})
	photo := outfile.New("big.png", append(append([]byte{}, pngData...), make([]byte, 1<<20)...))
	require.Equal(t, config.FileKindPhoto, photo.Kind)
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{photo, chart})
	require.NoError(t, err)
	got := chs["chat"].sends[0].files
	assert.Equal(t, config.FileKindDocument, got[0].Kind, "too large for a photo, not for a document")
	assert.Equal(t, config.FileKindPhoto, got[1].Kind, "within its kind's limit: as itself")
	assert.Equal(t, int64(2<<20), got[1].DocumentLimit, "each carries the document limit in effect, should the channel refuse its kind")

	atLimit := outfile.New("full.png", append(append([]byte{}, pngData...), make([]byte, 1<<20-len(pngData))...))
	require.Len(t, atLimit.Data, 1<<20)
	_, err = l.SendFiles(context.Background(), "a", "", []outfile.File{atLimit})
	require.NoError(t, err)
	assert.Equal(t, config.FileKindPhoto, chs["chat"].sends[1].files[0].Kind, "at its kind's limit: still itself")

	huge := outfile.New("huge.png", append(append([]byte{}, pngData...), make([]byte, 2<<20)...))
	_, err = l.SendFiles(context.Background(), "a", "", []outfile.File{huge})
	assert.ErrorContains(t, err, "huge.png: it is 2.1 MB, more than the 2 MB this node sends", "the limit a document has, the largest it could go as")
}

func TestAFileWithinTheChannelsOwnLimitOnly(t *testing.T) {
	l, _, chs := sendSetup(t)
	chs["chat"].limit = 1 << 20
	big := outfile.New("big.pdf", append([]byte("%PDF-1.7\n"), make([]byte, 1<<20)...))
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{big})
	assert.ErrorContains(t, err, "more than the 1 MB this channel carries")
	assert.Empty(t, sentTo(chs))
}

func TestASendIsRecordedInTheAgentsScopeWithEachFile(t *testing.T) {
	l, _, _ := sendSetup(t)
	_, err := l.SendFiles(context.Background(), "a", "the chart", []outfile.File{chart, notes})
	require.NoError(t, err)
	m, err := l.store.Resolve("a", "sent to private:alice@chat")
	require.NoError(t, err)
	assert.Equal(t, "[sent to private:alice@chat: chart.png (image/png, 16 bytes), notes.md (text/markdown, 8 bytes)]\nthe chart", m.Text)
	assert.Equal(t, "a", m.Sender)
	_, err = l.store.Resolve("b", "sent to private:alice@chat")
	assert.Error(t, err, "in a's scope alone")
}

func TestAFailedSendIsAnErrorAndNotRecorded(t *testing.T) {
	l, _, chs := sendSetup(t)
	chs["chat"].fail = errors.New("blocked")
	_, err := l.SendFiles(context.Background(), "a", "", []outfile.File{chart})
	assert.EqualError(t, err, `channel "chat": blocked`)
	_, err = l.store.Resolve("a", "sent to")
	assert.Error(t, err)
}
