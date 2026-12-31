package local

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func TestSlowStreamIsDroppedWithoutBlockingSend(t *testing.T) {
	s := New(nil)
	slow := make(chan core.Message, subscriberBuf)
	s.mu.Lock()
	s.subs[slow] = struct{}{}
	s.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range subscriberBuf + 5 {
			_ = s.Send(context.Background(), core.Message{ID: "m"})
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Send blocked on a slow stream")
	}

	s.mu.Lock()
	_, still := s.subs[slow]
	s.mu.Unlock()
	assert.False(t, still, "the slow stream is dropped")
}
