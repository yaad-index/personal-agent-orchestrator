package action

import (
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// sshFlags are the ssh options that take no value and change nothing about
// where it connects or what runs on either side.
const sshFlags = "Tnq46C"

// sshOptions are the -o keys pao allows, lowercased: none runs a command or
// changes the destination.
var sshOptions = set("batchmode", "connecttimeout", "serveraliveinterval", "serveralivecountmax")

var (
	hostPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	userPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
	portPattern = regexp.MustCompile(`^[0-9]{1,5}$`)
)

// sshCall follows ssh to the command it runs on the remote host. That command
// is the trailing arguments joined with spaces, which the remote login shell
// parses again, so it is parsed again here: authorization is over what the
// remote shell runs, never the locally quoted argument (ADR-0063 point 5a).
// Only options that cannot run a command on this side or move the destination
// are allowed (point 5b). ssh reads options after the destination too, up to
// the first word that is not one, so both runs are checked.
func (f frame) sshCall(argv []string, rs []Redirect, depth int, out *[]Command) error {
	if f.sudo {
		return f.refuse(ClassSSH, "sudo", "ssh under sudo connects with root's identity and configuration")
	}
	if len(f.env) > 0 {
		return f.refuse(ClassSSH, f.env[0].Name, "an environment assignment to ssh itself")
	}
	h := Hop{Via: f.via, Redirects: rs}
	var dest string
	terminated := false
	i := 1
	for ; i < len(argv); i++ {
		a := argv[i]
		if terminated || a == "" || a[0] != '-' || a == "-" {
			if dest != "" {
				break // the remote command begins
			}
			dest = a
			continue
		}
		if a == "--" {
			terminated = true
			continue
		}
		switch k := a[1]; k {
		case 'p', 'l', 'o':
			v := a[2:]
			if v == "" {
				if i+1 >= len(argv) {
					return f.refuse(ClassSSH, a, "an ssh option missing its value")
				}
				i++
				v = argv[i]
			}
			if err := f.sshOption(&h, k, v); err != nil {
				return err
			}
		default:
			for _, r := range a[1:] {
				if !strings.ContainsRune(sshFlags, r) {
					return f.refuse(ClassSSH, a, "an ssh option pao does not allow")
				}
			}
			h.Options = append(h.Options, a)
		}
	}
	if dest == "" {
		return f.refuse(ClassSSH, "ssh", "ssh with no destination")
	}
	if err := f.sshDestination(&h, dest); err != nil {
		return err
	}
	rest := argv[i:]
	if len(rest) == 0 {
		return f.refuse(ClassInterpreter, "ssh "+dest, "ssh with no command opens a remote shell")
	}
	remote := frame{host: h.Host, user: h.User, hops: append(slices.Clone(f.hops), h)}
	cmds, err := parseLine(strings.Join(rest, " "), syntax.LangBash, remote, depth+1)
	if err != nil {
		return err
	}
	*out = append(*out, cmds...)
	return nil
}

func (f frame) sshOption(h *Hop, k byte, v string) error {
	switch k {
	case 'p':
		return f.sshPort(h, v)
	case 'l':
		return f.sshUser(h, v)
	}
	key, val, ok := strings.Cut(v, "=")
	if !ok {
		key, val, ok = strings.Cut(v, " ")
	}
	key, val = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(val)
	switch {
	case !ok || val == "":
		return f.refuse(ClassSSH, "-o "+v, "an ssh option missing its value")
	case key == "port":
		return f.sshPort(h, val)
	case key == "user":
		return f.sshUser(h, val)
	case !sshOptions[key]:
		return f.refuse(ClassSSH, "-o "+v, "an ssh option pao does not allow")
	}
	h.Options = append(h.Options, "-o "+v)
	return nil
}

func (f frame) sshPort(h *Hop, p string) error {
	if !portPattern.MatchString(p) {
		return f.refuse(ClassSSH, p, "an ssh port that is not a number")
	}
	if h.Port != "" && h.Port != p {
		return f.refuse(ClassSSH, p, "two different ssh ports")
	}
	h.Port = p
	return nil
}

// sshUser sets the login user once: every way of naming it (user@, -l, -o
// User) must name the same one (point 5c).
func (f frame) sshUser(h *Hop, u string) error {
	if !userPattern.MatchString(u) {
		return f.refuse(ClassSSH, u, "an ssh login user pao does not accept")
	}
	if h.User != "" && h.User != u {
		return f.refuse(ClassSSH, u, "two different ssh login users")
	}
	h.User = u
	return nil
}

func (f frame) sshDestination(h *Hop, dest string) error {
	d := dest
	uri := strings.HasPrefix(d, "ssh://")
	if uri {
		d = strings.TrimPrefix(d, "ssh://")
	}
	if at := strings.LastIndex(d, "@"); at >= 0 {
		if err := f.sshUser(h, d[:at]); err != nil {
			return err
		}
		d = d[at+1:]
	}
	if uri {
		if host, port, ok := strings.Cut(d, ":"); ok {
			if err := f.sshPort(h, port); err != nil {
				return err
			}
			d = host
		}
	}
	if !hostPattern.MatchString(d) {
		return f.refuse(ClassSSH, dest, "an ssh destination pao does not accept")
	}
	h.Host = d
	return nil
}
