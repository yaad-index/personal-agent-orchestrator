package action

import (
	"errors"
	"fmt"
	"net"
	"path"
	"regexp"
	"slices"
	"strings"
)

// LocalHost is the host a command run on the node itself is matched as.
const LocalHost = "localhost"

// Grant is what one carried tag admits on one host (ADR-0063 point 1,
// ADR-0074 point 2): reaching Host as User, the commands Allow admits, less
// those Deny refuses. It is built from a tag's Scope for each host the tag
// names; the connection to the host is its Conn.
type Grant struct {
	// Host is the address it reaches.
	Host string
	// User is the login user on Host.
	User string
	// Allow are the commands it admits. A command no rule admits in full is
	// not admitted.
	Allow []Allow
	// Deny is the not-allowed set (point 2): commands refused outright even
	// where a rule admits them, the operator's own included.
	Deny []Deny
}

// Scope is a tag's command scope (ADR-0074 point 2): the hosts it reaches,
// each as user@address, and the one allow and deny set that applies on every
// one of them. It is node configuration (ADR-0063 point 9).
type Scope struct {
	// Hosts are the hosts it reaches, each user@address, each with its
	// connection in the node's hosts map.
	Hosts []string `yaml:"hosts"`
	Allow []Allow  `yaml:"allow"`
	Deny  []Deny   `yaml:"deny"`
}

// On is the scope as a grant on one of its hosts.
func (s Scope) On(t Target) Grant {
	return Grant{Host: t.Host, User: t.User, Allow: s.Allow, Deny: s.Deny}
}

// Validate reports whether s is a whole scope: at least one host, each named
// once as user@address, and well-formed rules.
func (s Scope) Validate() error {
	var errs []error
	if len(s.Hosts) == 0 {
		errs = append(errs, errors.New("hosts: names no host"))
	}
	seen := map[string]bool{}
	for _, h := range s.Hosts {
		t, err := ParseTarget(h)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("hosts: %w", err))
		case seen[t.String()]:
			errs = append(errs, fmt.Errorf("hosts: %s is named twice", h))
		}
		seen[t.String()] = true
	}
	for i, a := range s.Allow {
		if err := a.validate(); err != nil {
			errs = append(errs, fmt.Errorf("allow %d: %w", i+1, err))
		}
	}
	for i, d := range s.Deny {
		if strings.TrimSpace(d.Binary) == "" {
			errs = append(errs, fmt.Errorf("deny %d: no binary", i+1))
		}
	}
	return errors.Join(errs...)
}

// Target is a host as the exec tool reaches it: a login user at an address.
type Target struct {
	User string
	Host string
}

func (t Target) String() string { return t.User + "@" + t.Host }

// ParseTarget reads user@address: a login user name, and a host name or a
// dotted IPv4 address. The address is kept as written, lower-cased.
func ParseTarget(s string) (Target, error) {
	user, host, ok := strings.Cut(s, "@")
	if !ok {
		return Target{}, fmt.Errorf("%q is not user@address", s)
	}
	host = strings.ToLower(host)
	var errs []error
	if !grantUserPattern.MatchString(user) {
		errs = append(errs, fmt.Errorf("%q: user %q is not a login user name", s, user))
	}
	if !hostPattern.MatchString(host) || (numericHost(host) && !dottedQuad(host)) {
		errs = append(errs, fmt.Errorf("%q: %q is not a host name or a dotted IPv4 address", s, host))
	}
	if err := errors.Join(errs...); err != nil {
		return Target{}, err
	}
	return Target{User: user, Host: host}, nil
}

// Conn is how pao connects to one host (ADR-0074 point 3): the port, the
// grammar of the login shell, the pinned host key and the key pao holds.
type Conn struct {
	// Port is the ssh port; empty for 22.
	Port string `yaml:"port"`
	// Shell is the grammar of the login user's shell on the host, which
	// parses the command pao sends: posix (the default) or bash.
	Shell string `yaml:"shell"`
	// Key names the secret holding the private key pao connects with,
	// resolved for each run alone and never given to an agent (ADR-0064
	// point 4).
	Key string `yaml:"key"`
	// KnownHosts are the host key lines pao trusts for the host, in
	// known_hosts form under its bare address, whatever the port. pao never
	// trusts the first key a host offers.
	KnownHosts string `yaml:"known_hosts"`
}

