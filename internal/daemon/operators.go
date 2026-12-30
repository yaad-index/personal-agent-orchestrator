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

// agentNotice is a notice of kind about agent.
func agentNotice(kind, agent string) *core.Notice {
	n := core.NewNotice(kind)
	n.Agent = agent
	return n
}

// tellOperators tells the operators pao's notice n (ADR-0148): each keeps it
// in their operational folder, and their chat is shown it at or above their
// chat level. A nil n is a node notice, info.
func tellOperators(ctx context.Context, layer operatorNotifier, n *core.Notice, text string) error {
	if n == nil {
		n = core.NewNotice(core.NoticeNode)
	}
	_, err := layer.NotifyOperators(ctx, core.Message{Sender: core.Pao, Kind: core.MessageSystemEvent, Text: text, Notice: n})
	return err
}
