//go:build contract && spike

package daemon

import (
	"context"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// RunContract exercises the normal daemon lifecycle with a trial adapter.
// The production entry point always supplies the built-in table.
func RunContract(ctx context.Context, cfg *config.Config, token string, opts Options, drivers backend.Table) error {
	return run(ctx, cfg, token, opts, drivers)
}
