// Package action turns an agent's action into the canonical form the gate
// matches against (ADR-0063 point 3). An MCP tool call becomes its arguments as
// JSON with sorted keys; a shell command becomes the simple commands it runs,
// each split into components. Every consumer reads this form, so nothing
// re-parses an action on its own.
package action

import (
	"bytes"
	"encoding/json"
	"errors"
)

// ShellTool is the backend tool whose input carries a shell command line.
const ShellTool = "Bash"

// Action is one action in canonical form.
type Action struct {
	Tool string
	// Input is the tool's arguments as JSON with sorted keys.
	Input string
	// Line is a shell call's command line as the shell reads it; empty for
	// any other tool, and for a shell call that carries no command.
	Line string
	// Commands are what a shell command line runs, outermost first; nil for
	// any other tool, and for a line that was refused.
	Commands []Command
	// Argv is an exec tool's command as pao runs it; nil for any other tool.
	Argv []string
	// Script is the script an exec call runs, when it runs one.
	Script *Script
	// Target is the host an exec call names, when it names one it can be
	// read as; nil for any other tool.
	Target *Target
	// Refused says why a shell command line has no commands pao can match:
	// it does not fully determine what it runs. A refused line is never
	// guessed at (ADR-0063 point 4).
	Refused *Refusal
}

// Of reads tool's input into its canonical form. An error means the input is
// not readable JSON; a shell command line pao cannot resolve is not an error
// but an Action whose Refused says why.
func Of(tool string, input json.RawMessage) (Action, error) {
	canon, err := Canonical(input)
	if err != nil {
		return Action{}, err
	}
	a := Action{Tool: tool, Input: canon}
	if tool != ShellTool {
		return a, nil
	}
	var in struct {
		Command *string `json:"command"`
	}
	if err := json.Unmarshal([]byte(canon), &in); err != nil || in.Command == nil {
		a.Refused = &Refusal{Class: ClassSyntax, Detail: "the shell call carries no command"}
		return a, nil
	}
	a.Line = *in.Command
	cmds, err := ParseShell(*in.Command)
	var r *Refusal
	switch {
	case errors.As(err, &r):
		a.Refused = r
	case err != nil:
		a.Refused = &Refusal{Class: ClassSyntax, Detail: err.Error()}
	default:
		a.Commands = cmds
	}
	return a, nil
}

// Canonical re-encodes JSON with sorted keys and no insignificant whitespace,
// so a rule matches the same action however the backend ordered its arguments.
// Duplicate keys are ambiguous because upstream parsers may keep different values.
// Empty input is an empty object.
func Canonical(raw json.RawMessage) (string, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "{}", nil
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep numbers exactly as written; float64 would reshape them
	if err := dec.Decode(&v); err != nil {
		return "", err
	}
	if dec.More() {
		return "", errors.New("trailing data after the input")
	}
	// Decode validates syntax and limits nesting, but loses repeated keys.
	check := json.NewDecoder(bytes.NewReader(raw))
	check.UseNumber()
	if err := checkUniqueKeys(check); err != nil {
		return "", err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// Script is a file of the caller's that an exec call runs, as pao read it.
type Script struct {
	Name string
	// SHA256 is the hash of the bytes pao read and runs.
	SHA256 string
	// RunsOthers says its code may run another file's, which the hash does
	// not cover.
	RunsOthers bool
}

// checkUniqueKeys walks one value, comparing decoded names within each object.
func checkUniqueKeys(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != json.Delim('{') && tok != json.Delim('[') {
		return nil
	}
	seen := make(map[string]bool)
	for dec.More() {
		if tok == json.Delim('{') {
			name, err := dec.Token()
			if err != nil {
				return err
			}
			key := name.(string) // object keys are always strings
			if seen[key] {
				return errors.New("duplicate key in tool input: use each key only once per object")
			}
			seen[key] = true
		}
		if err := checkUniqueKeys(dec); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}
