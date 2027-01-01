package daemon

import (
	"context"

	"github.com/yaad-index/personal-agent-orchestrator/internal/agenthandle"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// browserViews asks the server marked view for a link, by the agent's handle.
// An agent with no handle has used no per-agent server, so it has no browser:
// asking makes no handle for it.
type browserViews struct {
	handles   *agenthandle.Ledger
	upstreams *upstream.Catalog
}

func (b browserViews) Handle(agent string) (string, bool) { return b.handles.Kept(agent) }

func (b browserViews) ViewLink(ctx context.Context, handle string) (upstream.ViewLink, error) {
	return b.upstreams.ViewLink(ctx, handle)
}
