package action

import (
	"slices"
	"strings"
)

// ReadsOnly reports whether every one of cmds only reads: a plain call of a
// program pao knows reads and writes nothing but its output (ADR-0090). An
// empty list reads nothing, and is not.
func ReadsOnly(cmds []Command) bool {
	if len(cmds) == 0 {
		return false
	}
	for _, c := range cmds {
		if !c.readsOnly() {
			return false
		}
	}
	return true
}

// readsOnly reports whether c is a plain call of a reader: on this node, not
// escalated, wrapped or given an environment, running no script, redirected
// only from a file or into nowhere, and with arguments its reader admits. A
// reader is found by its name as written, so a path to one is not one.
func (c Command) readsOnly() bool {
	if c.Host != "" || c.User != "" || len(c.Hops) > 0 || c.Sudo || c.SudoUser != "" ||
		len(c.Via) > 0 || len(c.Env) > 0 || c.Script != "" {
		return false
	}
	r, ok := readers[c.Binary]
	if !ok {
		return false
	}
	for _, rd := range c.Redirects {
		if !readOnlyRedirect(rd) {
			return false
		}
	}
	return r.admits(c.Args)
}

// readOnlyRedirect reports whether a redirection writes no file: input from a
// file or from the line itself, output thrown away, or one stream joined to
// another.
func readOnlyRedirect(r Redirect) bool {
	switch r.Op {
	case "<", "<<", "<<-", "<<<":
		return true
	case ">", ">>", "&>", "&>>":
		return r.Target == "/dev/null"
	case ">&":
		return r.Target == "1" || r.Target == "2"
	}
	return false
}

// reader is what pao admits of one program's arguments. A reader with no
// options listed is one no option makes write or run anything: any argument
// is admitted. One with options listed admits only those (ADR-0090 point 2):
// an option it does not list, a later version's included, is not admitted.
type reader struct {
	// flags are the options admitted that take no value. A short one may be
	// given in a cluster (-rn).
	flags []string
	// values are the options admitted that take a value: after '=' for a
	// long one, attached or as the next argument for a short one.
	values []string
	// listed says only the options in flags and values are admitted.
	listed bool
	// single says the program's options are words after one dash (find's
	// -name), never clusters of short ones, and "--" ends nothing.
	single bool
	// negations admits --no-X for every long option --X admitted.
	negations bool
	// maxArgs bounds the positional arguments; -1 is no bound.
	maxArgs int
	// arg, when set, must admit each positional argument.
	arg func(string) bool
}

// anyArgs is a reader of any arguments.
var anyArgs = reader{maxArgs: -1}

