package action

import (
	"encoding/json"
	"errors"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// ExecTool is the exec tool's name (ADR-0074 point 1): one tool, taking the
// host as an argument. The gate judges its call as ExecAction.
const ExecTool = "exec"

// ExecAction is the action name the gate judges an exec call under.
const ExecAction = "pao." + ExecTool

// LegacyExec reports whether tool names one of the per-grant exec tools,
// exec__<tag>, that ADR-0074 point 5 removed, as an action or as a tool
// name: a rule naming one no longer matches anything.
func LegacyExec(tool string) bool {
	tag, ok := strings.CutPrefix(strings.TrimPrefix(tool, "pao."), "exec__")
	return ok && tag != ""
}

// OfExec reads an exec call's input into its canonical form. It names the
// host it runs on as user@address (ADR-0074 point 1), which Target holds, and
// its command is one simple command (ADR-0064 point 2): Argv is it as pao runs
// it, and Commands are what it runs on Target, each to be checked, a command
// it carries followed into as ParseShell does. A call that names no host, or
// a host that is not user@address, is refused with NoHost set: the exec tool
// runs nothing locally.
func OfExec(tool string, input json.RawMessage) (Action, error) {
	canon, err := Canonical(input)
	if err != nil {
		return Action{}, err
	}
	a := Action{Tool: tool, Input: canon}
	var in struct {
		Host    *string `json:"host"`
		Command *string `json:"command"`
		// Script names a file of the caller's that pao reads, hashes and
		// streams; ScriptSHA256 and ScriptRunsOthers are what pao found in
		// it, set by pao and never taken from the caller.
		Script           string `json:"script"`
		ScriptSHA256     string `json:"script_sha256"`
		ScriptRunsOthers bool   `json:"script_runs_others"`
	}
	if err := json.Unmarshal([]byte(canon), &in); err != nil {
		a.Refused = &Refusal{Class: ClassSyntax, Detail: "the exec call's input could not be read: " + err.Error()}
		return a, nil
	}
	if in.Host == nil || *in.Host == "" {
		a.Refused = &Refusal{Class: ClassNoHost, Detail: NoHostReason}
		return a, nil
	}
	target, err := ParseTarget(*in.Host)
	if err != nil {
		a.Refused = &Refusal{Class: ClassNoHost, Component: *in.Host, Detail: "the host is named as user@address: " + err.Error()}
		return a, nil
	}
	a.Target = &target
	if in.Command == nil {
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
		a.Argv, a.Commands = argv, At(cmds, target.Host, target.User)
	}
	return a, nil
}

// NoHostReason is why a call that names no host is refused: the exec tool is
// pao's ssh path alone, and a command run here goes through the shell tool.
const NoHostReason = "the exec tool runs a command on a host you name as user@address, over ssh; it runs nothing here. To run a command here, use " + ShellTool

// Exec parses line as the one simple command the exec tool runs: no
// separators, pipes, redirections or assignments, which the tool runs one at
// a time or not at all (ADR-0064 point 2). argv is its words as resolved;
// cmds are the commands it runs, a wrapper followed into the one it carries,
// so `sh -c 'a && b'` is one argv and two commands. A command reaching on to
// another host over ssh is refused: the tool reaches the host it names alone.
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
			return nil, nil, f.refuse(ClassSSH, "ssh", "the exec tool reaches the host the call names alone; name another host in another call")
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
