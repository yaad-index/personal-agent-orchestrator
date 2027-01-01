package task

import (
	"errors"
	"fmt"
	"slices"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

// Keep the lookup classification for callers that use errors.Is without
// describing a rejected creation as a lookup of the new task.
type creationRefusal string

func (e creationRefusal) Error() string { return string(e) }
func (e creationRefusal) Unwrap() error { return ErrNotFound }

// A missing parent and a parent outside the caller's view must look alike.
// Only the operator can see underlying file errors.
func (s *Service) checkParent(who access.Subject, id string, visible func(access.Subject, Task) bool) error {
	if id == "" {
		return nil
	}
	parent, _, err := s.Store.Get(id)
	if err != nil && !errors.Is(err, ErrNotFound) && who.Kind == access.KindOperator {
		return fmt.Errorf("cannot read parent %q. Check its task file or omit parent: %w", id, err)
	}
	if err != nil || !visible(who, parent) {
		return creationRefusal(fmt.Sprintf("parent %q is not a task you can see. Choose a visible task ID or omit parent", id))
	}
	return nil
}

// Check the same carried tags for both authorization and its explanation.
func (s *Service) checkCreationTags(who access.Subject, tags []string) error {
	if who.Kind == access.KindOperator || len(tags) == 0 {
		return nil
	}
	var carried []string
	if s.Carries != nil {
		carried = s.Carries(who.Name)
	}
	holder := access.Holder{Policy: s.TagPolicy, Auth: s.Auth, Carries: func(string) []string { return carried }}
	tag, missing := holder.Unheld(who, access.Route, tags)
	if !missing {
		return nil
	}
	if who.Kind == access.KindPerson {
		return creationRefusal(fmt.Sprintf("owner %s does not hold tag %q. Add it to the person record or use a tag the owner holds", who, tag))
	}
	why := "it lacks a route grant for that tag"
	if !slices.Contains(carried, tag) {
		why = "it does not carry that tag"
	}
	return creationRefusal(fmt.Sprintf("owner %s does not hold tag %q because %s. Use a tag the owner carries and may route to", who, tag, why))
}

func (s *Service) restricted(who access.Subject, tags []string) (string, bool) {
	if who.Kind == access.KindAgent {
		who, _ = access.ParseSubject(s.agentOwner(who.Name))
	}
	if who.Kind == access.KindOperator {
		return "", false
	}
	return s.TagPolicy.Restricted(who.Name, tags)
}