// readers are the programs that only read, by name, with what each admits
// (ADR-0090 point 1). sed, awk, env, xargs, sudo, git, tee, curl, wget and
// ip are not among them: each writes, runs another program or reaches the
// network by its ordinary use.
var readers = map[string]reader{
	"ls": anyArgs, "cat": anyArgs, "head": anyArgs, "tail": anyArgs, "wc": anyArgs, "stat": anyArgs,
	"du": anyArgs, "df": anyArgs, "realpath": anyArgs, "readlink": anyArgs, "basename": anyArgs,
	"dirname": anyArgs, "pwd": anyArgs, "grep": anyArgs, "which": anyArgs, "type": anyArgs,
	"whereis": anyArgs, "cut": anyArgs, "tr": anyArgs, "nl": anyArgs, "tac": anyArgs, "column": anyArgs,
	"diff": anyArgs, "comm": anyArgs, "jq": anyArgs, "whoami": anyArgs, "id": anyArgs, "uname": anyArgs,
	"uptime": anyArgs, "free": anyArgs, "ps": anyArgs, "printenv": anyArgs, "echo": anyArgs, "cd": anyArgs,

	// printf -v sets a shell variable.
	"printf": {listed: true, maxArgs: -1},

	// find's -delete, -exec, -execdir, -ok, -okdir, -fprint, -fprint0,
	// -fprintf and -fls write or run.
	"find": {listed: true, single: true, maxArgs: -1, flags: append([]string{
		"-H", "-L", "-P", "-O0", "-O1", "-O2", "-O3",
		"-depth", "-mount", "-xdev", "-noleaf", "-daystart", "-follow", "-ignore_readdir_race",
		"-noignore_readdir_race", "-warn", "-nowarn",
		"-empty", "-executable", "-false", "-true", "-nogroup", "-nouser", "-readable", "-writable",
		"-print", "-print0", "-ls", "-prune", "-quit",
		"-not", "-a", "-and", "-o", "-or",
	}, newerXY()...), values: []string{
		"-maxdepth", "-mindepth", "-regextype", "-files0-from",
		"-amin", "-anewer", "-atime", "-cmin", "-cnewer", "-ctime", "-fstype", "-gid", "-group",
		"-ilname", "-iname", "-inum", "-ipath", "-iregex", "-iwholename", "-links", "-lname",
		"-mmin", "-mtime", "-name", "-newer", "-path", "-perm", "-regex", "-samefile", "-size",
		"-type", "-uid", "-used", "-user", "-wholename", "-xtype", "-context", "-printf",
	}},

	// fd's -x, --exec, -X, --exec-batch and --batch-size run a program.
	"fd": {listed: true, maxArgs: -1, flags: []string{
		"-H", "--hidden", "-I", "--no-ignore", "--no-ignore-vcs", "--no-ignore-parent", "--no-global-ignore-file",
		"-u", "--unrestricted", "-s", "--case-sensitive", "-i", "--ignore-case", "-g", "--glob", "--regex",
		"-F", "--fixed-strings", "-a", "--absolute-path", "--relative-path", "-l", "--list-details",
		"-L", "--follow", "-p", "--full-path", "-0", "--print0", "--prune", "-1", "-q", "--quiet",
		"--show-errors", "--one-file-system", "--strip-cwd-prefix", "--no-require-git", "--require-git",
		"--no-follow", "--hyperlink", "-h", "--help", "-V", "--version",
	}, values: []string{
		"-d", "--max-depth", "--min-depth", "--exact-depth", "-t", "--type", "-e", "--extension",
		"-E", "--exclude", "-S", "--size", "--changed-within", "--changed-before", "--newer", "--older",
		"-o", "--owner", "--base-directory", "--path-separator", "--search-path", "-c", "--color",
		"--max-results", "-j", "--threads", "--format", "--ignore-file", "--max-buffer-time",
	}},

	// rg's --pre and --hostname-bin run a program, and -z/--search-zip runs
	// one to decompress.
	"rg": {listed: true, negations: true, maxArgs: -1, flags: []string{
		"-s", "--case-sensitive", "--crlf", "-F", "--fixed-strings", "-i", "--ignore-case", "-v", "--invert-match",
		"-x", "--line-regexp", "--mmap", "-U", "--multiline", "--multiline-dotall", "--no-unicode", "--null-data",
		"-P", "--pcre2", "-S", "--smart-case", "--stop-on-nonmatch", "-a", "--text", "-w", "--word-regexp",
		"--auto-hybrid-regex", "--no-pcre2-unicode", "--binary", "-L", "--follow", "--glob-case-insensitive",
		"-.", "--hidden", "--ignore-file-case-insensitive", "--no-ignore", "--no-ignore-dot", "--no-ignore-exclude",
		"--no-ignore-files", "--no-ignore-global", "--no-ignore-parent", "--no-ignore-vcs", "--no-require-git",
		"--one-file-system", "-u", "--unrestricted", "--block-buffered", "-b", "--byte-offset", "--column",
		"--heading", "-h", "--help", "--include-zero", "--line-buffered", "-n", "--line-number",
		"-N", "--no-line-number", "--max-columns-preview", "-0", "--null", "-o", "--only-matching", "--passthru",
		"-p", "--pretty", "-q", "--quiet", "--trim", "--vimgrep", "-H", "--with-filename", "-I", "--no-filename",
		"--sort-files", "-c", "--count", "--count-matches", "-l", "--files-with-matches", "--files-without-match",
		"--json", "--debug", "--no-ignore-messages", "--no-messages", "--stats", "--trace", "--files",
		"--no-config", "--pcre2-version", "--type-list", "-V", "--version", "--no-pre",
	}, values: []string{
		"-e", "--regexp", "-f", "--file", "--dfa-size-limit", "-E", "--encoding", "--engine", "-m", "--max-count",
		"--regex-size-limit", "-j", "--threads", "-g", "--glob", "--iglob", "--ignore-file", "-d", "--max-depth",
		"--max-filesize", "-t", "--type", "-T", "--type-not", "--type-add", "--type-clear", "-A", "--after-context",
		"-B", "--before-context", "--color", "--colors", "-C", "--context", "--context-separator",
		"--field-context-separator", "--field-match-separator", "--hyperlink-format", "-M", "--max-columns",
		"--path-separator", "-r", "--replace", "--sort", "--sortr", "--generate",
	}},

	// sort's -o/--output writes a file, -T/--temporary-directory writes
	// there, and --compress-program runs a program.
	"sort": {listed: true, maxArgs: -1, flags: []string{
		"-b", "--ignore-leading-blanks", "-d", "--dictionary-order", "-f", "--ignore-case",
		"-g", "--general-numeric-sort", "-i", "--ignore-nonprinting", "-M", "--month-sort",
		"-h", "--human-numeric-sort", "-n", "--numeric-sort", "-R", "--random-sort", "-r", "--reverse",
		"-V", "--version-sort", "-c", "--check", "-C", "-m", "--merge", "-s", "--stable", "-u", "--unique",
		"-z", "--zero-terminated", "--debug", "--help", "--version",
	}, values: []string{
		"-k", "--key", "-t", "--field-separator", "-S", "--buffer-size", "--parallel", "--sort",
		"--random-source", "--files0-from",
	}},

	// uniq's second positional argument is a file it writes.
	"uniq": {listed: true, maxArgs: 1, flags: []string{
		"-c", "--count", "-d", "--repeated", "-D", "--all-repeated", "--group", "-u", "--unique",
		"-i", "--ignore-case", "-z", "--zero-terminated", "--help", "--version",
	}, values: []string{"-f", "--skip-fields", "-s", "--skip-chars", "-w", "--check-chars"}},

	// tree's -o writes a file, and -R writes one into every directory.
	"tree": {listed: true, maxArgs: -1, flags: []string{
		"-a", "-d", "-l", "-f", "-x", "-q", "-N", "-Q", "-p", "-u", "-g", "-s", "-h", "-D", "-F", "-v",
		"-t", "-c", "-U", "-r", "-i", "-A", "-S", "-n", "-C", "-X", "-J",
		"--gitignore", "--ignore-case", "--matchdirs", "--metafirst", "--prune", "--info", "--noreport",
		"--si", "--du", "--inodes", "--device", "--dirsfirst", "--filesfirst", "--nolinks", "--fflinks",
		"--help", "--version",
	}, values: []string{"-L", "-P", "-I", "-H", "-T", "--charset", "--filelimit", "--timefmt", "--sort"}},

	// file's -C/--compile writes a file, -p/--preserve-date sets a file's
	// times, -z/-Z run a decompressor and -S/--no-sandbox lifts its sandbox.
	"file": {listed: true, maxArgs: -1, flags: []string{
		"-b", "--brief", "-c", "--checking-printout", "-E", "-h", "--no-dereference", "-i", "--mime",
		"--mime-type", "--mime-encoding", "-k", "--keep-going", "-l", "--list", "-L", "--dereference",
		"-N", "--no-pad", "-n", "--no-buffer", "-r", "--raw", "-s", "--special-files", "-0", "--print0",
		"--extension", "--apple", "-v", "--version", "--help",
	}, values: []string{"-e", "--exclude", "--exclude-quiet", "-F", "--separator", "-f", "--files-from", "-m", "--magic-file", "-P", "--parameter"}},

	// date's -s/--set sets the clock, as does a positional argument other
	// than a +FORMAT.
	"date": {listed: true, maxArgs: 1, arg: func(a string) bool { return strings.HasPrefix(a, "+") }, flags: []string{
		"-u", "--utc", "--universal", "-R", "--rfc-email", "--debug", "-I", "-Idate", "-Ihours", "-Iminutes",
		"-Iseconds", "-Ins", "--iso-8601", "--help", "--version",
	}, values: []string{"-d", "--date", "-f", "--file", "-r", "--reference", "--rfc-3339", "--iso-8601", "--resolution"}},

	// hostname's -F/--file, -b/--boot, and a positional argument, set it.
	"hostname": {listed: true, maxArgs: 0, flags: []string{
		"-a", "--alias", "-A", "--all-fqdns", "-d", "--domain", "-f", "--fqdn", "--long", "-i", "--ip-address",
		"-I", "--all-ip-addresses", "-s", "--short", "-y", "--yp", "--nis", "-h", "--help", "-V", "--version",
	}},
}

