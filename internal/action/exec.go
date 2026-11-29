package action

import (
	"encoding/json"
	"errors"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// ExecPrefix begins the action name of a command grant's exec tool: the tool
// exec__<tag> is judged as pao.exec__<tag> (ADR-0064 point 1).
const ExecPrefix = "pao.exec__"

// ExecTool is the name of the exec tool for the grant tag confers.
func ExecTool(tag string) string { return "exec__" + tag }

// ExecTag returns the grant tag an exec tool's action name stands for, and
// whether it is one.
func ExecTag(tool string) (string, bool) {
	tag, ok := strings.CutPrefix(tool, ExecPrefix)
	return tag, ok && tag != ""
}

// OfExec reads an exec tool's input into its canonical form. Its command is
// one simple command (ADR-0064 point 2): Argv is it as pao runs it, and
// Commands are what it runs, each to be checked, a command it carries
// followed into as ParseShell does.
func OfExec(tool string, input json.RawMessage) (Action, error) {
	canon, err := Canonical(input)
	if err != nil {
		return Action{}, err
	}
	a := Action{Tool: tool, Input: canon}
	var in struct {
		Command *string `json:"command"`
		// Script names a file of the caller's that pao reads, hashes and
		// streams; ScriptSHA256 and ScriptRunsOthers are what pao found in
		// it, set by pao and never taken from the caller.
		Script           string `json:"script"`
		ScriptSHA256     string `json:"script_sha256"`
		ScriptRunsOthers bool   `json:"script_runs_others"`
	}
	if err := json.Unmarshal([]byte(canon), &in); err != nil || in.Command == nil {
		a.Refused = &Refusal{Class: ClassSyntax, Detail: "the exec call carries no command"}
		return a, nil
	}
	var argv []string
	var cmds []Command
	switch {
	case in.Script == "":
		argv, cmds, err = Exec(*in.Command)
	case in.ScriptSHA256 == "":
		err = refuse(ClassInterpreter, in.Script, "a script pao has not read")
	default:
		a.Script = &Script{Name: in.Script, SHA256: in.ScriptSHA256, RunsOthers: in.ScriptRunsOthers}
		argv, cmds, err = ExecScript(*in.Command, in.ScriptSHA256)
	}
	var r *Refusal
	switch {
	case errors.As(err, &r):
		a.Refused = r
	case err != nil:
		a.Refused = &Refusal{Class: ClassSyntax, Detail: err.Error()}
	default:
		a.Argv, a.Commands = argv, cmds
	}
	return a, nil
}

// Exec parses line as the one simple command the exec tool runs: no
// separators, pipes, redirections or assignments, which the tool runs one at
// a time or not at all (ADR-0064 point 2). argv is its words as resolved;
// cmds are the commands it runs, a wrapper followed into the one it carries,
// so `sh -c 'a && b'` is one argv and two commands. A command reaching on to
// another host over ssh is refused: the tool reaches the grant's host alone.
func Exec(line string) (argv []string, cmds []Command, err error) {
	argv, err = execWords(line)
	if err != nil {
		return nil, nil, err
	}
	f := frame{src: line}
	if err := f.call(argv, nil, 0, &cmds); err != nil {
		return nil, nil, err
	}
	for _, c := range cmds {
		if len(c.Hops) > 0 {
			return nil, nil, f.refuse(ClassSSH, "ssh", "the exec tool reaches the grant's host alone; another host needs its own grant")
		}
	}
	return argv, cmds, nil
}

// execWords resolves line, one simple command, into its words.
func execWords(line string) (argv []string, err error) {
	f := frame{src: line}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(line), "")
	if err != nil {
		return nil, f.refuse(ClassSyntax, "", err.Error())
	}
	if len(file.Stmts) != 1 {
		return nil, f.refuse(ClassStructure, "", "the exec tool runs one simple command; give it one at a time")
	}
	s := file.Stmts[0]
	call, ok := s.Cmd.(*syntax.CallExpr)
	switch {
	case !ok:
		return nil, f.refuse(ClassStructure, "", "the exec tool runs one simple command, with no separators or pipes")
	case s.Background || s.Negated || s.Coprocess || s.Disown:
		return nil, f.refuse(ClassStructure, "", "the exec tool runs the command in the foreground, as written")
	case len(s.Redirs) > 0:
		return nil, f.refuse(ClassStructure, "", "the exec tool runs no redirection; its output comes back to you")
	case len(call.Assigns) > 0:
		return nil, f.refuse(ClassStructure, call.Assigns[0].Name.Value, "an assignment before the command; use env NAME=value")
	case len(call.Args) == 0:
		return nil, f.refuse(ClassSyntax, "", "the line runs no command")
	}
	for _, w := range call.Args {
		v, err := f.word(w)
		if err != nil {
			return nil, err
		}
		argv = append(argv, v)
	}
	return argv, nil
}

// At returns cmds as run on host as user: where the exec tool runs them.
func At(cmds []Command, host, user string) []Command {
	out := make([]Command, len(cmds))
	for i, c := range cmds {
		c.Host, c.User = host, user
		out[i] = c
	}
	return out
}
