package daemon

import (
	"log/slog"

	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
)

// knownPeople is who may sign in to the user UI (ADR-0162): the people the
// admin added, read afresh, so removing a person signs them out at once.
type knownPeople struct{ ids *identity.Store }

func (k knownPeople) Known(name string) bool {
	subjects, err := k.ids.Subjects()
	if err != nil {
		slog.Warn("the people could not be read for a user UI sign-in", "error", err)
		return false
	}
	for _, s := range subjects {
		if s.Name == name {
			return true
		}
	}
	return false
}
