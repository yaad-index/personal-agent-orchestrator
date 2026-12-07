package action

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pkg admits package maintenance on web1 as deploy, and refuses a purge.
func pkg() Grant {
	return Grant{Host: "web1", User: "deploy", Allow: []Allow{{
		Binary:      "apt-get",
		Sudo:        "root",
		Subcommands: []string{"update", "upgrade", "install", "purge"},
		Flags:       []string{"-y", "-q", "--no-install-recommends"},
		Options:     map[string][]string{"-t": {"bookworm-*"}, "--target-release": {"bookworm-*"}},
		Args:        []string{"*"},
		Env:         []string{"DEBIAN_FRONTEND=noninteractive", "LANG"},
		Via:         []string{"timeout"},
		Redirects:   []string{"2>&1", ">/var/log/maint/*"},
	}, {Binary: "uptime"}}, Deny: []Deny{{Binary: "apt-get", Subcommands: []string{"purge"}}}}
}

func check(t *testing.T, line string, grants ...Grant) Outcome {
	t.Helper()
	return Check(parse(t, line), grants)
}

func TestACommandEveryComponentOfWhichARuleAdmitsIsAdmitted(t *testing.T) {
	for _, line := range []string{
		`ssh deploy@web1 "sudo apt-get install -y -t bookworm-backports nginx"`,
		`ssh deploy@web1 "sudo apt-get -yq upgrade"`,
		`ssh deploy@web1 "sudo apt-get install --target-release=bookworm-security -- -odd-name"`,
		`ssh deploy@web1 "DEBIAN_FRONTEND=noninteractive LANG=C timeout 600 sudo apt-get update > /var/log/maint/u.log 2>&1"`,
		`ssh deploy@web1 "sudo apt-get update && sudo apt-get upgrade -y; uptime"`,
		`ssh web1 uptime`,
	} {
		o := check(t, line, pkg())
		assert.Equal(t, Admitted, o.Effect, line)
		assert.Nil(t, o.Reason, line)
	}
}

func TestAComponentNoRuleAdmitsIsNotAdmittedAndNamed(t *testing.T) {
	for line, component := range map[string]string{
		`ssh web1 "sudo apt-get install --force-yes x"`:                  "--force-yes",
		`ssh web1 "sudo apt-get -o APT::Update::Pre-Invoke::=sh update"`: "-o",
		`ssh web1 "sudo apt-get -yz update"`:                             "-yz",
		`ssh web1 "sudo -u ops apt-get update"`:                          "sudo -u ops",
		`ssh web1 "sudo apt-get remove x"`:                               "remove",
		`ssh web1 "LD_PRELOAD=/x.so sudo apt-get update"`:                "LD_PRELOAD",
		`ssh web1 "DEBIAN_FRONTEND=dialog sudo apt-get update"`:          "DEBIAN_FRONTEND",
		`ssh web1 "sudo apt-get update > /etc/apt/sources.list"`:         ">/etc/apt/sources.list",
		`ssh web1 "nice sudo apt-get update"`:                            "nice",
		`ssh web1 "sudo apt-get install -t sid x"`:                       "-t sid",
		`ssh web1 "sudo apt-get install --target-release=sid x"`:         "--target-release=sid",
		`ssh web1 "sudo apt-get install -t"`:                             "-t",
		`ssh web1 "sudo apt-get"`:                                        "",
		`ssh web1 "rm -rf /"`:                                            "rm",
		`ssh web1 "sudo bash maint.sh"`:                                  "maint.sh",
		`ssh web1 "uptime -p"`:                                           "-p",
		`ssh web1 "uptime now"`:                                          "now",
		`ssh web1 "/usr/bin/apt-get update"`:                             "/usr/bin/apt-get",
	} {
		o := check(t, line, pkg())
		assert.Equal(t, NotAdmitted, o.Effect, line)
		require.NotNil(t, o.Reason, line)
		assert.Equal(t, ClassNotAdmitted, o.Reason.Class, line)
		assert.Equal(t, component, o.Reason.Component, line)
		assert.Equal(t, "web1", o.Reason.Host, line)
	}
}

