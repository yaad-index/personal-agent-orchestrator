package egress

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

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
// default. It returns the host as the proxy matches it, address:port.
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
	}
	return net.JoinHostPort(host, port), nil
}

func validateSSH(s *core.SSHReach) error {
	if s == nil {
		return nil
	}
	for _, h := range s.Hosts {
		if hp, err := CheckSSHHost(h); err != nil {
			return err
		} else if hp != h {
			return fmt.Errorf("ssh host %q is not written as address:port", h)
		}
	}
	if !namePattern.MatchString(s.Key) {
		return fmt.Errorf("ssh key secret name %q", s.Key)
	}
	if !filepath.IsAbs(s.Self) {
		return fmt.Errorf("ssh: pao's binary %q is not an absolute path", s.Self)
	}
	return nil
}

// openSSH readies the run's ssh: the hosts it reaches, its directory with the
// configuration and host keys, and the key's agent socket in it. The key is
// held in memory and never written.
func (d *Driver) openSSH(r *run, s *core.SSHReach) error {
	if d.SSHKey == nil {
		return fmt.Errorf("ssh key %q: the node resolves no ssh key", s.Key)
	}
	raw, err := d.SSHKey.Resolve(s.Key)
	if err != nil {
		return fmt.Errorf("ssh key %q: %w", s.Key, err)
	}
	key, err := ssh.ParseRawPrivateKey(raw)
	clear(raw)
	if err != nil {
		return fmt.Errorf("ssh key %q: %w", s.Key, err)
	}
	keyring := agent.NewKeyring()
	if err := keyring.Add(agent.AddedKey{PrivateKey: key, Comment: "pao"}); err != nil {
		return fmt.Errorf("ssh key %q: %w", s.Key, err)
	}
	var ok bool
	r.keyring, ok = keyring.(agent.ExtendedAgent)
	if !ok {
		return errors.New("ssh keyring lacks signing flags")
	}
	r.exchanges = make(map[*observer]exchange)
	hosts := slices.Clone(s.Hosts)
	r.maySign = func(addr string) bool {
		if d.SSHHosts != nil {
			return slices.Contains(d.SSHHosts(r.agent), addr)
		}
		return slices.Contains(hosts, addr)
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

// sshConfig is the agent's ssh configuration: every host through the proxy,
// by pao's own binary, with the key on the agent socket beside it and the
// host keys pao trusts alone.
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

// serveAgent serves the run's key on its agent socket: it signs, and nothing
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
