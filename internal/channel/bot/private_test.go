package bot

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const viewLink = "http://view.example:6080/v/0123456789abcdef/"

var privateLink = comm.ChannelResult{Reply: "vault's browser:\n" + viewLink, Private: true}

func TestAPrivateReplyAskedForInAGroupGoesToTheSendersPrivateChatAlone(t *testing.T) {
	s, h := newServer(t), &handler{res: privateLink}
	start(t, s, h, nil)
	s.queue(grp(1, 1, 900, -500, "/pao browser vault"))
	waitFor(t, func() bool { return len(s.snapshot(&s.sent)) == 1 }, "the reply is sent")
	time.Sleep(100 * time.Millisecond)
	sent := s.snapshot(&s.sent)
	require.Len(t, sent, 1, "nothing is said in the group")
	assert.Equal(t, "900", sent[0]["chat_id"], "to the sender, not the group")
	assert.Equal(t, core.FromPao(privateLink.Reply), sent[0]["text"])
	assert.JSONEq(t, `{"is_disabled":true}`, sent[0]["link_preview_options"], "the service is not made to fetch the link")
	assert.Empty(t, sent[0]["entities"])
}

func TestAPrivateReplyAskedForPrivatelyIsSentThere(t *testing.T) {
	s, h := newServer(t), &handler{res: privateLink}
	start(t, s, h, nil)
	s.queue(priv(1, 1, 42, "/pao browser vault"))
	waitFor(t, func() bool { return len(s.snapshot(&s.sent)) == 1 }, "the reply is sent")
	assert.Equal(t, "42", s.snapshot(&s.sent)[0]["chat_id"])
	assert.Equal(t, core.FromPao(privateLink.Reply), s.snapshot(&s.sent)[0]["text"])
}

func TestAPrivateReplyThatCannotReachTheSenderIsSaidInTheGroupWithoutIt(t *testing.T) {
	s, h := newServer(t), &handler{res: privateLink}
	s.failSend[900] = true
	start(t, s, h, nil)
	s.queue(grp(1, 1, 900, -500, "/pao browser vault"))
	waitFor(t, func() bool { return len(s.snapshot(&s.sent)) == 1 }, "the group is told")
	m := s.snapshot(&s.sent)[0]
	assert.Equal(t, "-500", m["chat_id"])
	assert.Equal(t, core.FromPao(replyNotSentPrivately), m["text"])
	assert.NotContains(t, m["text"], viewLink)
}

func TestAPressForAPrivateReplySendsItToThePressersPrivateChat(t *testing.T) {
	s, h := newServer(t), &handler{res: privateLink}
	start(t, s, h, nil)
	s.queue(press(1, "cb1", 42, -500, "supergroup", 101, "/pao browser vault"))
	waitFor(t, func() bool { return len(s.snapshot(&s.answers)) == 1 }, "the press is answered")
	sent := s.snapshot(&s.sent)
	require.Len(t, sent, 1)
	assert.Equal(t, "42", sent[0]["chat_id"])
	assert.Equal(t, core.FromPao(pressAnsweredPrivately), s.snapshot(&s.answers)[0]["text"])
}

func TestAPressWhosePrivateReplyCannotBeSentSaysSoWithoutIt(t *testing.T) {
	s, h := newServer(t), &handler{res: privateLink}
	s.failSend[42] = true
	start(t, s, h, nil)
	s.queue(press(1, "cb1", 42, -500, "supergroup", 101, "/pao browser vault"))
	waitFor(t, func() bool { return len(s.snapshot(&s.answers)) == 1 }, "the press is answered")
	assert.Equal(t, core.FromPao(replyNotSentPrivately), s.snapshot(&s.answers)[0]["text"])
	assert.Empty(t, s.snapshot(&s.sent))
}
