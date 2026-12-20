package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// question is a gate question with its three actions, as pao asks it.
func question(id string) core.Message {
	return core.Message{ID: id, Sender: "pao", Kind: core.MessageSystemEvent, Text: "agent wants to run x\nanswer: /pao allow " + id, Actions: []core.Action{
		{Label: "ALLOW", Command: "/pao allow " + id},
		{Label: "ALWAYS", Command: "/pao always " + id},
		{Label: "DENY", Command: "/pao deny " + id},
	}}
}

// rows reads a posted message's buttons as rows of (label, command).
func rows(t *testing.T, body map[string]any) [][][2]string {
	t.Helper()
	cs, _ := body["components"].([]any)
	var out [][][2]string
	for _, c := range cs {
		row := c.(map[string]any)
		require.EqualValues(t, 1, row["type"], "a row")
		var bs [][2]string
		for _, b := range row["components"].([]any) {
			bm := b.(map[string]any)
			require.EqualValues(t, 2, bm["type"], "a button")
			bs = append(bs, [2]string{bm["label"].(string), bm["custom_id"].(string)})
		}
		out = append(out, bs)
	}
	return out
}

func TestAMessagesActionsAreButtonsUnderItsLastPiece(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.recipients = []string{"300"}
	a := start(t, s, h)
	m := question("q1")
	m.Text = strings.Repeat("word ", 500) + "\nanswer: /pao allow q1"
	require.NoError(t, a.Channels()[0].Send(context.Background(), m))
	posts := s.sent()
	require.Greater(t, len(posts), 1)
	for _, p := range posts[:len(posts)-1] {
		assert.Nil(t, p.Body["components"], "buttons go under the last piece only")
	}
	assert.Equal(t, [][][2]string{{{"ALLOW", "/pao allow q1"}, {"ALWAYS", "/pao always q1"}, {"DENY", "/pao deny q1"}}}, rows(t, posts[len(posts)-1].Body))
}

func TestOnlyActionsThatFitGetButtonsAndTheRestStayTypedCommands(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.recipients = []string{"300"}
	a := start(t, s, h)
	var acts []core.Action
	acts = append(acts,
		core.Action{Label: "", Command: "/pao no label"},
		core.Action{Label: "too long", Command: "/pao " + strings.Repeat("y", 96)},
		core.Action{Label: strings.Repeat("L", 90), Command: "/pao " + strings.Repeat("z", 95)},
	)
	for i := range 27 {
		acts = append(acts, core.Action{Label: fmt.Sprint("b", i), Command: fmt.Sprint("/pao x ", i)})
	}
	require.NoError(t, a.Channels()[0].Send(context.Background(), core.Message{ID: "m", Sender: "pao", Text: "pick", Actions: acts}))
	rs := rows(t, s.sent()[0].Body)
	require.Len(t, rs, 5)
	var all [][2]string
	for _, r := range rs {
		assert.LessOrEqual(t, len(r), 5)
		all = append(all, r...)
	}
	require.Len(t, all, 25)
	assert.Equal(t, strings.Repeat("L", 80), all[0][0], "a label is cut to what a button shows")
	assert.Equal(t, "/pao "+strings.Repeat("z", 95), all[0][1], "a command of exactly the limit fits")
	assert.Equal(t, "/pao x 23", all[24][1])

	require.NoError(t, a.Channels()[0].Send(context.Background(), core.Message{ID: "m2", Sender: "pao", Text: "none", Actions: acts[:2]}))
	assert.Nil(t, s.sent()[1].Body["components"], "no button, no rows")
}

