// Package catalog is what a caller may launch an agent with (#1143): the tags
// they hold and the profiles they may launch from. The admin is offered every
// tag and profile the node has; a person only their own tags and the profiles
// a launch of theirs would be allowed. The decision is made here, so the chat
// commands and the admin API both call this and check nothing themselves.
package catalog

import (
	"context"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

// Service is the catalog feature.
type Service struct {
	// Tags are every tag the node knows, as the admin is offered them.
	Tags func() ([]apitypes.TagJSON, error)
	// Profiles loads the profiles once and gives every one an agent can be
	// launched from, and which of them who may launch from, decided on that
	// same load: the launch's own decision (temp.Manager.LaunchableIn). The
	// profile listed is then the profile authorized, even when the profiles
	// change between two reads. A nil decision offers a person none.
	Profiles func(who access.Subject) ([]apitypes.LaunchProfileJSON, func(profile string) bool, error)
	// Policy says which tags a person holds, and who is an admin.
	Policy access.TagPolicy
}

// HeldTags are the tags c may give an agent: every tag the node knows for the
// admin, and for a person the tags their record gives them that they still
// hold, one the node does not know included (ADR-0068 point 3). A tag made
// admin-only while it is still on a person's record is not theirs to give
// (ADR-0160), so it is not offered.
func (s Service) HeldTags(_ context.Context, c reach.Caller) ([]apitypes.TagJSON, error) {
	var known []apitypes.TagJSON
	if s.Tags != nil {
		var err error
		if known, err = s.Tags(); err != nil {
			return nil, err
		}
	}
	if c.Operator {
		return known, nil
	}
	if c.Person == "" {
		return nil, reach.ErrNoPerson
	}
	if s.Policy.Person == nil {
		return []apitypes.TagJSON{}, nil
	}
	admin, held := s.Policy.Person(c.Person)
	if admin {
		return known, nil
	}
	out := []apitypes.TagJSON{}
	for _, t := range held {
		if !s.Policy.PersonHolds(false, held, t) {
			continue
		}
		tag := apitypes.TagJSON{Name: t, Held: true}
		if i := slices.IndexFunc(known, func(k apitypes.TagJSON) bool { return k.Name == t }); i >= 0 {
			tag = known[i]
			tag.Held = true
		}
		out = append(out, tag)
	}
	slices.SortFunc(out, func(a, b apitypes.TagJSON) int { return strings.Compare(a.Name, b.Name) })
	return slices.CompactFunc(out, func(a, b apitypes.TagJSON) bool { return a.Name == b.Name }), nil
}

// LaunchProfiles are the profiles c may launch from: every one for the admin,
// and for a person those a launch of theirs would be allowed, without what is
// the admin's to know of them (the account a profile uses).
func (s Service) LaunchProfiles(_ context.Context, c reach.Caller) ([]apitypes.LaunchProfileJSON, error) {
	if s.Profiles == nil {
		return []apitypes.LaunchProfileJSON{}, nil
	}
	if !c.Operator && c.Person == "" {
		return nil, reach.ErrNoPerson
	}
	all, may, err := s.Profiles(c.Subject())
	if err != nil {
		return nil, err
	}
	if c.Operator {
		return all, nil
	}
	out := []apitypes.LaunchProfileJSON{}
	if may == nil {
		return out, nil
	}
	for _, p := range all {
		if !may(p.Name) {
			continue
		}
		p.Account = ""
		out = append(out, p)
	}
	return out, nil
}
