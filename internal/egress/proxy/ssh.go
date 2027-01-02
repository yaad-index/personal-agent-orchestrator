package proxy

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/shell"
)

const sshPort = "22"

var ipv4 = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,3}){3}$`)

// CheckSSHHost reports whether a is an ssh host a tag can name: an address,
// a lower-case DNS name or an IP address, with an optional :port, 22 by
// default. It returns the host as the proxy matches it, address:port, an IP
// address in its canonical form, so two spellings of one address are one host.
func CheckSSHHost(a string) (string, error) {
	host, port := a, sshPort
	if h, p, err := net.SplitHostPort(a); err == nil {
		host, port = h, p
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return "", fmt.Errorf("ssh host %q: port %q is not a port number", a, port)
	}
	ip := net.ParseIP(host)
	switch {
	case ip != nil && ip.To4() != nil && !ipv4.MatchString(host):
		return "", fmt.Errorf("ssh host %q is not written as an address", a)
	case ip == nil && !hostPattern.MatchString(host):
		return "", fmt.Errorf("ssh host %q is not a lower-case DNS name or an IP address", a)
	case ip != nil:
		host = ip.String()
	}
	return net.JoinHostPort(host, port), nil
}

func validateSSH(s *core.SSHReach) error {
	if s == nil {
		return nil
	}
	for _, h := range slices.Sorted(maps.Keys(s.Hosts)) {
		if hp, err := CheckSSHHost(h); err != nil {
			return err
		} else if hp != h {
			return fmt.Errorf("ssh host %q is not written as address:port", h)
		}
		if !namePattern.MatchString(s.Hosts[h]) {
			return fmt.Errorf("ssh host %q: key name %q", h, s.Hosts[h])
		}
	}
	if !filepath.IsAbs(s.Self) {
		return fmt.Errorf("ssh: pao's binary %q is not an absolute path", s.Self)
	}
	return nil
}

// openSSH readies the run's ssh: the hosts it reaches, each with its key, its
// directory with the configuration and host keys, and the agent socket in it
// (ADR-0163 point 4). A key is resolved when a session first needs it, held
// in memory and never written.
func (d *Driver) openSSH(r *run, s *core.SSHReach) error {
	if d.SSHKey == nil {
		return errors.New("ssh: the node resolves no ssh key")
	}
	keyring, ok := agent.NewKeyring().(agent.ExtendedAgent)
	if !ok {
		return errors.New("ssh keyring lacks signing flags")
	}
	r.keyring = keyring
	r.exchanges = make(map[*observer]exchange)
	hosts := maps.Clone(s.Hosts)
	r.keyFor = func(addr string) (string, bool) {
		if d.SSHHosts != nil {
			k, ok := d.SSHHosts(r.agent)[addr]
			return k, ok
		}
		k, ok := hosts[addr]
		return k, ok
	}
	var mu sync.Mutex
	loaded := map[string]ssh.PublicKey{}
	r.keyOf = func(name string) (ssh.PublicKey, error) {
		mu.Lock()
		defer mu.Unlock()
		if pub, ok := loaded[name]; ok {
			return pub, nil
		}
		pub, err := loadKey(d.SSHKey, keyring, name)
		if err != nil {
			d.log().Error("egress: ssh key", "agent", r.agent, "key", name, "err", err)
			return nil, err
		}
		loaded[name] = pub
		return pub, nil
	}
	dir := filepath.Join(r.dir, "ssh")
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "config"), sshConfig(s.Self), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "known_hosts"), []byte(strings.TrimSpace(s.KnownHosts)+"\n"), 0o600); err != nil {
		return err
	}
	var err error
	r.verifyHost, err = knownhosts.New(filepath.Join(dir, "known_hosts"))
	if err != nil {
		return fmt.Errorf("ssh known_hosts: %w", err)
	}
	sock := filepath.Join(dir, "agent.sock")
	// The socket of the run before, served again.
	if err := os.Remove(sock); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if r.agentLn, err = net.Listen("unix", sock); err != nil {
		return err
	}
	r.sshDir = dir
	return nil
}

// loadKey resolves the named key, adds it to keyring and gives its public
// half. The raw key is cleared once parsed.
func loadKey(resolve core.SecretResolver, keyring agent.Agent, name string) (ssh.PublicKey, error) {
	raw, err := resolve.Resolve(name)
	if err != nil {
		return nil, fmt.Errorf("ssh key %q: %w", name, err)
	}
	key, err := ssh.ParseRawPrivateKey(raw)
	clear(raw)
	if err != nil {
		return nil, fmt.Errorf("ssh key %q: %w", name, err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return nil, fmt.Errorf("ssh key %q: %w", name, err)
	}
	if err := keyring.Add(agent.AddedKey{PrivateKey: key, Comment: "pao " + name}); err != nil {
		return nil, fmt.Errorf("ssh key %q: %w", name, err)
	}
	return signer.PublicKey(), nil
}

// sshConfig is the agent's ssh configuration: every host through the proxy,
// by pao's own binary, with the keys on the agent socket beside it and the
// host keys pao trusts alone. One socket serves every host: it lists and
// signs with only the key the session's destination names (ADR-0163 point 4).
func sshConfig(self string) []byte {
	return []byte(`# Made by pao: every host is reached through this agent's proxy.
Host *
	ProxyCommand ` + shell.Quote(self) + ` egress-connect %h %p
	IdentityAgent ~/.ssh/agent.sock
	UserKnownHostsFile ~/.ssh/known_hosts
	GlobalKnownHostsFile /dev/null
	StrictHostKeyChecking yes
	UpdateHostKeys no
	BatchMode yes
	ForwardAgent no
	ControlMaster no
	ControlPath none
`)
}

// serveAgent serves the run's keys on its agent socket: it signs, and nothing
// can be added to it or taken from it.
func (d *Driver) serveAgent(r *run) {
	defer r.wg.Done()
	for {
		c, err := r.agentLn.Accept()
		if err != nil {
			return
		}
		r.mu.Lock()
		r.conns[c] = struct{}{}
		r.mu.Unlock()
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			defer func() {
				r.mu.Lock()
				delete(r.conns, c)
				r.mu.Unlock()
				_ = c.Close()
			}()
			_ = agent.ServeAgent(&boundAgent{signOnly: signOnly{r.keyring}, run: r}, c)
		}()
	}
}

// signOnly is an agent that lists and signs with its keys, and refuses every
// change.
type signOnly struct{ agent.Agent }

var errSignOnly = errors.New("pao's agent only signs")

func (signOnly) Add(agent.AddedKey) error   { return errSignOnly }
func (signOnly) Remove(ssh.PublicKey) error { return errSignOnly }
func (signOnly) RemoveAll() error           { return errSignOnly }
func (signOnly) Lock([]byte) error          { return errSignOnly }
func (signOnly) Unlock([]byte) error        { return errSignOnly }
