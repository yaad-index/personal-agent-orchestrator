package claudecode

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func read(line string) (core.ContextReading, bool) { return ContextReader{}.Read([]byte(line)) }

func TestTheContextInUseIsTheLastRequestsInputSide(t *testing.T) {
	// The shape of a real record, cut to what the reader looks at and a field
	// beside it.
	r, ok := read(`{"type":"assistant","isSidechain":false,"message":{"role":"assistant","stop_reason":"tool_use","usage":{"input_tokens":2,"cache_creation_input_tokens":274,"cache_read_input_tokens":130453,"output_tokens":1623}}}`)
	assert.True(t, ok)
	assert.Equal(t, core.ContextReading{Tokens: 2 + 274 + 130453}, r, "output is not context the request was given, and a tool call does not end the turn")

	r, ok = read(`{"type":"assistant","message":{"stop_reason":"end_turn","usage":{"input_tokens":10,"cache_read_input_tokens":90}}}`)
	assert.True(t, ok)
	assert.Equal(t, core.ContextReading{Tokens: 100, TurnEnded: true}, r)

	r, ok = read(`{"type":"assistant","message":{"stop_reason":"max_tokens","usage":{"input_tokens":10}}}`)
	assert.True(t, ok)
	assert.True(t, r.TurnEnded, "any stop but a tool call ends the turn")
}

func TestACompactionIsReadWithTheContextItLeft(t *testing.T) {
	r, ok := read(`{"type":"system","subtype":"compact_boundary","content":"Conversation compacted","compactMetadata":{"trigger":"manual","preTokens":148476,"postTokens":8992}}`)
	assert.True(t, ok)
	assert.Equal(t, core.ContextReading{Tokens: 8992, Compacted: true}, r)

	r, ok = read(`{"type":"system","subtype":"compact_boundary"}`)
	assert.True(t, ok)
	assert.Equal(t, core.ContextReading{Compacted: true}, r, "a compaction the backend does not size still counts")
}

func TestALineThatSaysNothingOfTheContextIsNoReading(t *testing.T) {
	for name, line := range map[string]string{
		"a subagent's turn":     `{"type":"assistant","isSidechain":true,"message":{"stop_reason":"end_turn","usage":{"input_tokens":5000}}}`,
		"a turn no model took":  `{"type":"assistant","message":{"stop_reason":"stop_sequence","usage":{"input_tokens":0,"output_tokens":0}}}`,
		"no usage":              `{"type":"assistant","message":{"role":"assistant","content":"hi"}}`,
		"the human's turn":      `{"type":"user","message":{"role":"user","content":"hi","usage":{"input_tokens":5}}}`,
		"another system record": `{"type":"system","subtype":"api_error","compactMetadata":{"postTokens":1}}`,
		"not json":              `{"type":`,
	} {
		_, ok := read(line)
		assert.False(t, ok, name)
	}
}