func TestAnyFlagsTrustsTheBinarysOptionsButNotItsArguments(t *testing.T) {
	g := Grant{Host: LocalHost, User: "ops", Allow: []Allow{{Binary: "ls", AnyFlags: true, Args: []string{"/srv/*"}}}}
	assert.Equal(t, Admitted, check(t, "ls -la --color=auto /srv/app", g).Effect)
	o := check(t, "ls -la /etc", g)
	assert.Equal(t, NotAdmitted, o.Effect)
	assert.Equal(t, "/etc", o.Reason.Component)
	o = check(t, "ls -I /srv/x /etc", g)
	assert.Equal(t, "/etc", o.Reason.Component, "an option takes no value under any_flags, so what follows is an argument")
}

func TestARuleWithoutArgsAdmitsNone(t *testing.T) {
	g := Grant{Host: LocalHost, User: "ops", Allow: []Allow{{Binary: "uptime"}}}
	assert.Equal(t, Admitted, check(t, "uptime", g).Effect)
	assert.Equal(t, "x", check(t, "uptime x", g).Reason.Component)
}

func TestAHostOrUserNoGrantReachesIsNamed(t *testing.T) {
	for line, component := range map[string]string{
		`ssh web2 uptime`:                "web2",
		`ssh root@web1 uptime`:           "root@web1",
		`uptime`:                         "localhost",
		`ssh deploy@j "ssh web1 uptime"`: "deploy@j",
	} {
		o := check(t, line, pkg())
		assert.Equal(t, NotAdmitted, o.Effect, line)
		assert.Equal(t, ClassNoGrant, o.Reason.Class, line)
		assert.Equal(t, component, o.Reason.Component, line)
	}
	jump := Grant{Host: "j", User: "deploy", Allow: []Allow{{Binary: "true"}}}
	assert.Equal(t, Admitted, check(t, `ssh deploy@j "ssh deploy@web1 uptime"`, pkg(), jump).Effect, "each host crossed is granted")

	o := check(t, `timeout 9 ssh web1 uptime`, pkg())
	assert.Equal(t, ClassNotAdmitted, o.Reason.Class)
	assert.Equal(t, "timeout", o.Reason.Component, "a wrapper around ssh itself")
	o = check(t, `ssh web1 uptime > out`, pkg())
	assert.Equal(t, ">out", o.Reason.Component, "a redirection of ssh itself")
}

func TestTheNotAllowedSetRefusesEvenWhatARuleAdmits(t *testing.T) {
	o := check(t, `ssh web1 "sudo apt-get purge -y nginx"`, pkg())
	assert.Equal(t, Denied, o.Effect)
	assert.Equal(t, ClassDenied, o.Reason.Class)
	assert.Equal(t, "apt-get purge", o.Reason.Component)
	assert.Equal(t, "web1", o.Reason.Host)

	o = check(t, `ssh web1 "sudo apt-get update; sudo apt-get purge x; rm -rf /"`, pkg())
	assert.Equal(t, Denied, o.Effect, "one denied command denies the line, ahead of one not admitted")
}

