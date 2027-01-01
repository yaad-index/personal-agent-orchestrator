package adminapi

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

func TestTriggerForbiddenStatus(t *testing.T) {
	require.Equal(t, http.StatusForbidden, triggerStatus(trigger.ErrForbidden))
}
