package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestALineOfPaosIsShownAsPaosMessagesAre(t *testing.T) {
	assert.Equal(t, "[pao]: bee stopped", FromPao("bee stopped"))
	assert.Equal(t, Message{Sender: Pao, Text: "bee stopped"}.Shown(), FromPao("bee stopped"), "the same mark a routed message of pao's is shown with")
	assert.Empty(t, FromPao(""), "nothing to say is not marked")
}
