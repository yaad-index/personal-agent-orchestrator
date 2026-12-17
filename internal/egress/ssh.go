package egress

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/shell"
)

// SSHGrant is how long the operator's allow of ssh to a host no tag names
// holds, for that agent and that host (ADR-0104 point 6).
const SSHGrant = 30 * time.Minute

// sshPort is the port a host no tag names may be asked about.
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
	r.keyring = keyring
	r.ssh = map[string]bool{}
	for _, h := range s.Hosts {
		r.ssh[h] = true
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
			_ = agent.ServeAgent(signOnly{r.keyring}, c)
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

// connectSSH tunnels a CONNECT to a port other than 443: to a host the
// agent's tags name, or on port 22 to one the operator allows; anything else
// is refused.
func (d *Driver) connectSSH(r *run, c net.Conn, host, port string) {
	hp := net.JoinHostPort(host, port)
	switch {
	case r.ssh == nil:
		d.log().Warn("egress: refused a port", "agent", r.agent, "host", host, "port", port)
		refuse(c, "only port 443 leaves this network")
		return
	case r.ssh[hp]:
		d.log().Info("egress: tunnelling ssh", "agent", r.agent, "host", hp)
	case port == sshPort && d.granted(r.agent, host):
		d.log().Info("egress: tunnelling ssh the operator allowed", "agent", r.agent, "host", hp)
	default:
		d.log().Warn("egress: refused ssh", "agent", r.agent, "host", hp)
		refuse(c, "ssh to this host is not allowed from here")
		return
	}
	d.tunnelTo(c, hp)
}

// granted reports whether the operator allows agent ssh to host: an allow
// within SSHGrant, or one asked for now. A deny is not kept.
func (d *Driver) granted(agentName, host string) bool {
	if d.AskSSH == nil {
		return false
	}
	k := agentName + "\x00" + host
	d.mu.Lock()
	until, ok := d.grants[k]
	d.mu.Unlock()
	if ok && d.now().Before(until) {
		return true
	}
	if !d.AskSSH(context.Background(), agentName, host) {
		return false
	}
	d.mu.Lock()
	if d.grants == nil {
		d.grants = map[string]time.Time{}
	}
	d.grants[k] = d.now().Add(SSHGrant)
	d.mu.Unlock()
	return true
}

func (d *Driver) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}