func TestADenyReadsEveryArgumentAndTheBinaryByName(t *testing.T) {
	g := Grant{Host: LocalHost, User: "ops",
		Allow: []Allow{{Binary: "/bin/rm", AnyFlags: true, Args: []string{"*"}}, {Binary: "apt", Sudo: "root", AnyFlags: true, Args: []string{"*"}, Subcommands: []string{"install"}}},
		Deny: []Deny{
			{Binary: "rm", Flags: []string{"-r", "--recursive"}},
			{Binary: "apt", Args: []string{"*secret*"}},
			{Binary: "apt", Flags: []string{"--allow-downgrades"}, Sudo: "any"},
		}}
	for line, component := range map[string]string{
		"/bin/rm -r /srv/x":                     "/bin/rm -r",
		"/bin/rm --recursive=yes x":             "/bin/rm --recursive=yes",
		"sudo apt install mysecretpkg":          "apt mysecretpkg",
		"sudo apt install --allow-downgrades x": "apt --allow-downgrades",
	} {
		o := check(t, line, g)
		assert.Equal(t, Denied, o.Effect, line)
		assert.Equal(t, component, o.Reason.Component, line)
		assert.NotContains(t, o.Reason.Error(), "*secret*", "a reason never shows the pattern")
	}
	assert.Equal(t, Admitted, check(t, "/bin/rm /srv/x", g).Effect)

	bare := Grant{Host: LocalHost, User: "ops", Allow: []Allow{{Binary: "rm", Args: []string{"*"}}}, Deny: []Deny{{Binary: "rm"}}}
	assert.Equal(t, Denied, check(t, "rm x", bare).Effect, "a deny naming only the binary refuses every use")

	sudoOnly := Grant{Host: LocalHost, User: "ops", Allow: []Allow{{Binary: "systemctl", Sudo: "root", AnyFlags: true, Args: []string{"*"}}}, Deny: []Deny{{Binary: "systemctl", Sudo: "root"}}}
	sudoOnly.Allow = append(sudoOnly.Allow, Allow{Binary: "systemctl", AnyFlags: true, Args: []string{"*"}})
	assert.Equal(t, Admitted, check(t, "systemctl status x", sudoOnly).Effect, "a sudo-scoped deny leaves the command without sudo")
	assert.Equal(t, Denied, check(t, "sudo systemctl status x", sudoOnly).Effect)
	assert.Equal(t, Admitted, check(t, "sudo -u www systemctl status x", Grant{Host: LocalHost, User: "ops",
		Allow: []Allow{{Binary: "systemctl", Sudo: "www", AnyFlags: true, Args: []string{"*"}}},
		Deny:  []Deny{{Binary: "systemctl", Sudo: "root"}}}).Effect, "a deny for sudo as root leaves sudo as another user")
}

func TestGrantsForOneHostAreReadTogether(t *testing.T) {
	a := Grant{Host: "web1", User: "deploy", Allow: []Allow{{Binary: "uptime"}}}
	b := Grant{Host: "web1", User: "deploy", Allow: []Allow{{Binary: "df", Flags: []string{"-h"}}}, Deny: []Deny{{Binary: "uptime"}}}
	o := check(t, `ssh web1 "df -h"`, a, b)
	assert.Equal(t, Admitted, o.Effect, "a rule of either admits")
	assert.Equal(t, Denied, check(t, `ssh web1 uptime`, a, b).Effect, "a deny of either binds")
	other := Grant{Host: "web1", User: "ops", Allow: []Allow{{Binary: "reboot"}}}
	o = check(t, `ssh web1 reboot`, a, other)
	assert.Equal(t, NotAdmitted, o.Effect, "naming no user where grants name two leaves the user undecided")
	assert.Equal(t, ClassNoGrant, o.Reason.Class)
	assert.Equal(t, "web1", o.Reason.Component)
	assert.Equal(t, Admitted, check(t, `ssh ops@web1 reboot`, a, other).Effect, "naming the user decides it")
	assert.Equal(t, NotAdmitted, check(t, `ssh deploy@web1 reboot`, a, other).Effect, "and only that user's grants admit")
}

func TestASudoRuleAlsoAdmitsTheCommandWithoutSudo(t *testing.T) {
	assert.Equal(t, Admitted, check(t, `ssh web1 "apt-get update"`, pkg()).Effect)
}

func TestAScriptIsNeverAdmittedByARule(t *testing.T) {
	g := Grant{Host: LocalHost, User: "ops", Allow: []Allow{{Binary: "bash", AnyFlags: true, Args: []string{"*"}}}}
	o := check(t, "bash maint.sh", g)
	assert.Equal(t, NotAdmitted, o.Effect)
	assert.Equal(t, "maint.sh", o.Reason.Component, "what runs is the file's code, which no rule over the line sees")
}

func TestNothingToCheckIsNotAdmitted(t *testing.T) {
	assert.Equal(t, NotAdmitted, Check(nil, []Grant{pkg()}).Effect)
}

