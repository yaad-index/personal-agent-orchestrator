package action

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// ScriptShells are the shells an exec tool runs a script with, reading it on
// stdin (`<shell> -s -- <args>`).
var ScriptShells = []string{"sh", "bash", "dash"}

// ExecScript parses line as the shell and arguments a script runs with, and
// returns the argv pao runs, the script's bytes going to its stdin, and the
// command checked: the shell, with the script named by its content hash, so
// a rule or an "always" binds to those bytes alone (ADR-0063 point 7, ADR-0064
// point 3).
func ExecScript(line, sha256 string) (argv []string, cmds []Command, err error) {
	// the words alone: what follows the shell are the script's arguments,
	// never the shell's own options, since pao puts them after -s --
	words, err := execWords(line)
	if err != nil {
		return nil, nil, err
	}
	shell := words[0]
	if !isScriptShell(shell) {
		return nil, nil, refuse(ClassInterpreter, shell, "a script runs with sh, bash or dash, named as the command")
	}
	args := words[1:]
	argv = append([]string{shell, "-s", "--"}, args...)
	c := Command{Binary: shell, Script: "sha256:" + sha256}
	if len(args) > 0 {
		c.Args = args
	}
	return argv, []Command{c}, nil
}

func isScriptShell(name string) bool {
	for _, s := range ScriptShells {
		if name == s {
			return true
		}
	}
	return false
}

// RunsOtherFiles reports whether a script's code may run code from another
// file, which its hash does not cover: it sources one, runs one by path or
// through an interpreter, evaluates text, or names a command pao cannot read,
// directly or through a wrapper; or it changes where a later command is found
// or what it loads, by setting a variable other than a plain setting or by a
// builtin such as alias or hash. A script that does is never remembered by an
// "always" (ADR-0064 point 3); the check errs towards finding one, which costs
// only the "always". A script that does not parse counts as one that does.
func RunsOtherFiles(script []byte) bool {
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(string(script)), "")
	if err != nil {
		return true
	}
	other := false
	syntax.Walk(file, func(n syntax.Node) bool {
		if other {
			return false
		}
		switch n := n.(type) {
		case *syntax.DeclClause:
			// export, declare, local, readonly, typeset: an assignment that
			// outlives one command
			for _, a := range n.Args {
				if a.Name == nil || !plainSetting(a.Name.Value) {
					other = true
				}
			}
		case *syntax.CallExpr:
			for _, a := range n.Assigns {
				if a.Name == nil || !plainSetting(a.Name.Value) {
					other = true
				}
			}
			if !other && len(n.Args) > 0 {
				other = runsOther(n.Args)
			}
		}
		return !other
	})
	return other
}

// plainSettings are the environment variables a script may set and still be
// remembered: settings that change how a program speaks or asks, never where
// a command is found, what is loaded into it, or a program it runs (as PATH,
// LD_PRELOAD, BASH_ENV, HOME, PAGER or GIT_SSH_COMMAND can). Any other changes
// which code a later run of the same bytes runs, which their hash does not
// cover.
var plainSettings = set("LANG", "LANGUAGE", "TZ", "DEBIAN_FRONTEND", "DEBCONF_NONINTERACTIVE_SEEN",
	"NEEDRESTART_MODE", "NEEDRESTART_SUSPEND", "APT_LISTCHANGES_FRONTEND", "UCF_FORCE_CONFFOLD", "UCF_FORCE_CONFFNEW",
	"COLUMNS", "NO_COLOR", "TERM", "CI")

// plainSetting reports whether setting name leaves which code runs alone: a
// plain setting, or a name in lower case, a script's own variable by
// convention, never the environment a program reads to find or load code.
func plainSetting(name string) bool {
	return plainSettings[name] || strings.HasPrefix(name, "LC_") || lowerName.MatchString(name)
}

var lowerName = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// resolving are shell builtins that change how a later command is found or
// run, or run text given to them: alias, hash -p, enable -f, trap.
var resolving = set("alias", "hash", "enable", "trap")

// unknown stands for a word whose value only the running shell decides.
const unknown = "\x00unknown"

// runsOther reports whether a command may run another file's code: the
// command is followed through any wrapper into what it runs, as ParseShell
// follows it, and what it runs is judged. A wrapper pao does not follow, an
// interpreter with no file given (fed one on stdin, say) or inline code, and
// an ssh on to another host count too: the parser refuses or marks each.
func runsOther(words []*syntax.Word) bool {
	argv := make([]string, len(words))
	for i, w := range words {
		v, ok := literalWord(w)
		if !ok {
			v = unknown
		}
		argv[i] = v
	}
	if len(argv) == 1 && argv[0] == "exec" {
		return false // only rearranges the shell's own descriptors
	}
	var cmds []Command
	if err := (frame{}).call(argv, nil, 0, &cmds); err != nil {
		return true
	}
	for _, c := range cmds {
		name := c.Binary
		for _, e := range c.Env {
			if !plainSetting(e.Name) {
				return true // env NAME=, sudo NAME=: what the command finds or loads
			}
		}
		switch {
		case resolving[name]:
			return true
		case name == unknown:
			return true // a command named at run time; ". x" and "source x" come back as scripts, eval as refused
		case strings.Contains(name, "/") || c.Script != "" || len(c.Hops) > 0:
			return true
		}
	}
	return false
}

// literalWord is a word's value when it is made of literal text alone.
func literalWord(w *syntax.Word) (string, bool) {
	var b strings.Builder
	for _, p := range w.Parts {
		switch p := p.(type) {
		case *syntax.Lit:
			b.WriteString(unescape(p.Value, ""))
		case *syntax.SglQuoted:
			if p.Dollar {
				return "", false
			}
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, q := range p.Parts {
				l, ok := q.(*syntax.Lit)
				if !ok {
					return "", false
				}
				b.WriteString(unescape(l.Value, "$`\"\\"))
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}
