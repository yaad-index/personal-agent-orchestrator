package action

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// A command that runs another command is followed into the one it runs, or
// refused (ADR-0063 point 5). The test is whether the parsed form determines
// what runs, whether the code arrives as an argument, an environment value or
// an input stream; the names below are the forms pao follows or refuses, and
// any other program is matched as itself, so a rule naming it trusts it.

// shellLang is the grammar of each shell whose -c string pao parses.
var shellLang = map[string]syntax.LangVariant{
	"sh": syntax.LangPOSIX, "dash": syntax.LangPOSIX, "ash": syntax.LangPOSIX, "posh": syntax.LangPOSIX,
	"bash": syntax.LangBash, "rbash": syntax.LangBash,
	"mksh": syntax.LangMirBSDKorn,
}

// otherShells are shells whose grammar pao does not model: a script they run
// is followed as a script, any other use refused.
var otherShells = set("zsh", "fish", "csh", "tcsh", "ksh", "ksh93", "yash", "elvish", "nu", "xonsh", "pwsh", "powershell")

// interpreters run a program file given first, or code from an option or stdin.
var interpreters = set("perl", "ruby", "node", "nodejs", "deno", "bun", "php", "lua", "luajit", "Rscript",
	"tclsh", "wish", "osascript", "groovy", "julia", "java", "jshell", "irb", "guile", "racket", "sbcl",
	"ocaml", "scala", "dotnet", "expect")

var pythonName = regexp.MustCompile(`^python[0-9.]*$`)

// inline run a program given on the command line as text, or eval its words.
var inline = set("awk", "gawk", "mawk", "nawk", "eval")

// opaque run another command in a form pao does not parse.
var opaque = set("xargs", "parallel", "watch", "flock", "chroot", "setsid", "stdbuf", "ionice", "taskset",
	"strace", "ltrace", "time", "doas", "su", "runuser", "script", "unbuffer", "systemd-run", "tmux", "screen",
	"at", "batch", "builtin", "trap", "busybox", "sg", "newgrp", "pkexec", "firejail", "nsenter", "unshare",
	"chrt", "ssh-agent", "dbus-run-session", "valgrind", "gdb", "rlwrap", "faketime", "proot", "fakeroot",
	"sshpass", "chpst", "setpriv", "capsh", "systemd-nspawn", "docker", "podman", "kubectl", "nix-shell")

// findExec are find's actions that run a command.
var findExec = set("-exec", "-execdir", "-ok", "-okdir")

var nameValue = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// call resolves one simple command, following a wrapper into what it runs.
func (f frame) call(argv []string, rs []Redirect, depth int, out *[]Command) error {
	name := path.Base(argv[0])
	switch {
	case name == "sudo":
		return f.sudoCall(argv, rs, depth, out)
	case name == "env":
		return f.envCall(argv, rs, depth, out)
	case name == "timeout":
		return f.timeoutCall(argv, rs, depth, out)
	case name == "nice":
		return f.niceCall(argv, rs, depth, out)
	case name == "nohup":
		if len(argv) == 1 {
			return f.refuse(ClassWrapper, name, "nohup with no command")
		}
		return f.wrapped(Wrapper{Name: name}).call(argv[1:], rs, depth, out)
	case argv[0] == "exec" || argv[0] == "command":
		if len(argv) == 1 || strings.HasPrefix(argv[1], "-") {
			return f.refuse(ClassWrapper, argv[0], "a form of "+argv[0]+" that does not run a command pao can follow")
		}
		return f.call(argv[1:], rs, depth, out)
	case argv[0] == "." || argv[0] == "source":
		if len(argv) == 1 {
			return f.refuse(ClassSyntax, argv[0], "nothing to source")
		}
		f.emit(argv[0], argv[1], argv[2:], rs, out)
		return nil
	case name == "ssh":
		return f.sshCall(argv, rs, depth, out)
	case shellLang[name] != 0:
		return f.shellCall(argv, shellLang[name], rs, depth, out)
	case otherShells[name] || interpreters[name] || pythonName.MatchString(name):
		return f.interpreterCall(argv, rs, out)
	case inline[name]:
		return f.refuse(ClassInterpreter, name, "runs code given inline on the command line")
	case opaque[name]:
		return f.refuse(ClassWrapper, name, "runs another command in a form pao does not parse")
	case name == "find":
		for _, a := range argv[1:] {
			if findExec[a] {
				return f.refuse(ClassWrapper, a, "find runs a command for each file it finds")
			}
		}
	case name == "ip":
		if slices.Contains(argv[1:], "exec") {
			return f.refuse(ClassWrapper, "exec", "ip runs a command in a network namespace")
		}
	}
	f.emit(argv[0], "", argv[1:], rs, out)
	return nil
}