func TestAScopeIsValidated(t *testing.T) {
	g := pkg()
	ok := Scope{Hosts: []string{"deploy@web1", "deploy@web2"}, Allow: g.Allow, Deny: g.Deny}
	require.NoError(t, ok.Validate())
	assert.Equal(t, Grant{Host: "web2", User: "deploy", Allow: g.Allow, Deny: g.Deny}, ok.On(Target{User: "deploy", Host: "web2"}))

	h := []string{"u@h"}
	for name, bad := range map[string]Scope{
		"no hosts":     {},
		"no user":      {Hosts: []string{"h"}},
		"bad host":     {Hosts: []string{"u@a b"}},
		"twice":        {Hosts: []string{"u@h", "u@H"}},
		"allow binary": {Hosts: h, Allow: []Allow{{}}},
		"flag":         {Hosts: h, Allow: []Allow{{Binary: "x", Flags: []string{"y"}}}},
		"option":       {Hosts: h, Allow: []Allow{{Binary: "x", Options: map[string][]string{"--": {"*"}}}}},
		"both":         {Hosts: h, Allow: []Allow{{Binary: "x", Flags: []string{"-t"}, Options: map[string][]string{"-t": {"*"}}}}},
		"env":          {Hosts: h, Allow: []Allow{{Binary: "x", Env: []string{"1X"}}}},
		"via":          {Hosts: h, Allow: []Allow{{Binary: "x", Via: []string{"sudo"}}}},
		"sudo":         {Hosts: h, Allow: []Allow{{Binary: "x", Sudo: "a b"}}},
		"deny binary":  {Hosts: h, Deny: []Deny{{Subcommands: []string{"x"}}}},
	} {
		assert.Error(t, bad.Validate(), name)
	}
}

func TestATargetIsALoginUserAtAnAddress(t *testing.T) {
	got, err := ParseTarget("deploy@Web1.lan")
	require.NoError(t, err)
	assert.Equal(t, Target{User: "deploy", Host: "web1.lan"}, got, "the address is lower-cased")
	assert.Equal(t, "deploy@web1.lan", got.String())
	for _, bad := range []string{"", "web1", "@web1", "deploy@", "Root!@web1", "u@a b", "u@h@i", "u@-h"} {
		_, err := ParseTarget(bad)
		assert.Error(t, err, bad)
	}
}

func TestAConnectionIsValidated(t *testing.T) {
	h := Target{User: "u", Host: "h"}
	c := Conn{Key: "k", KnownHosts: "h ssh-ed25519 AAAA"}
	require.NoError(t, c.Validate(h))
	assert.Equal(t, "posix", c.Shell, "the default shell")

	for name, bad := range map[string]Conn{
		"shell":      {Shell: "zsh", Key: "k", KnownHosts: "h ssh-ed25519 AAAA"},
		"port":       {Port: "22x", Key: "k", KnownHosts: "h ssh-ed25519 AAAA"},
		"no key":     {KnownHosts: "h ssh-ed25519 AAAA"},
		"no known":   {Key: "k", KnownHosts: " \n"},
		"other host": {Key: "k", KnownHosts: "g ssh-ed25519 AAAA"},
		"with port":  {Key: "k", KnownHosts: "[h]:2222 ssh-ed25519 AAAA"},
		"ca":         {Key: "k", KnownHosts: "@cert-authority h ssh-ed25519 AAAA"},
		"hashed":     {Key: "k", KnownHosts: "|1|abc|def ssh-ed25519 AAAA"},
		"short":      {Key: "k", KnownHosts: "h ssh-ed25519"},
	} {
		assert.Error(t, bad.Validate(h), name)
	}
}

func TestGlobMatchHasOnlyStarAndQuestion(t *testing.T) {
	for _, c := range []struct {
		p, s string
		ok   bool
	}{
		{"*", "", true}, {"*", "a/b", true}, {"bookworm-*", "bookworm-backports", true},
		{"bookworm-*", "sid", false}, {"a?c", "abc", true}, {"a?c", "ac", false},
		{"*.log", "x.log", true}, {"*.log", "x.log.1", false}, {"[ab]", "a", false},
		{"[ab]", "[ab]", true}, {"*a*b*", "xxaxxbxx", true}, {"*a*b", "ab", true}, {"", "", true}, {"", "x", false},
	} {
		assert.Equal(t, c.ok, globMatch(c.p, c.s), "%q ~ %q", c.p, c.s)
	}
}

