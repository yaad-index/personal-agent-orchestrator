package proxy

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
)

func TestEveryRefusalReasonIsASampleBeforeItCounts(t *testing.T) {
	var b strings.Builder
	require.NoError(t, metrics.Write(&b, []metrics.Family{metrics.EgressRefused.Family()}))
	for _, reason := range []string{refusedHost, refusedPlaceholder} {
		assert.Contains(t, b.String(), `pao_egress_refused_total{reason="`+reason+`"} `)
	}
}
