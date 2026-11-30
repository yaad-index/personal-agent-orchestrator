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
// Anyone else holds nothing.
type Holder struct {
	Auth Authorizer
	// Carries are the tags an agent carries, read afresh at each decision.
	// Nil carries nothing, so no agent holds a tag.
	Carries func(agent string) []string
}

// Holds reports whether s holds tag for act.
func (h Holder) Holds(s Subject, act Action, tag string) bool {
	switch s.Kind {
	case KindOperator:
		return true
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
