package daemon

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// A rule for a removed exec tool is dropped whatever its scope, and may carry
// no command: reporting it at start names the tool and does not read a
// command it lacks (#405).
func TestDroppedRulesAreReportedWithoutACommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	require.NoError(t, os.WriteFile(path, []byte(`[
		{"tool":"pao.exec__old","effect":"allow","source":"operator","scope":"future"},
		{"tool":"Bash","effect":"allow","source":"operator","command":{"binary":"make"},"scope":"future"}
	]`), 0o600))
	p, err := gate.LoadPolicy(path)
	require.NoError(t, err)
	require.Len(t, p.Dropped, 2)

	logs := &lockedBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	require.NotPanics(t, func() { reportDropped(p.Dropped) })
	out := logs.String()
	assert.Contains(t, out, `msg="dropped a remembered approval for a removed exec tool" tool=pao.exec__old`)
	assert.Contains(t, out, `msg="dropped a remembered approval with a scope this pao does not know" tool=Bash binary=make scope=future`)
}