func TestAPressIsTheCommandItCarriesFromThePresserAndOnlyThePresserSeesTheAnswer(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.set(comm.ChannelResult{Reply: "allowed *once*"}, nil)
	start(t, s, h)
	s.pushPress("42", "71", "50", "/pao allow q1", false)
	h.wait(t, 1)
	in := h.inbound()[0]
	assert.True(t, in.Press)
	assert.Equal(t, "42", in.Sender)
	assert.Equal(t, "Person 42 @u42", in.SenderName)
	assert.Equal(t, "/pao allow q1", in.Text)
	assert.Equal(t, "71:50", in.Pressed)
	assert.False(t, in.Group)
	assert.False(t, in.Registration)

	require.Eventually(t, func() bool { return len(s.said()) >= 2 }, 5e9, 1e7)
	said := s.said()
	assert.Equal(t, "POST", said[0].Method)
	assert.Equal(t, "/interactions/800/PRESS-TOKEN/callback", said[0].Path, "acknowledged first")
	assert.EqualValues(t, 5, said[0].Body["type"], "as an answer still to come")
	assert.EqualValues(t, 1<<6, said[0].Body["data"].(map[string]any)["flags"], "that only the presser sees")
	assert.Equal(t, "PATCH", said[1].Method)
	assert.Equal(t, "/webhooks/"+selfID+"/PRESS-TOKEN/messages/@original", said[1].Path)
	assert.Equal(t, `\[pao\]: allowed \*once\*`, said[1].content(), "marked as pao's")
	assert.Equal(t, map[string]any{"parse": []any{}, "roles": nil, "users": nil, "replied_user": false}, said[1].Body["allowed_mentions"])
}

func TestAPressInAGroupChannelNamesItsConversation(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.set(comm.ChannelResult{Reply: "ok"}, nil)
	start(t, s, h)
	s.pushPress("42", "300", "51", "/pao deny q1", true)
	h.wait(t, 1)
	in := h.inbound()[0]
	assert.True(t, in.Group)
	assert.Equal(t, "300", in.Conversation)
	assert.Equal(t, "42", in.Sender, "the member who pressed")
	assert.Equal(t, "300:51", in.Pressed)
}

func TestAPressWithNothingToSayTakesItsAcknowledgementBack(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	start(t, s, h)
	h.set(comm.ChannelResult{Reply: "never"}, comm.ErrRecord)
	s.pushPress("42", "71", "50", "/pao allow q1", false)
	h.wait(t, 1)
	require.Eventually(t, func() bool { return len(s.said()) >= 2 }, 5e9, 1e7)
	assert.Equal(t, "DELETE", s.said()[1].Method)
}

func TestAPressByABotDecidesNothing(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.set(comm.ChannelResult{Reply: "allowed"}, nil)
	start(t, s, h)
	s.mu.Lock()
	s.botPresser = true
	s.mu.Unlock()
	s.pushPress("77", "71", "50", "/pao allow q1", false)
	require.Eventually(t, func() bool { return len(s.said()) >= 2 }, 5e9, 1e7)
	assert.Equal(t, "DELETE", s.said()[1].Method, "acknowledged, then taken back")
	assert.Empty(t, h.inbound(), "never handed to the layer")
}

func TestARefusedPressSaysWhyAndAFilePressSendsTheFileToThePresserAlone(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	start(t, s, h)
	h.set(comm.ChannelResult{}, errors.New("only an operator answers"))
	s.pushPress("42", "71", "50", "/pao allow q1", false)
	require.Eventually(t, func() bool { return len(s.said()) >= 2 }, 5e9, 1e7)
	h.set(comm.ChannelResult{File: &command.File{Name: "a", Data: []byte("x")}}, nil)
	s.pushPress("42", "71", "50", "/pao file notes a", false)
	require.Eventually(t, func() bool { return len(s.said()) >= 4 }, 5e9, 1e7)
	said := s.said()
	assert.Equal(t, paoSays("only an operator answers"), said[1].content())
	assert.Equal(t, "PATCH", said[3].Method, "the file is written into the answer only the presser sees")
	assert.Equal(t, []upload{{Name: "a", Data: "x"}}, said[3].Files)

	h.set(comm.ChannelResult{File: &command.File{Name: "big", Data: make([]byte, maxDocument+1)}}, nil)
	s.pushPress("42", "71", "50", "/pao file notes big", false)
	require.Eventually(t, func() bool { return len(s.said()) >= 6 }, 5e9, 1e7)
	assert.Equal(t, paoSays("the file could not be sent: "+errFileTooLarge.Error()), s.said()[5].content())
	assert.Empty(t, s.said()[5].Files)
}

