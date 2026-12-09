package action

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func readsOnly(t *testing.T, line string) bool {
	t.Helper()
	cmds, err := ParseShell(line)
	require.NoError(t, err, line)
	return ReadsOnly(cmds)
}

// A line of plain calls of programs that only read is a read, whatever they
// read, chained or piped (ADR-0090 point 1).
func TestPlainCallsOfReadersOnlyRead(t *testing.T) {
	for _, line := range []string{
		"ls", "ls -la /etc", "cat a.txt b.txt", "head -n 5 f", "tail -f log", "wc -l f", "stat f", "file f",
		"du -sh .", "df -h", "tree -L 2", "realpath x", "readlink -f x", "basename a/b", "dirname a/b", "pwd",
		"grep -rn foo src", "rg -n --glob '*.go' foo", "fd -e go", "find . -name '*.go' -type f -mtime -7",
		"which go", "type ls", "whereis ls", "sort -k2,2n -t, f", "uniq -c f", "cut -d: -f1 /etc/passwd",
		"tr a-z A-Z", "nl f", "tac f", "column -t f", "diff a b", "comm -12 a b", "jq .name f.json", "date",
		"date -u +%s", "whoami", "id", "uname -a", "hostname", "hostname -I", "uptime", "free -m", "ps aux",
		"printenv HOME", "echo hi", "printf '%s\\n' hi", "cd src",
		"cd src && ls -la", "grep foo f | sort | uniq -c | sort -rn | head", "ls; pwd", "(cd src; ls)",
		"grep foo < f", "ls 2>/dev/null", "ls >/dev/null 2>&1", "ls &>/dev/null", "wc -l <<< 'a b'",
		"find . -newermt 2026-01-01 -print0", "find . \\( -name a -o -name b \\) -print", "rg --no-heading foo",
		"date --iso-8601=seconds", "date -Iseconds", "sort -- -f", "uniq - ", "time ls",
	} {
		assert.True(t, readsOnly(t, line), line)
	}
}

// What makes a reader's line more than a read: a call that is not plain, a
// program not on the list, or an option of a dual-use reader that writes or
// runs (ADR-0090 point 2).
func TestWhatWritesRunsOrIsNotPlainIsNotARead(t *testing.T) {
	for line, why := range map[string]string{
		"rm f":                         "not a reader",
		"sed -n 1p f":                  "dual-use, not listed",
		"git status":                   "dual-use, not listed",
		"curl https://x":               "the network",
		"tee f":                        "writes",
		"ls > out":                     "a redirect that writes a file",
		"ls >> out":                    "an appending redirect",
		"ls 2> err":                    "stderr to a file",
		"cat f <> g":                   "opened for writing",
		"ls >&3":                       "to another descriptor",
		"sudo ls":                      "escalated",
		"timeout 5 ls":                 "wrapped",
		"nice ls":                      "wrapped",
		"LC_ALL=C sort f":              "an environment",
		"/bin/ls":                      "a path",
		"./ls":                         "a path",
		"ssh h ls":                     "another host",
		"ls | make":                    "one of the commands is not a reader",
		"cat f && make":                "one of the commands is not a reader",
		"source x":                     "a script",
		"find . -delete":               "find deletes",
		"find . -fprint out":           "find writes",
		"find . -fprint0 out":          "find writes",
		"find . -fprintf out %p":       "find writes",
		"find . -fls out":              "find writes",
		"find . -newer f -fls out":     "a write after a test",
		"find . -name x -quit -delete": "a write after an action",
		"find . -fnew":                 "a primary pao does not list",
		"find . -maxdepth":             "a value missing",
		"fd -x rm":                     "fd runs",
		"fd -X rm":                     "fd runs",
		"fd --exec rm":                 "fd runs",
		"fd --exec-batch rm":           "fd runs",
		"fd --exec=rm":                 "fd runs",
		"fd -Hx rm":                    "fd runs, in a cluster",
		"fd --batch-size 3":            "fd's exec option",
		"rg --pre cat foo":             "rg runs",
		"rg --pre=cat foo":             "rg runs",
		"rg -z foo":                    "rg decompresses",
		"rg --search-zip foo":          "rg decompresses",
		"rg --hostname-bin=x foo":      "rg runs",
		"rg --no-search-zip --pre x f": "a negation does not cover what follows",
		"rg --pr=cat foo":              "a long option cut short",
		"sort -o out f":                "sort writes",
		"sort -no out f":               "sort writes, in a cluster",
		"sort --output=out f":          "sort writes",
		"sort --output out f":          "sort writes",
		"sort --compress-program=gz f": "sort runs",
		"sort -T /tmp f":               "sort writes there",
		"sort --rev f":                 "a long option cut short",
		"uniq in out":                  "uniq writes its second file",
		"uniq -c in out":               "uniq writes its second file",
		"tree -o out":                  "tree writes",
		"tree -R -H . ":                "tree writes into every directory",
		"tree -aR":                     "tree writes, in a cluster",
		"file -C -m magic":             "file writes",
		"file --compile":               "file writes",
		"file -p f":                    "file sets times",
		"file -z f":                    "file decompresses",
		"file -S f":                    "file's sandbox lifted",
		"date -s 2026-01-01":           "date sets the clock",
		"date --set=x":                 "date sets the clock",
		"date 010112002026":            "date sets the clock",
		"date +%s +%s":                 "one format only",
		"hostname newname":             "hostname sets",
		"hostname -F f":                "hostname sets",
		"hostname -b":                  "hostname sets",
		"printf -v x hi":               "printf sets a variable",
		"date -d":                      "a value missing",
		"find -- . -delete":            "find reads no -- as the end of its options",
		"fd --hidden=x":                "a value given to an option that takes none",
		"sort --no-reverse f":          "sort has no negations",
		"rg --no-heading=x foo":        "a value given to a negation",
	} {
		assert.False(t, readsOnly(t, line), "%s: %s", line, why)
	}
	assert.False(t, ReadsOnly(nil), "nothing is not a read")
}

