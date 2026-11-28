package task

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

func TestADenyRuleRefusesTheOperatorsRequestAndOnlyThatOne(t *testing.T) {
	s, _ := service(t, opGrants("r", "secret"))
	pol, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy.json"),
		gate.Rule{Tool: ActionCreate, Match: `"tags":"secret"`, Effect: gate.EffectDeny})
	require.NoError(t, err)
	// No asker: the operator is never asked, so a question would fail the test.
	s.Gate = &gate.Gate{Policy: pol}

	_, err = s.Create(context.Background(), access.Operator, newTask("secret"))
	require.ErrorIs(t, err, ErrDenied)
	assert.Contains(t, err.Error(), "denied by policy")

	tk, err := s.Create(context.Background(), access.Operator, newTask("r"))
	require.NoError(t, err, "a request no deny matches goes through unasked, as before")
	assert.Equal(t, "operator", tk.Owner)
}

func TestWithNoGateTheOperatorIsRefusedNothing(t *testing.T) {
	s, _ := service(t, opGrants("r"))
	s.Gate = nil
	_, err := s.Create(context.Background(), access.Operator, newTask("r"))
	require.NoError(t, err)
}
