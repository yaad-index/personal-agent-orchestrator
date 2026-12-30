package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestALineOfPaosIsShownAsPaosMessagesAre(t *testing.T) {
	assert.Equal(t, "(pao): bee stopped", FromPao("bee stopped"))
	assert.Equal(t, Message{Sender: Pao, Text: "bee stopped"}.Shown(), FromPao("bee stopped"), "the same mark a routed message of pao's is shown with")
	assert.Empty(t, FromPao(""), "nothing to say is not marked")
}

func TestANoticeOfPaosCarriesItsLevelAndOnlyANoticeDoes(t *testing.T) {
	for level, want := range map[NoticeLevel]string{
		NoticeInfo:  "(pao)(info): a task was picked up",
		NoticeWarn:  "(pao)(warn): a task was picked up",
		NoticeError: "(pao)(error): a task was picked up",
	} {
		m := Message{Sender: Pao, Text: "a task was picked up", Notice: &Notice{Level: level}}
		assert.Equal(t, want, m.Shown(), level.String())
		assert.Equal(t, "(pao)("+level.String()+")", m.BoldMark(), "the mark a channel shows bold")
	}
	plain := Message{Sender: Pao, Text: "may bee run Bash?"}
	assert.Equal(t, "(pao): may bee run Bash?", plain.Shown(), "a message that is no notice has no level")
	assert.Empty(t, plain.BoldMark(), "and nothing bold")
	assert.Equal(t, "[bee]: hi", Message{Sender: "bee", Text: "hi"}.Shown(), "an agent's name is not pao's mark")
	assert.Empty(t, Message{Sender: "bee", Text: "hi", Notice: &Notice{}}.BoldMark())
	assert.Equal(t, "B: hi", Message{Sender: Pao, Label: "B:", Text: "hi", Notice: &Notice{}}.Shown(), "a label is shown in place of the mark")
	assert.Empty(t, Message{Sender: Pao, Label: "B:", Text: "hi", Notice: &Notice{}}.BoldMark())
}