func (f frame) wrapped(w Wrapper) frame {
	f.via = append(slices.Clone(f.via), w)
	return f
}

// sudoCall follows sudo into the command it runs, with the options that only
// pick whom it runs as.
func (f frame) sudoCall(argv []string, rs []Redirect, depth int, out *[]Command) error {
	if f.sudo {
		return f.refuse(ClassWrapper, "sudo", "sudo under sudo")
	}
	user := ""
	i := 1
loop:
	for ; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "--":
			i++
			break loop
		case a == "-n" || a == "--non-interactive" || a == "-H" || a == "--set-home":
		case a == "-u" || a == "--user":
			if i+1 >= len(argv) {
				return f.refuse(ClassWrapper, a, "sudo -u with no user")
			}
			i++
			user = argv[i]
		case strings.HasPrefix(a, "--user="):
			user = strings.TrimPrefix(a, "--user=")
		case strings.HasPrefix(a, "-u") && len(a) > 2:
			user = a[2:]
		case strings.HasPrefix(a, "-"):
			return f.refuse(ClassWrapper, a, "a sudo option pao does not follow")
		default:
			break loop
		}
	}
	env := slices.Clone(f.env)
	for ; i < len(argv) && nameValue.MatchString(argv[i]); i++ {
		n, v, _ := strings.Cut(argv[i], "=")
		env = append(env, Assign{Name: n, Value: v})
	}
	if i >= len(argv) {
		return f.refuse(ClassWrapper, "sudo", "sudo with no command")
	}
	f.sudo, f.sudoUser, f.env = true, user, env
	return f.call(argv[i:], rs, depth, out)
}

// envCall follows env into the command it runs, with its assignments; env
// with no command only prints the environment.
func (f frame) envCall(argv []string, rs []Redirect, depth int, out *[]Command) error {
	env := slices.Clone(f.env)
	i := 1
	for ; i < len(argv); i++ {
		a := argv[i]
		if strings.HasPrefix(a, "-") {
			return f.refuse(ClassWrapper, a, "an env option pao does not follow")
		}
		if !nameValue.MatchString(a) {
			break
		}
		n, v, _ := strings.Cut(a, "=")
		env = append(env, Assign{Name: n, Value: v})
	}
	if i >= len(argv) {
		f.emit(argv[0], "", argv[1:], rs, out)
		return nil
	}
	f.env = env
	return f.call(argv[i:], rs, depth, out)
}

// timeoutCall follows timeout into the command it runs under the limit.
func (f frame) timeoutCall(argv []string, rs []Redirect, depth int, out *[]Command) error {
	w := Wrapper{Name: "timeout"}
	i := 1
	for ; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "--preserve-status" || a == "--foreground" || a == "-v" || a == "--verbose":
			w.Args = append(w.Args, a)
		case a == "-s" || a == "-k":
			if i+1 >= len(argv) {
				return f.refuse(ClassWrapper, a, "a timeout option missing its value")
			}
			w.Args = append(w.Args, a, argv[i+1])
			i++
		case strings.HasPrefix(a, "--signal=") || strings.HasPrefix(a, "--kill-after=") ||
			(len(a) > 2 && (strings.HasPrefix(a, "-s") || strings.HasPrefix(a, "-k"))):
			w.Args = append(w.Args, a)
		case strings.HasPrefix(a, "-"):
			return f.refuse(ClassWrapper, a, "a timeout option pao does not follow")
		default:
			goto duration
		}
	}
