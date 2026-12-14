package gateway

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
)

const viewLink = "http://view.example:6080/v/0123456789abcdef/"

func TestAPrivateReplyAskedForInAGroupChannelGoesToTheSenderAlone(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	s.people["42"] = true
	h.set(comm.ChannelResult{Reply: "vault's browser:\n" + viewLink, Private: true}, nil)
	start(t, s, h)
	s.push(inGuild(msg("1", "300", "42", "/pao browser vault")))
	posts := s.sentEventually(t, 1)
	time.Sleep(200 * time.Millisecond)
	require.Len(t, s.sent(), 1, "nothing is said in the group channel")
	assert.Equal(t, "742", posts[0].Channel)
	assert.Contains(t, posts[0].content(), viewLink, "the link arrives as it was given")
}

func TestAPrivateReplyThatCannotReachTheSenderSaysSoWithoutIt(t *testing.T) {
	t.Parallel()
	s, h := newService(t), newHandler()
	s.dmStatus = 403
	h.set(comm.ChannelResult{Reply: "vault's browser:\n" + viewLink, Private: true}, nil)
	start(t, s, h)
	s.push(inGuild(msg("1", "300", "42", "/pao browser vault")))
	posts := s.sentEventually(t, 1)
	time.Sleep(200 * time.Millisecond)
	require.Len(t, s.sent(), 1)
	assert.Equal(t, "300", posts[0].Channel)
	assert.Equal(t, escape([]rune(replyNotSentPrivately)), posts[0].content())
	assert.NotContains(t, posts[0].content(), "view.example")
}
