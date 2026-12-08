package daemon

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
)

// ownerMaker adds a person flagged operator.
type ownerMaker interface {
	AddOperator(name string) error
}

// ensureOwner makes the node's owner a person and its operator when the node
// starts and no person of that name exists yet (ADR-0082 point 1). A person who
// already exists is left as they are, operator or not: the flag is the
// operator's to change after that.
func ensureOwner(ids ownerMaker, owner string) error {
	if owner == "" {
		return nil
	}
	switch err := ids.AddOperator(owner); {
	case errors.Is(err, identity.ErrSubjectExists):
		return nil
	case err != nil:
		return fmt.Errorf("adding the node's owner %q as its operator: %w", owner, err)
	}
	slog.Info("the node's owner was added as a person and made its operator", "owner", owner)
	return nil
}
