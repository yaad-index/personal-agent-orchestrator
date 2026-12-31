// Package apitypes defines shared API wire types and error sentinels.
package apitypes

import (
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// MessageJSON is a message as it appears on the stream.
type MessageJSON struct {
	ID     string    `json:"id"`
	Time   time.Time `json:"time"`
	Sender string    `json:"sender"`
	Kind   string    `json:"kind"`
	Text   string    `json:"text"`
	Reply  string    `json:"reply,omitempty"`
	// Label, when set, is shown before the text in place of the sender's name.
	Label string `json:"label,omitempty"`
	// Notice, on pao's own notice, is its level by name: info, warn or error.
	// It is absent on every other message, so an info notice is told apart
	// from a message that is no notice (#1052).
	Notice string `json:"notice,omitempty"`
}

// Message is the message j carries, as a client shows it: its sender, text
// and label, and for a notice its level. A level this build does not know
// leaves the message no notice.
func (j MessageJSON) Message() core.Message {
	m := core.Message{ID: j.ID, Time: j.Time, Sender: j.Sender, Kind: core.MessageKind(j.Kind), Text: j.Text, Reply: j.Reply, Label: j.Label}
	if j.Notice != "" {
		if l, err := core.ParseNoticeLevel(j.Notice); err == nil {
			m.Notice = &core.Notice{Level: l}
		}
	}
	return m
}
