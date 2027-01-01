package access

import "slices"

// Holder says whether a subject holds a tag: may give it, by launching an
// agent with it, creating a task or trigger that needs it, or putting it on
// anything (ADR-0068 point 3). Holding is about what a subject may give, not
// what it may reach: reach stays with the Authorizer.
//
// The operator holds every tag (ADR-0068 point 4). An agent holds a tag only
// when it both carries the tag and is granted it: a grant on the tag that
// allows the act, Spawn to launch with it and Route to own a task that needs
// it. Carrying a tag lets an agent use it, never by itself give it. Each tag
// is decided on its own; holding one tag of a set never stands in for another.
// Admins hold every tag. Other people hold the tags in their record.
type Holder struct {
	Policy TagPolicy
	Auth   Authorizer
	// Carries are the tags an agent carries, read afresh at each decision.
	// Nil carries nothing, so no agent holds a tag.
	Carries func(agent string) []string
}

// Holds reports whether s holds tag for act.
func (h Holder) Holds(s Subject, act Action, tag string) bool {
	switch s.Kind {
	case KindOperator:
		return true
	case KindPerson:
		// Without a person lookup, no tag holding can be established.
		if h.Policy.Person != nil {
			admin, tags := h.Policy.Person(s.Name)
			return h.Policy.PersonHolds(admin, tags, tag)
		}
	case KindAgent:
		if h.Carries == nil || !slices.Contains(h.Carries(s.Name), tag) {
			return false
		}
		return Allowed(h.Auth, s, act, Resource{Kind: ResourceAgent, Tags: []string{tag}})
	}
	return false
}

// Unheld returns the first of tags s does not hold for act, and whether there
// is one.
func (h Holder) Unheld(s Subject, act Action, tags []string) (string, bool) {
	for _, tag := range tags {
		if !h.Holds(s, act, tag) {
			return tag, true
		}
	}
	return "", false
}

// TagPolicy separates a caller's right to give tags from the owner's
// eligibility to receive them. Both read current records.
type TagPolicy struct {
	Person    func(name string) (admin bool, tags []string)
	AdminOnly func(tag string) bool
}

// Restricted returns the first tag an agent of owner may not carry.
// Ordinary tags may be given by an admin even when absent from the record.
func (p TagPolicy) Restricted(owner string, tags []string) (string, bool) {
	if p.AdminOnly == nil {
		return "", false
	}
	i := slices.IndexFunc(tags, p.AdminOnly)
	if i < 0 {
		return "", false
	}
	if p.Person != nil {
		if admin, _ := p.Person(owner); admin {
			return "", false
		}
	}
	return tags[i], true
}

// PersonHolds says whether a person whose record reads admin and tags holds
// tag, decided on that one snapshot of the record. A tag can become
// admin-only even while it remains on that record.
func (p TagPolicy) PersonHolds(admin bool, tags []string, tag string) bool {
	if tag == "" {
		return false
	}
	if admin {
		return true
	}
	return slices.Contains(tags, tag) && (p.AdminOnly == nil || !p.AdminOnly(tag))
}