// Validate reports whether c is a whole connection to t, and normalizes its
// defaults.
func (c *Conn) Validate(t Target) error {
	var errs []error
	if c.Port != "" && !portPattern.MatchString(c.Port) {
		errs = append(errs, fmt.Errorf("port %q is not a number", c.Port))
	}
	if c.Key == "" {
		errs = append(errs, errors.New("no key is named"))
	}
	if err := knownHosts(c.KnownHosts, t.Host); err != nil {
		errs = append(errs, err)
	}
	switch c.Shell {
	case "":
		c.Shell = "posix"
	case "posix", "bash":
	default:
		errs = append(errs, fmt.Errorf("shell %q is not posix or bash", c.Shell))
	}
	return errors.Join(errs...)
}

// Allow admits one binary, with only the components it names (ADR-0063 point
// 3): a component it does not name is not admitted.
type Allow struct {
	// Binary is the program, exactly as the command names it: a name, or a
	// path.
	Binary string `yaml:"binary" json:"binary"`
	// Sudo admits the command run under sudo as this user ("root" for sudo's
	// default), as well as without sudo. Empty admits it only without sudo.
	Sudo string `yaml:"sudo" json:"sudo,omitempty"`
	// Subcommands, when set, are the first positional arguments admitted, and
	// one of them must be given.
	Subcommands []string `yaml:"subcommands" json:"subcommands,omitempty"`
	// Flags are the options admitted that take no value, as written: -y,
	// --quiet. A cluster of short ones (-yq) is admitted when each one is.
	Flags []string `yaml:"flags" json:"flags,omitempty"`
	// Options are the options admitted that take a value, with the values
	// admitted, each a pattern (see Args). The value follows as the next
	// argument, or after '=' for a long option.
	Options map[string][]string `yaml:"options" json:"options,omitempty"`
	// AnyFlags admits every option, none taking a value. It trusts the binary
	// with whatever its options can do.
	AnyFlags bool `yaml:"any_flags" json:"any_flags,omitempty"`
	// Args are patterns the remaining positional arguments must each match: *
	// is any run of characters and ? any one, nothing else is special. Empty
	// admits none.
	Args []string `yaml:"args" json:"args,omitempty"`
	// Env are the environment assignments admitted: NAME for any value, or
	// NAME=VALUE for exactly that one.
	Env []string `yaml:"env" json:"env,omitempty"`
	// Via are the wrappers admitted around it, by name: timeout, nice, nohup.
	Via []string `yaml:"via" json:"via,omitempty"`
	// Redirects are patterns over each redirection as written, fd, operator
	// and target together: 2>&1, >/var/log/*.
	Redirects []string `yaml:"redirects" json:"redirects,omitempty"`
}

// Deny refuses a binary, or a binary with a subcommand, flag or argument it
// names. Unlike an Allow, a component it leaves out matches anything, and it
// reads every argument, since without knowing which options take a value it
// cannot tell a subcommand from an option's value; the binary is matched by
// name, whatever path the command runs it by. A deny errs towards refusing.
type Deny struct {
	Binary string `yaml:"binary" json:"binary"`
	// Subcommands refuses the command when any argument is one of them.
	Subcommands []string `yaml:"subcommands" json:"subcommands,omitempty"`
	// Flags refuses it when any argument gives one of them: as written, a
	// long one with a value after '=' or abbreviated, a short one inside a
	// cluster.
	Flags []string `yaml:"flags" json:"flags,omitempty"`
	// Args refuses it when any argument matches one of these patterns.
	Args []string `yaml:"args" json:"args,omitempty"`
	// Sudo refuses it only under sudo: "any", or the user it runs as.
	Sudo string `yaml:"sudo" json:"sudo,omitempty"`
}

