package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// The task itself holds the decision indefinitely. Keep only the chat
// receipt here so a UI or CLI decision can retire the same buttons.
type taskAcceptance struct {
	tasks *task.Service
	label func() string
	layer interface {
		AskOperators(context.Context, core.Message) (core.Message, error)
		RecordOperators(context.Context, core.Message)
		CloseActions(context.Context, string, string) error
	}
	receipts sync.Map // task ID -> chan string
}

func (a *taskAcceptance) record(t task.Task, kind, body string) {
	n := core.NewNotice(kind)
	n.Task, n.Title, n.Owner, n.Agent = t.ID, t.Title, t.Owner, t.Maker
	a.layer.RecordOperators(context.Background(), core.Message{Sender: core.Pao, Kind: core.MessageSystemEvent, Notice: n, Text: a.label() + " " + body})
}

func (a *taskAcceptance) Waiting(t task.Task, body string) {
	receipt := make(chan string, 1)
	a.receipts.Store(t.ID, receipt)
	a.record(t, core.NoticeTaskWaiting, body)
	allow, deny := "/pao allow "+t.ID, "/pao deny "+t.ID
	m := core.Message{Sender: core.Pao, Text: fmt.Sprintf("Accept task %q?\nMaker: %s · Tags: %v · Profile: %q\nRead: pao tasks show %s\n%s or %s", t.Title, t.Maker, t.Tags, t.Profile, t.ID, allow, deny),
		Actions: []core.Action{{Label: "Accept", Command: allow}, {Label: "Reject", Command: deny}}}
	go func() {
		// Bound only delivery. A failed send never decides the task.
		ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
		defer cancel()
		sent, err := a.layer.AskOperators(ctx, m)
		receipt <- sent.ID
		if err != nil {
			slog.Warn("could not deliver a task acceptance question", "task", t.ID, "error", err)
		}
	}()
}

func (a *taskAcceptance) Settled(t task.Task, outcome string) {
	r, ok := a.receipts.LoadAndDelete(t.ID)
	if !ok && (t.Maker == "" || t.Trigger != "") {
		return
	}
	kind := core.NoticeTaskCanceled
	if outcome == "accepted" {
		kind = core.NoticeTaskStatus
	}
	a.record(t, kind, fmt.Sprintf("Task %s (%s) %s.", t.ID, t.Title, outcome))
	if !ok {
		return
	}
	// An answer may beat the return of AskOperators.
	go func() {
		id := <-r.(chan string)
		if id == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
		defer cancel()
		if err := a.layer.CloseActions(ctx, id, outcome); err != nil {
			slog.Warn("could not close task acceptance buttons", "task", t.ID, "error", err)
		}
	}()
}

func (a *taskAcceptance) answer(ctx context.Context, id string, ans gate.Answer) error {
	t, _, err := a.tasks.Store.Get(id)
	if err != nil || ans.Remember || !t.AwaitsAcceptance || t.Maker == "" || t.Trigger != "" {
		return gate.ErrNoSuchQuestion
	}
	if ans.Allow {
		_, err := a.tasks.Accept(ctx, access.Operator, id)
		return err
	}
	_, err = a.tasks.Reject(ctx, access.Operator, id, ans.Reason)
	return err
}
