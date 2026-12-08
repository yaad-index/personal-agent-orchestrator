package daemon

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
)

func TestTheNodesOwnerIsAddedAsItsOperatorOnceAndNeverChangedAfter(t *testing.T) {
	ids, err := identity.Open(filepath.Join(t.TempDir(), "identity.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ids.Close() })

	require.NoError(t, ensureOwner(ids, ""), "no owner, nothing to add")
	subs, err := ids.Subjects()
	require.NoError(t, err)
	assert.Empty(t, subs)

	require.NoError(t, ensureOwner(ids, "alice"))
	assert.True(t, ids.IsOperator("alice"), "a fresh node's owner is its operator")

	require.NoError(t, ids.SetOperator("alice", false))
	require.NoError(t, ensureOwner(ids, "alice"), "the next start")
	assert.False(t, ids.IsOperator("alice"), "the operator's own change stands: an existing person is left as they are")

	assert.Error(t, ensureOwner(ids, "Not Valid"), "a name that is no person's stops the start")
}
