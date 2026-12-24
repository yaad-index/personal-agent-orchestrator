package daemon

import "strings"

// paneEnvKept says whether a variable of pao's own environment is given to
// the tmux server every agent runs under: what a program needs to run as the
// node user and to read and print text, never a credential, a socket or
// another program's settings. What an agent needs beyond that, pao gives its
// session by name.
func paneEnvKept(name string) bool {
	switch name {
	case "PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LANGUAGE", "TZ", "TMPDIR", "TERM":
		return true
	}
	return strings.HasPrefix(name, "LC_")
}

// serverEnv is what of environ (KEY=value entries) kept keeps.
func serverEnv(environ []string, kept func(string) bool) []string {
	out := []string{}
	for _, kv := range environ {
		if name, _, ok := strings.Cut(kv, "="); ok && kept(name) {
			out = append(out, kv)
		}
	}
	return out
}
