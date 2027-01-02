// Package answers is how a caller answers what waits on them (#1142): the
// gate's questions, a task waiting to be accepted, and the menus agents wait
// on. Who may answer which is decided here and in the pending stores it
// drives, so the chat commands and the admin API both call this and check
// nothing themselves.
package answers

import (
	"context"
	"errors"
	"fmt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// Gate is the gate's questions waiting. It answers one only for the admin or,
// where the question is not about policy, the asking agent's owner.
type Gate interface {
	Answer(who access.Subject, id string, ans gate.Answer) error
}

// Waiting lists the gate's questions a subject may still answer.
type Waiting interface {
	ListFor(who access.Subject) []gate.Waiting
}

// Service is the answers feature.
type Service struct {
	Gate Gate
	// Waiting lists the gate's questions; nil lists none.
	Waiting Waiting
	// Tasks settles a task waiting to be accepted; nil settles none.
	Tasks *TaskAcceptance
	// Menus holds the menu questions agents wait on; nil holds none.
	Menus *prompt.Pending
}

// Answer answers one of the gate's questions for c.
func (s Service) Answer(_ context.Context, c reach.Caller, id string, ans gate.Answer) error {
	if s.Gate == nil {
		return fmt.Errorf("%w: %s", gate.ErrNoSuchQuestion, id)
	}
	return s.Gate.Answer(c.Subject(), id, ans)
}

// Questions lists the gate's questions waiting that c may answer, oldest
// first: the admin's for the admin, and for a person those about their own
// agents that the gate puts to them (ADR-0160, ADR-0162).
func (s Service) Questions(c reach.Caller) []apitypes.QuestionJSON {
	out := []apitypes.QuestionJSON{}
	if s.Waiting == nil {
		return out
	}
	for _, w := range s.Waiting.ListFor(c.Subject()) {
		out = append(out, apitypes.QuestionJSON{ID: w.ID, Agent: w.Agent, Tool: w.Tool, Text: w.Text, Asked: w.Asked, Binaries: w.Binaries})
	}
	return out
}

// Decide answers a gate question, or a task waiting to be accepted, for c:
// decision is "allow", "always" or "deny", and reason the rest of the answer:
// a denial's reason, or the scope an "always" remembers (ADR-0091).
func (s Service) Decide(ctx context.Context, c reach.Caller, id, decision, reason string) error {
	ans, ok := gate.ParseAnswer(decision, reason)
	if !ok {
		return fmt.Errorf(`decision must be "allow", "always" or "deny", not %q`, decision)
	}
	if s.Tasks != nil && task.ValidID(id) {
		if !c.Operator {
			return gate.ErrNoSuchQuestion
		}
		return s.Tasks.answer(ctx, c.Subject(), id, ans)
	}
	return s.Answer(ctx, c, id, ans)
}

// Prompts lists the menu questions agents wait on, for c: the admin's alone.
func (s Service) Prompts(c reach.Caller) []apitypes.PromptQuestionJSON {
	if !c.Operator || s.Menus == nil {
		return nil
	}
	var out []apitypes.PromptQuestionJSON
	for _, w := range s.Menus.List() {
		out = append(out, apitypes.PromptQuestionJSON{ID: w.ID, Agent: w.Agent, Text: w.Text, Asked: w.Asked})
	}
	return out
}

// Choose answers a menu an agent waits on, for c: choice is an option's
// number, "leave" or "stop". Menus are the admin's alone until a menu's
// answer can be tied to the agent's owner.
func (s Service) Choose(ctx context.Context, c reach.Caller, id, choice string) error {
	if !c.Operator {
		return apitypes.ErrForbidden
	}
	ch, ok := prompt.ParseChoice(choice)
	if !ok {
		return apitypes.Wrap(apitypes.ErrBadRequest, fmt.Errorf(`choose an option by its number, "leave" or "stop", not %q`, choice))
	}
	if s.Menus == nil {
		return apitypes.Wrap(apitypes.ErrNotFound, fmt.Errorf("%w: %s", prompt.ErrNoSuchQuestion, id))
	}
	err := s.Menus.Answer(ctx, id, ch)
	switch {
	case errors.Is(err, prompt.ErrNoSuchQuestion):
		return apitypes.Wrap(apitypes.ErrNotFound, err)
	case errors.Is(err, prompt.ErrChanged):
		return apitypes.Wrap(apitypes.ErrConflict, err)
	case errors.Is(err, prompt.ErrNoOption):
		return apitypes.Wrap(apitypes.ErrBadRequest, err)
	}
	return err
}