func TestARuleWithoutSudoNamesSudoAsTheComponent(t *testing.T) {
	o := check(t, `ssh web1 "sudo uptime"`, pkg())
	assert.Equal(t, NotAdmitted, o.Effect)
	assert.Equal(t, "sudo", o.Reason.Component)
}

func TestAnOptionsValueIsConsumedNotReadAsAnArgument(t *testing.T) {
	g := Grant{Host: LocalHost, User: "ops", Allow: []Allow{{Binary: "journalctl", Options: map[string][]string{"-n": {"*"}, "-u": {"nginx"}}}}}
	assert.Equal(t, Admitted, check(t, "journalctl -n 50 -u nginx", g).Effect)
	o := check(t, "journalctl -n 50 extra", g)
	assert.Equal(t, "extra", o.Reason.Component, "the rule admits no argument")
}

func TestADeniedFlagIsCaughtInAClusterOrCutShort(t *testing.T) {
	g := Grant{Host: LocalHost, User: "ops",
		Allow: []Allow{{Binary: "rm", Flags: []string{"-r", "-f", "-v", "--recursive", "--verbose"}, Args: []string{"*"}}},
		Deny:  []Deny{{Binary: "rm", Flags: []string{"-f", "--recursive"}}}}
	for line, component := range map[string]string{
		"rm -rf /x":         "rm -rf",
		"rm -vf /x":         "rm -vf",
		"rm --recur /x":     "rm --recur",
		"rm --recursive /x": "rm --recursive",
		"rm --rec=1 /x":     "rm --rec=1",
	} {
		o := check(t, line, g)
		assert.Equal(t, Denied, o.Effect, line)
		assert.Equal(t, component, o.Reason.Component, line)
	}
	for _, line := range []string{"rm -rv /x", "rm --verbose /x"} {
		assert.NotEqual(t, Denied, check(t, line, g).Effect, line)
	}
	assert.Equal(t, Denied, check(t, "rm -- -f", g).Effect, "a deny errs towards refusing: it reads every argument, even past --")
	assert.False(t, Deny{Flags: []string{"--recursive"}}.flagged("--"), "a bare -- is no prefix of anything")
}

func TestANumericHostMustBeADottedQuad(t *testing.T) {
	for _, host := range []string{"0", "127.1", "2130706433", "0x7f000001", "0x7f.1", "010.0.0.1", "::1", "[::1]", "1.2.3.4.5"} {
		_, err := ParseTarget("u@" + host)
		assert.ErrorContains(t, err, "dotted IPv4", host)
	}
	for _, host := range []string{"10.0.0.1", "0.0.0.0", "deadbeef", "web1", "1e100.net"} {
		tg, err := ParseTarget("u@" + host)
		require.NoError(t, err, host)
		c := Conn{Key: "k", KnownHosts: host + " ssh-ed25519 AAAA"}
		assert.NoError(t, c.Validate(tg), host)
	}
}

func TestKnownHostsMayListSeveralHostsAndKeys(t *testing.T) {
	c := Conn{Key: "k", KnownHosts: "# web1's keys\nweb1.lan,WEB1 ssh-ed25519 AAAA\n\nweb1 ecdsa-sha2-nistp256 BBBB"}
	assert.NoError(t, c.Validate(Target{User: "u", Host: "web1"}))
}

func TestAMarkerOrHashedLineIsRefusedEvenBesideAPinnedKey(t *testing.T) {
	for name, extra := range map[string]string{
		"ca":      "@cert-authority * ssh-ed25519 CCCC",
		"revoked": "@revoked web1 ssh-ed25519 DDDD",
		"hashed":  "|1|abc|def ssh-ed25519 EEEE",
	} {
		c := Conn{Key: "k", KnownHosts: "web1 ssh-ed25519 AAAA\n" + extra}
		assert.Error(t, c.Validate(Target{User: "u", Host: "web1"}), name)
	}
}