duration:
	if i+1 >= len(argv) {
		return f.refuse(ClassWrapper, "timeout", "timeout with no duration and command")
	}
	w.Args = append(w.Args, argv[i])
	return f.wrapped(w).call(argv[i+1:], rs, depth, out)
}

var niceAdjust = regexp.MustCompile(`^-[0-9]+$`)

// niceCall follows nice into the command it runs; nice with no command only
// prints the niceness.
func (f frame) niceCall(argv []string, rs []Redirect, depth int, out *[]Command) error {
	w := Wrapper{Name: "nice"}
	i := 1
	for ; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "-n":
			if i+1 >= len(argv) {
				return f.refuse(ClassWrapper, a, "nice -n with no adjustment")
			}
			w.Args = append(w.Args, a, argv[i+1])
			i++
		case strings.HasPrefix(a, "--adjustment=") || (len(a) > 2 && strings.HasPrefix(a, "-n")) || niceAdjust.MatchString(a):
			w.Args = append(w.Args, a)
		case strings.HasPrefix(a, "-"):
			return f.refuse(ClassWrapper, a, "a nice option pao does not follow")
		default:
			return f.wrapped(w).call(argv[i:], rs, depth, out)
		}
	}
	f.emit(argv[0], "", argv[1:], rs, out)
	return nil
}

// shellCall follows a shell's -c string into the commands it runs, parsed in
// that shell's grammar, or records the script it runs. A shell reading its
// commands from stdin or a terminal is refused: nothing on the line says what
// it runs.
func (f frame) shellCall(argv []string, lang syntax.LangVariant, rs []Redirect, depth int, out *[]Command) error {
	inlineCode := false
	i := 1
loop:
	for ; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "--":
			i++
			break loop
		case a == "-o" || a == "+o":
			if i+1 >= len(argv) || !set("pipefail", "errexit", "nounset", "xtrace")[argv[i+1]] {
				return f.refuse(ClassInterpreter, a, "a shell option pao does not follow")
			}
			i++
		case len(a) > 1 && (a[0] == '-' || a[0] == '+'):
			for _, r := range a[1:] {
				switch r {
				case 'e', 'u', 'x':
				case 'c':
					if a[0] == '-' {
						inlineCode = true
						continue
					}
					fallthrough
				default:
					return f.refuse(ClassInterpreter, a, "a shell option pao does not follow")
				}
			}
		default:
			break loop
		}
	}
	if inlineCode {
		if i >= len(argv) {
			return f.refuse(ClassInterpreter, argv[0], "-c with no command string")
		}
		var inner []Command
		cmds, err := parseLine(argv[i], lang, f, depth+1)
		if err != nil {
			return err
		}
		for _, c := range cmds {
			c.Redirects = append(slices.Clone(c.Redirects), rs...)
			inner = append(inner, c)
		}
		*out = append(*out, inner...)
		return nil
	}
	if i >= len(argv) || argv[i] == "-" {
		return f.refuse(ClassInterpreter, argv[0], "reads its commands from stdin or a terminal")
	}
	f.emit(argv[0], argv[i], argv[i+1:], rs, out)
	return nil
}

// interpreterCall records the program file an interpreter runs. Any option
// first may carry code inline, name a module or read stdin, so it is refused.
func (f frame) interpreterCall(argv []string, rs []Redirect, out *[]Command) error {
	if len(argv) == 1 || argv[1] == "-" {
		return f.refuse(ClassInterpreter, argv[0], "reads its program from stdin or a terminal")
	}
	if strings.HasPrefix(argv[1], "-") {
		return f.refuse(ClassInterpreter, argv[1], "an interpreter option pao does not follow")
	}
	f.emit(argv[0], argv[1], argv[2:], rs, out)
	return nil
}
