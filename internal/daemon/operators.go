package daemon

import (
	"context"

	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Keep node notices on the operator route (ADR-0081). Callers such as
// the budget monitor need no access to the broadcast route.
type operatorNotifier interface {
	NotifyOperators(context.Context, core.Message) (core.Message, error)
}

var _ operatorNotifier = (*comm.Layer)(nil)

func tellOperators(ctx context.Context, layer operatorNotifier, text string) error {
	_, err := layer.NotifyOperators(ctx, core.Message{Sender: core.Pao, Kind: core.MessageSystemEvent, Text: text})
	return err
}
