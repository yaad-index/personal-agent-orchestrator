package daemon

import (
	"context"
	"errors"
	"fmt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
)

// promptsAPI is the operator's view of the menus agents wait on
// (adminapi.PromptsAPI), answered as the choose command answers them.
type promptsAPI struct{ pending *prompt.Pending }

func (a promptsAPI) List() []apitypes.PromptQuestionJSON {
	var out []apitypes.PromptQuestionJSON
	for _, w := range a.pending.List() {
		out = append(out, apitypes.PromptQuestionJSON{ID: w.ID, Agent: w.Agent, Text: w.Text, Asked: w.Asked})
	}
	return out
}

func (a promptsAPI) Choose(ctx context.Context, id, choice string) error {
	c, ok := prompt.ParseChoice(choice)
	if !ok {
		return translated{apitypes.ErrBadRequest, fmt.Errorf(`choose an option by its number, "leave" or "stop", not %q`, choice)}
	}
	err := a.pending.Answer(ctx, id, c)
	switch {
	case errors.Is(err, prompt.ErrNoSuchQuestion):
		return translated{apitypes.ErrNotFound, err}
	case errors.Is(err, prompt.ErrChanged):
		return translated{apitypes.ErrConflict, err}
	case errors.Is(err, prompt.ErrNoOption):
		return translated{apitypes.ErrBadRequest, err}
	}
	return err
}