// newerXY are find's -newerXY tests: X and Y each one of a, B, c, m and t.
func newerXY() []string {
	var out []string
	for _, x := range "aBcmt" {
		for _, y := range "aBcmt" {
			out = append(out, "-newer"+string(x)+string(y))
		}
	}
	return out
}

// admits reports whether r admits args.
func (r reader) admits(args []string) bool {
	if !r.listed {
		return true
	}
	positional, ended := 0, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if ended || a == "-" || len(a) < 2 || a[0] != '-' {
			positional++
			if r.maxArgs >= 0 && positional > r.maxArgs || r.arg != nil && !r.arg(a) {
				return false
			}
			continue
		}
		if a == "--" && !r.single {
			ended = true
			continue
		}
		var n int
		var ok bool
		switch {
		case r.single:
			n, ok = r.word(a)
		case strings.HasPrefix(a, "--"):
			n, ok = r.long(a)
		default:
			n, ok = r.short(a)
		}
		// an option missing its value is not read as anything
		if !ok || i+n >= len(args) {
			return false
		}
		i += n
	}
	return true
}

// word reads a one-dash word option (find's), returning how many arguments
// after it are its value.
func (r reader) word(a string) (int, bool) {
	switch {
	case slices.Contains(r.flags, a):
		return 0, true
	case slices.Contains(r.values, a):
		return 1, true
	}
	return 0, false
}

// long reads a long option, exactly as listed: never cut short, which a
// later option could make ambiguous.
func (r reader) long(a string) (int, bool) {
	name, _, valued := strings.Cut(a, "=")
	if r.negations && strings.HasPrefix(name, "--no-") && !valued {
		base := "--" + strings.TrimPrefix(name, "--no-")
		if slices.Contains(r.flags, base) || slices.Contains(r.values, base) {
			return 0, true
		}
	}
	switch {
	case !valued && slices.Contains(r.flags, name):
		return 0, true
	case slices.Contains(r.values, name):
		if valued {
			return 0, true
		}
		return 1, true
	}
	return 0, false
}

// short reads one short option or a cluster of them. Where one takes a
// value, the rest of the cluster is that value, or the next argument is.
func (r reader) short(a string) (int, bool) {
	if slices.Contains(r.flags, a) {
		return 0, true
	}
	for j, c := range a[1:] {
		o := "-" + string(c)
		switch {
		case slices.Contains(r.flags, o):
		case slices.Contains(r.values, o):
			if j == len(a)-2 {
				return 1, true
			}
			return 0, true
		default:
			return 0, false
		}
	}
	return 0, true
}
