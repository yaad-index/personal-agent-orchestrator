package gate

import (
	"errors"
	"slices"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
)

// Scope is how much of a command an approval the operator remembered covers
// (ADR-0091). Every scope keeps all of the command but its arguments: the
// program, the host, sudo, the wrappers, the environment, the redirects and a
// script's hash.
type Scope string

const (
	// ScopeExact covers exactly the command approved, its arguments included.
	ScopeExact Scope = ""
	// ScopeAny covers the command with any arguments.
	ScopeAny Scope = "any"
)

// ParseScope reads a scope as the operator gives it: "exact" or nothing for
// exactly this, or "any".
func ParseScope(s string) (Scope, bool) {
	switch s {
	case "", "exact":
		return ScopeExact, true
	case string(ScopeAny):
		return ScopeAny, true
	}
	return "", false
}

// Valid reports whether s is a scope pao knows.
func (s Scope) Valid() bool { return s == ScopeExact || s == ScopeAny }

// errNotACommand is a scope asked of an approval that is not of a command.
var errNotACommand = errors.New("only a command is remembered with a scope")

// within returns c as a rule of scope remembers it: its arguments kept, or
// none kept.
func within(c action.Command, scope Scope) action.Command {
	if scope == ScopeAny {
		c.Args = nil
	}
	return c
}

// covers reports whether a rule remembering r with scope covers c.
func covers(r action.Command, scope Scope, c action.Command) bool {
	return within(r, scope).Canonical() == within(c, scope).Canonical()
}

// binaries are the programs cmds run, each once, in order.
func binaries(cmds []action.Command) []string {
	var out []string
	for _, c := range cmds {
		if !slices.Contains(out, c.Binary) {
			out = append(out, c.Binary)
		}
	}
	return out
}
