package daemon

import (
	"context"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/rejected"
)

// rejectedAPI is the operator's reading of the rejected-inbound record
// (adminapi.RejectedAPI). It only lists.
type rejectedAPI struct{ s *rejected.Store }

func (a rejectedAPI) Rejected(context.Context) ([]apitypes.RejectedJSON, error) {
	es, err := a.s.List()
	out := make([]apitypes.RejectedJSON, 0, len(es))
	for _, e := range es {
		out = append(out, apitypes.RejectedJSON{Channel: e.Channel, Sender: e.Sender, Name: e.Name, Kind: string(e.Kind), Reason: e.Reason,
			First: e.First, Last: e.Last, Count: e.Count, Payload: e.Payload})
	}
	return out, err
}