var (
	grantUserPattern = regexp.MustCompile(`^[a-z_][a-z0-9_.-]*$`)
	envNamePattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(=.*)?$`)
	wrapperNames     = set("timeout", "nice", "nohup")
)

// numericHost reports whether host is made only of numbers, decimal or 0x
// hex, which a resolver may read as an address in a form other than a dotted
// quad: 2130706433 and 0x7f000001 are both 127.0.0.1.
func numericHost(host string) bool {
	for _, p := range strings.Split(host, ".") {
		hex := strings.HasPrefix(p, "0x") || strings.HasPrefix(p, "0X")
		digits := strings.TrimLeft(strings.TrimPrefix(strings.TrimPrefix(p, "0x"), "0X"), "0123456789abcdefABCDEF")
		if p == "" || digits != "" || (!hex && strings.ContainsAny(p, "abcdefABCDEF")) {
			return false
		}
	}
	return true
}

// dottedQuad reports whether host is an IPv4 address written as four decimal
// numbers, the one numeric form a grant accepts: ParseIP reads IPv4 in no
// other form, and the host pattern keeps out IPv6.
func dottedQuad(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.To4() != nil
}

// knownHosts checks the pinned host key lines: at least one, each a plain
// line naming hosts in the clear (no marker such as @cert-authority, no hashed
// name), and one of them naming host. pao checks the key under host's name
// alone, whatever the port or address it connects to.
func knownHosts(lines, host string) error {
	named := false
	for _, line := range strings.Split(lines, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		switch {
		case strings.HasPrefix(f[0], "@"):
			return fmt.Errorf("known_hosts: a %s line; pin the host's own key", f[0])
		case strings.HasPrefix(f[0], "|"):
			return errors.New("known_hosts: a hashed host name; write the host's name in the clear")
		case len(f) < 3:
			return fmt.Errorf("known_hosts: %q is not a host, a key type and a key", line)
		}
		if slices.ContainsFunc(strings.Split(f[0], ","), func(h string) bool { return strings.EqualFold(h, host) }) {
			named = true
		}
	}
	if !named {
		return fmt.Errorf("known_hosts: no key is pinned for %s (write it under the bare name, with no port): pao never trusts the first key a host offers", host)
	}
	return nil
}

func (a Allow) validate() error {
	if strings.TrimSpace(a.Binary) == "" {
		return errors.New("no binary")
	}
	if a.Sudo != "" && a.Sudo != "root" && !grantUserPattern.MatchString(a.Sudo) {
		return fmt.Errorf("sudo %q is not a user name", a.Sudo)
	}
	for _, f := range a.Flags {
		if !strings.HasPrefix(f, "-") || f == "-" || f == "--" {
			return fmt.Errorf("flag %q is not an option", f)
		}
	}
	for o := range a.Options {
		if !strings.HasPrefix(o, "-") || o == "-" || o == "--" {
			return fmt.Errorf("option %q is not an option", o)
		}
		if slices.Contains(a.Flags, o) {
			return fmt.Errorf("%q is both a flag and an option", o)
		}
	}
	for _, e := range a.Env {
		if !envNamePattern.MatchString(e) {
			return fmt.Errorf("env %q is not NAME or NAME=VALUE", e)
		}
	}
	for _, w := range a.Via {
		if !wrapperNames[w] {
			return fmt.Errorf("via %q is not timeout, nice or nohup", w)
		}
	}
	return nil
}

// Effect is what the grants say of an action.
type Effect int

const (
	// NotAdmitted means no grant admits it in full: it is out of scope and
	// goes on to the gate.
	NotAdmitted Effect = iota
	// Admitted means every command it runs is admitted by a grant for the
	// host it runs on, and none is denied.
	Admitted
	// Denied means a grant's deny set refuses one of its commands: refused
	// outright, never asked.
	Denied
)

// Outcome is the grants' answer, with the reason for anything short of
// admitted, by class and component, never the rule that matched (ADR-0063
// point 8).
type Outcome struct {
	Effect Effect
	Reason *Refusal
}

// Check matches commands against grants: each command, and each ssh hop it
// crosses, must be reached through a grant for its host and login user, every
// command must be admitted by one of those grants, and a deny in any of them
// refuses it.
func Check(cmds []Command, grants []Grant) Outcome {
	if len(cmds) == 0 {
		return Outcome{Effect: NotAdmitted, Reason: refuse(ClassSyntax, "", "nothing to run")}
	}
	var missing *Refusal
	for _, c := range cmds {
		if r := reached(c, grants); r != nil {
			missing = first(missing, r)
			continue
		}
		applicable := forHost(c.Host, c.User, grants)
		for _, g := range applicable {
			if d, ok := g.denies(c); ok {
				return Outcome{Effect: Denied, Reason: withHost(refuse(ClassDenied, d, "the grant's not-allowed set refuses it"), c.Host)}
			}
		}
		var best *Refusal
		admitted := false
		for _, g := range applicable {
			r := g.admits(c)
			if r == nil {
				admitted = true
				break
			}
			best = first(best, r)
		}
		if !admitted {
			missing = first(missing, withHost(best, c.Host))
		}
	}
	if missing != nil {
		return Outcome{Effect: NotAdmitted, Reason: missing}
	}
	return Outcome{Effect: Admitted}
}

func first(have, r *Refusal) *Refusal {
	if have != nil {
		return have
	}
	return r
}

func withHost(r *Refusal, host string) *Refusal {
	if r != nil && host != "" {
		r.Host = host
	}
	return r
}

// reached reports why c cannot be reached through the grants, if it cannot:
// every hop it crosses needs a grant for that host and user, and a hop's own
// wrappers and redirections are not admitted.
func reached(c Command, grants []Grant) *Refusal {
	for _, h := range c.Hops {
		if r := oneUser(h.Host, h.User, grants); r != nil {
			return r
		}
		if len(h.Via) > 0 {
			return refuse(ClassNotAdmitted, h.Via[0].Name, "a wrapper around ssh itself")
		}
		if len(h.Redirects) > 0 {
			return refuse(ClassNotAdmitted, redirect(h.Redirects[0]), "a redirection of ssh itself")
		}
	}
	return oneUser(c.Host, c.User, grants)
}

// oneUser reports why host cannot be reached as one login user through the
// grants, if it cannot: none reaches it as user, or the command names no user
// and the grants for host name more than one, so which one it runs as is not
// decided (ADR-0063 point 5c).
func oneUser(host, user string, grants []Grant) *Refusal {
	name := host
	if name == "" {
		name = LocalHost
	}
	gs := forHost(host, user, grants)
	if len(gs) == 0 {
		return withHost(refuse(ClassNoGrant, who(user, name), "no grant reaches this host as this user"), host)
	}
	for _, g := range gs[1:] {
		if g.User != gs[0].User {
			return withHost(refuse(ClassNoGrant, name, "grants for this host name more than one login user, and the command names none"), host)
		}
	}
	return nil
}

func who(user, host string) string {
	if user == "" {
		return host
	}
	return user + "@" + host
}

// forHost are the grants for host as user. A command that names no user takes
// the grant's: pao connects as the grant's login user.
func forHost(host, user string, grants []Grant) []Grant {
	if host == "" {
		host = LocalHost
	}
	var out []Grant
	for _, g := range grants {
		if g.Host == host && (user == "" || user == g.User) {
			out = append(out, g)
		}
	}
	return out
}

// denies reports whether a deny rule refuses c, naming the component that
// matched.
func (g Grant) denies(c Command) (string, bool) {
	for _, d := range g.Deny {
		// by name, so a path to the same program does not slip past it
		if path.Base(d.Binary) != path.Base(c.Binary) {
			continue
		}
		if d.Sudo != "" && (!c.Sudo || (d.Sudo != "any" && d.Sudo != sudoUser(c))) {
			continue
		}
		args := c.Args
		if c.Script != "" {
			args = append([]string{c.Script}, args...)
		}
		if len(d.Subcommands) == 0 && len(d.Flags) == 0 && len(d.Args) == 0 {
			return c.Binary, true
		}
		for _, a := range args {
			switch {
			case slices.Contains(d.Subcommands, a):
				return c.Binary + " " + a, true
			case d.flagged(a):
				return c.Binary + " " + a, true
			case slices.ContainsFunc(d.Args, func(p string) bool { return globMatch(p, a) }):
				return c.Binary + " " + a, true
			}
		}
	}
	return "", false
}

// flagged reports whether arg gives one of the denied flags in any form a
// program reads it: as written, a long one with a value after '=' or cut short
// to a prefix (getopt takes an unambiguous one), or a short one inside a
// cluster (-rf gives -f).
func (d Deny) flagged(arg string) bool {
	if len(arg) < 2 || arg[0] != '-' {
		return false
	}
	if slices.Contains(d.Flags, arg) {
		return true
	}
	if strings.HasPrefix(arg, "--") {
		name, _, _ := strings.Cut(arg, "=")
		return len(name) > 2 && slices.ContainsFunc(d.Flags, func(f string) bool {
			return strings.HasPrefix(f, "--") && strings.HasPrefix(f, name)
		})
	}
	for _, r := range arg[1:] {
		if slices.Contains(d.Flags, "-"+string(r)) {
			return true
		}
	}
	return false
}

func sudoUser(c Command) string {
	if c.SudoUser == "" {
		return "root"
	}
	return c.SudoUser
}

// admits returns nil when a rule of g admits c in full, or the first component
// the closest rule does not admit.
func (g Grant) admits(c Command) *Refusal {
	if c.Script != "" {
		// What runs is the script's code, which a rule over the command line
		// cannot see (ADR-0063 point 7).
		return notAdmitted(c.Script, "a script, whose code a rule does not see")
	}
	var best *Refusal
	for _, a := range g.Allow {
		if a.Binary != c.Binary {
			continue
		}
		r := a.admits(c)
		if r == nil {
			return nil
		}
		best = first(best, r)
	}
	if best == nil {
		name := c.Binary
		if c.Sudo {
			name = "sudo " + name
		}
		return refuse(ClassNotAdmitted, c.Binary, "no rule admits "+name)
	}
	return best
}

func notAdmitted(component, detail string) *Refusal {
	return refuse(ClassNotAdmitted, component, detail)
}

func (a Allow) admits(c Command) *Refusal {
	switch {
	case c.Sudo && a.Sudo == "":
		return notAdmitted("sudo", "run under sudo")
	case c.Sudo && a.Sudo != sudoUser(c):
		return notAdmitted("sudo -u "+sudoUser(c), "run under sudo as this user")
	}
	for _, w := range c.Via {
		if !slices.Contains(a.Via, w.Name) {
			return notAdmitted(w.Name, "a wrapper")
		}
	}
	for _, e := range c.Env {
		if !slices.Contains(a.Env, e.Name) && !slices.Contains(a.Env, e.Name+"="+e.Value) {
			return notAdmitted(e.Name, "an environment assignment")
		}
	}
	for _, r := range c.Redirects {
		s := redirect(r)
		if !slices.ContainsFunc(a.Redirects, func(p string) bool { return globMatch(p, s) }) {
			return notAdmitted(s, "a redirection")
		}
	}
	return a.admitsArgs(c.Args)
}

func redirect(r Redirect) string {
	return r.FD + r.Op + r.Target
}

// admitsArgs walks the arguments as the rule reads them: options by Flags and
// Options, the first positional as a subcommand when the rule names any, the
// rest against Args.
func (a Allow) admitsArgs(args []string) *Refusal {
	positional := false // after "--"
	sub := len(a.Subcommands) == 0
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !positional && arg == "--" {
			positional = true
			continue
		}
		if !positional && len(arg) > 1 && arg[0] == '-' {
			n, r := a.admitsOption(args, i)
			if r != nil {
				return r
			}
			i += n
			continue
		}
		if !sub {
			if !slices.Contains(a.Subcommands, arg) {
				return notAdmitted(arg, "a subcommand")
			}
			sub = true
			continue
		}
		if !slices.ContainsFunc(a.Args, func(p string) bool { return globMatch(p, arg) }) {
			return notAdmitted(arg, "an argument")
		}
	}
	if !sub {
		return notAdmitted("", "no subcommand, where the rule admits only "+strings.Join(a.Subcommands, ", "))
	}
	return nil
}

// admitsOption checks the option at args[i], returning how many further
// arguments it consumed as its value.
func (a Allow) admitsOption(args []string, i int) (int, *Refusal) {
	arg := args[i]
	if slices.Contains(a.Flags, arg) {
		return 0, nil
	}
	if values, ok := a.Options[arg]; ok {
		if i+1 >= len(args) {
			return 0, notAdmitted(arg, "an option missing its value")
		}
		if !slices.ContainsFunc(values, func(p string) bool { return globMatch(p, args[i+1]) }) {
			return 0, notAdmitted(arg+" "+args[i+1], "an option's value")
		}
		return 1, nil
	}
	if name, value, ok := strings.Cut(arg, "="); ok && strings.HasPrefix(arg, "--") {
		if values, ok := a.Options[name]; ok {
			if !slices.ContainsFunc(values, func(p string) bool { return globMatch(p, value) }) {
				return 0, notAdmitted(arg, "an option's value")
			}
			return 0, nil
		}
		if a.AnyFlags {
			return 0, nil
		}
		return 0, notAdmitted(arg, "an option")
	}
	if a.AnyFlags {
		return 0, nil
	}
	// a cluster of short flags, each admitted
	if len(arg) > 2 && arg[1] != '-' {
		for _, r := range arg[1:] {
			if !slices.Contains(a.Flags, "-"+string(r)) {
				return 0, notAdmitted(arg, "an option")
			}
		}
		return 0, nil
	}
	return 0, notAdmitted(arg, "an option")
}

// globMatch matches s against a pattern where * is any run of characters and
// ? any one; nothing else is special.
func globMatch(pattern, s string) bool {
	px, sx := 0, 0
	star, mark := -1, 0
	for sx < len(s) {
		switch {
		case px < len(pattern) && pattern[px] == '*':
			star, mark = px, sx
			px++
		case px < len(pattern) && (pattern[px] == '?' || pattern[px] == s[sx]):
			px++
			sx++
		case star >= 0:
			px = star + 1
			mark++
			sx = mark
		default:
			return false
		}
	}
	for px < len(pattern) && pattern[px] == '*' {
		px++
	}
	return px == len(pattern)
}
