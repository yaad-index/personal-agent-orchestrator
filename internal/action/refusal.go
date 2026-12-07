package action

import "fmt"

// Class is the kind of reason a command line was refused, named to the agent
// so it can report or adapt (ADR-0063 point 8).
type Class string

const (
	// ClassSyntax is a line that does not parse.
	ClassSyntax Class = "syntax"
	// ClassExpansion is a word whose value is only decided when the shell
	// runs it: a variable, a command or process substitution, arithmetic, a
	// glob, a brace or tilde expansion.
	ClassExpansion Class = "expansion"
	// ClassStructure is a shell construct pao does not resolve into simple
	// commands: a loop, a conditional, a function, a bare assignment.
	ClassStructure Class = "structure"
	// ClassInterpreter is a program whose code is not on the command line: an
	// interpreter fed on stdin or interactively, or given its code inline.
	ClassInterpreter Class = "interpreter"
	// ClassWrapper is a command that runs another command in a form pao does
	// not parse.
	ClassWrapper Class = "wrapper"
	// ClassSSH is an ssh invocation outside the form pao authorizes.
	ClassSSH Class = "ssh"
	// ClassNoGrant is a host, or a login user on it, that no grant reaches.
	ClassNoGrant Class = "no-grant"
	// ClassNoHost is an exec call that names no host, or names it in a form
	// other than user@address (ADR-0074 point 1).
	ClassNoHost Class = "no-host"
	// ClassNotAdmitted is a component no rule of a grant admits.
	ClassNotAdmitted Class = "not-admitted"
	// ClassDenied is a command a grant's not-allowed set refuses.
	ClassDenied Class = "denied"
)

// Refusal is why a command is not run unasked: a line pao cannot match, or a
// command the grants do not admit. Component is the part at fault, as
// written; never the rule that matched, so a reason cannot be used to map the
// deny set (ADR-0063 point 8).
type Refusal struct {
	Class     Class  `json:"class"`
	Component string `json:"component,omitempty"`
	Detail    string `json:"detail"`
	// Host is the host the refused part would run on; empty for this one.
	Host string `json:"host,omitempty"`
}

func (r *Refusal) Error() string {
	s := string(r.Class) + ": " + r.Detail
	if r.Component != "" {
		s += fmt.Sprintf(" (%q)", r.Component)
	}
	if r.Host != "" {
		s += " on host " + r.Host
	}
	return s
}

func refuse(c Class, component, detail string) *Refusal {
	return &Refusal{Class: c, Component: component, Detail: detail}
}
