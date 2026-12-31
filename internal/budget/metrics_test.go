package budget

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
)

func TestFailedReadsAreCountedByAccountAndKind(t *testing.T) {
	const account = "metrics-test-read"
	failed := metrics.BudgetEvents.Value(account, EventReadFailed)
	retrying := metrics.BudgetEvents.Value(account, EventReadRetrying)
	b := New(nil, nil)
	b.record(account, fig(80, 60), nil)
	b.record(account, Figure{}, errors.New("refused (HTTP 401)"))
	b.record(account, Figure{}, &TransientError{Err: errors.New("429")})
	b.record(account, Figure{}, &TransientError{Err: errors.New("429")})
	assert.Equal(t, 1.0, metrics.BudgetEvents.Value(account, EventReadFailed)-failed)
	assert.Equal(t, 2.0, metrics.BudgetEvents.Value(account, EventReadRetrying)-retrying)
}