func TestALongAnswerToAPressGoesOnInMoreMessagesOnlyThePresserSees(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.set(comm.ChannelResult{Reply: strings.Repeat("agent list line\n", 300)}, nil)
	start(t, s, h)
	s.pushPress("42", "71", "50", "/pao agents", false)
	require.Eventually(t, func() bool { return len(s.said()) >= 4 }, 5e9, 1e7)
	said := s.said()
	assert.Equal(t, "PATCH", said[1].Method)
	for _, c := range said[2:] {
		assert.Equal(t, "POST", c.Method)
		assert.Equal(t, "/webhooks/"+selfID+"/PRESS-TOKEN", c.Path)
		assert.EqualValues(t, 1<<6, c.Body["flags"])
		assert.LessOrEqual(t, units(c.content()), DefaultMessageLimit)
	}
}

func TestASettledQuestionsButtonsAreClosedWithItsOutcome(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	h.recipients = []string{"300", "301"}
	a := start(t, s, h)
	a.mu.Lock()
	a.channel["301"] = true
	a.channel["300"] = true
	a.mu.Unlock()
	f := a.Channels()[0].(*Face)
	require.NoError(t, f.Send(context.Background(), question("q1")))
	require.NoError(t, f.CloseActions(context.Background(), "q1", "allowed by alice"))
	edits := s.changed()
	require.Len(t, edits, 2, "every copy")
	assert.Equal(t, "/channels/300/messages/1001", edits[0].Path)
	assert.Equal(t, "/channels/301/messages/1002", edits[1].Path)
	assert.Equal(t, []any{}, edits[0].Body["components"], "the buttons are gone")
	assert.True(t, strings.HasSuffix(edits[0].content(), "\n\n— allowed by alice"), edits[0].content())
	assert.True(t, strings.HasPrefix(edits[0].content(), escape([]rune(question("q1").Shown()))))

	require.NoError(t, f.CloseActions(context.Background(), "q1", "again"))
	require.NoError(t, f.CloseActions(context.Background(), "never-shown", "x"))
	assert.Len(t, s.changed(), 2, "closed once, and nothing for a message not shown")
}

func TestAButtonThatCannotBeClosedSaysWhy(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	s.failEdit = true
	h.recipients = []string{"300"}
	a := start(t, s, h)
	f := a.Channels()[0].(*Face)
	a.mu.Lock()
	a.channel["300"] = true
	a.mu.Unlock()
	require.NoError(t, f.Send(context.Background(), question("q1")))
	err := f.CloseActions(context.Background(), "q1", "denied")
	require.Error(t, err)
	assert.Equal(t, fmt.Sprintf("refused with status %d: Cannot edit a message authored by another user", http.StatusForbidden), err.Error())
}

func TestOnlyTheNewestQuestionsButtonsAreKeptForClosing(t *testing.T) {
	a := &Adapter{shown: map[string][]shown{}}
	for i := range maxShown + 1 {
		a.remember(fmt.Sprint("m", i), shown{id: 1})
	}
	a.remember("", shown{id: 1})
	assert.Len(t, a.shown, maxShown)
	assert.NotContains(t, a.shown, "m0", "the oldest is forgotten")
	assert.Contains(t, a.shown, fmt.Sprint("m", maxShown))
	assert.NotContains(t, a.shown, "", "a message without an id is not kept")
}

func TestAClosedQuestionTooLongForItsOutcomeIsCutAsPlainWords(t *testing.T) {
	text := strings.Repeat("**b** \\* ", 300)
	p := piece{text: text, plain: escape([]rune(text))}
	got := closed(p, "allowed", 200)
	assert.LessOrEqual(t, units(got), 200)
	assert.True(t, strings.HasSuffix(got, "…\n\n— allowed"), got)
	assert.False(t, strings.HasSuffix(strings.TrimSuffix(got, "…\n\n— allowed"), "\\"), "no escape is left dangling")

	short := piece{text: "**ok**", plain: "ok"}
	assert.Equal(t, "**ok**\n\n— allowed \\*now\\*", closed(short, "allowed *now*", 200), "a text that fits keeps its formatting, and the outcome is shown as it is")
}