// Every dual-use reader admits only the options it lists: an option a later
// version adds is not a read until it is listed (ADR-0090 point 2).
func TestADualUseReaderAdmitsOnlyTheOptionsItLists(t *testing.T) {
	for _, name := range []string{"find", "fd", "rg", "sort", "uniq", "tree", "file", "date", "hostname", "printf"} {
		r, ok := readers[name]
		require.True(t, ok, name)
		assert.True(t, r.listed, name)
		opt := "--some-later-option"
		if r.single {
			opt = "-somelateroption"
		}
		assert.False(t, r.admits([]string{opt}), name)
		assert.False(t, r.admits([]string{"-%"}), name)
	}
	for _, name := range []string{"sed", "awk", "env", "xargs", "sudo", "git", "tee", "curl", "wget", "ip"} {
		_, ok := readers[name]
		assert.False(t, ok, "%s is dual-use and not a reader", name)
	}
}

// Each part of a call that makes it more than plain is enough on its own.
func TestEachPartOfACallThatIsNotPlainIsEnough(t *testing.T) {
	plain := Command{Binary: "cat", Args: []string{"f"}}
	require.True(t, ReadsOnly([]Command{plain}))
	for name, change := range map[string]func(*Command){
		"another host":   func(c *Command) { c.Host = "h" },
		"a login user":   func(c *Command) { c.User = "u" },
		"an ssh hop":     func(c *Command) { c.Hops = []Hop{{Host: "h"}} },
		"sudo":           func(c *Command) { c.Sudo = true },
		"sudo as a user": func(c *Command) { c.SudoUser = "u" },
		"a wrapper":      func(c *Command) { c.Via = []Wrapper{{Name: "nohup"}} },
		"an environment": func(c *Command) { c.Env = []Assign{{Name: "A", Value: "b"}} },
		"a script":       func(c *Command) { c.Script = "x.sh" },
		"a path":         func(c *Command) { c.Binary = "/bin/cat" },
		"a redirect":     func(c *Command) { c.Redirects = []Redirect{{Op: ">", Target: "out"}} },
	} {
		c := plain
		change(&c)
		assert.False(t, ReadsOnly([]Command{c}), name)
	}
}
