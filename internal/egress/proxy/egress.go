// Package proxy is pao's credential-injection driver for the Connectivity
// plane (ADR-0039): every outbound call an agent makes leaves through a proxy
// pao runs, which checks destination addresses, injects credentials on
// configured HTTPS hosts and otherwise passes traffic (ADRs 0125 and 0130).
//
// The agent holds only a placeholder. The proxy resolves the real value
// through the Secrets plane, keeps it in memory, and puts it into a request
// header or URL path on the way out. Echoes are replaced with the placeholder
// before the agent reads them. Decisions are logged by host only.
//
// The proxy is a boundary only if it is the agent's only way out. This
// package serves each agent on a Unix socket; making that socket the only
// route out of the agent's network is the launch wrapper's job.
package proxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
)

// BridgeAddr is where, inside the agent's own network, the agent reaches the
// proxy: the confining wrapper's bridge. The network holds nothing else, so
// the address is fixed.
const BridgeAddr = confine.BridgeAddr

// The names the trust files and the proxy address are given in. Each runtime
// reads its own, so all are set.
var (
	proxyVars = []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"}
	// httpsProxyVars are the variables an open run sets: only https goes to
	// its proxy.
	httpsProxyVars = []string{"HTTPS_PROXY", "https_proxy"}
	bundleVars     = []string{"SSL_CERT_FILE", "CURL_CA_BUNDLE", "REQUESTS_CA_BUNDLE", "GIT_SSL_CAINFO"}
	extraVars      = []string{"NODE_EXTRA_CA_CERTS"}
	noProxyVars    = []string{"NO_PROXY", "no_proxy"}
)

const noProxy = "localhost,127.0.0.1,::1"

// systemBundles are where a Linux system keeps its trusted roots, in the order
// Go's own crypto/x509 looks.
var systemBundles = []string{
	"/etc/ssl/certs/ca-certificates.crt",
	"/etc/pki/tls/certs/ca-bundle.crt",
	"/etc/ssl/ca-bundle.pem",
	"/etc/pki/tls/cacert.pem",
	"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
	"/etc/ssl/cert.pem",
}

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	envPattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	hostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
)

// Driver serves each agent's egress on its own socket under Dir.
type Driver struct {
	Dir     string
	Secrets core.SecretResolver
	// SSHKey resolves a node ssh key, by the key's name, for an agent's own
	// ssh (ADR-0104 point 5, ADR-0163). Secrets never gives such a key, so no
	// inject rule can name it. Nil gives an agent no ssh.
	SSHKey core.SecretResolver
	// SSHHosts returns an agent's current tag-authorized destinations, each
	// address:port with the name of the key its tag names there. When absent,
	// the run uses the destinations supplied at launch.
	SSHHosts func(agent string) map[string]string
	// Answered, when set, is told of each response to a call a secret was
	// filled into. A host that refuses a secret pao put in (an expired login,
	// a revoked key) is seen here, at the boundary (ADR-0111 point 6).
	Answered func(Answer)
	// Log receives one line per decision, by host. Nil is slog.Default.
	Log *slog.Logger
	// Dial reaches an upstream host. Nil is a plain dialer.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// UpstreamRoots verifies the real certificate of a host a secret is
	// filled for. Nil is the system's roots.
	UpstreamRoots *x509.CertPool
	// SystemBundle is the file of roots the agent's trust file starts from,
	// so the hosts it reaches through a tunnel still verify. Empty finds the
	// system's.
	SystemBundle string
	// LAN lists additional prefixes the operator blocks.
	LAN []netip.Prefix
	// InterfaceAddrs defaults to net.InterfaceAddrs.
	InterfaceAddrs func() ([]net.Addr, error)
	// LookupNetIP defaults to the system resolver. Dial receives numeric addresses only.
	LookupNetIP func(context.Context, string, string) ([]netip.Addr, error)
	// Carries gives the tags an agent carries now, read at each request
	// that would put in a secret with tags (ADR-0109). Nil carries none, so
	// only a secret with no tags is put in. A nil result indicates no
	// active identity, an empty non-nil slice a live agent without tags.
	Carries func(agent string) []string

	mu   sync.Mutex
	runs map[string]*run
}

var _ core.Connectivity = (*Driver)(nil)

// run is one agent's opened policy.
type run struct {
	agent  string
	dir    string
	ln     net.Listener
	ca     *authority
	id     string
	inject map[string][]*rule
	rules  []*rule
	// open says the run reaches every host it does not intercept, as an
	// agent that is not confined does: only its calls carrying a placeholder
	// are touched.
	open bool
	// keyFor is the name of the key the run signs with for a destination,
	// address:port, and whether it signs there at all.
	keyFor func(string) (string, bool)
	// keyOf loads a key by name into keyring, once, and gives its public half.
	keyOf      func(string) (ssh.PublicKey, error)
	sshDir     string
	keyring    agent.ExtendedAgent
	verifyHost ssh.HostKeyCallback
	exchanges  map[*observer]exchange
	agentLn    net.Listener

	mu    sync.Mutex
	conns map[net.Conn]struct{}
	wg    sync.WaitGroup
}

// rule is one secret the run may put into the agent's calls. It holds no
// value: the value is resolved for each request that carries the placeholder
// and overwritten once the request is done (ADR-0109 point 3).
type rule struct {
	secret      string
	placeholder string
	hosts       []string
	// tags, when set, are the tags one of which the agent must carry, at the
	// moment of the request, for the value to be put in (ADR-0044 point 2).
	tags []string
	// given says the agent's process holds the placeholder: it was in the
	// environment the agent started with.
	given bool
}

// Open validates p and starts serving the agent's egress. The agent must not
// have an open policy. A secret is not resolved here but at each request that
// puts it in, so one that cannot be resolved fails that request, never the
// agent's launch.
func (d *Driver) Open(_ context.Context, agent string, p core.EgressPolicy) (core.Egress, error) {
	if !namePattern.MatchString(agent) {
		return core.Egress{}, fmt.Errorf("agent name %q", agent)
	}
	if err := validate(p); err != nil {
		return core.Egress{}, fmt.Errorf("egress policy for %s: %w", agent, err)
	}
	var tags []string
	if d.Carries != nil {
		tags = d.Carries(agent)
	}
	if err := CheckCarried(p.Inject, tags); err != nil {
		return core.Egress{}, fmt.Errorf("egress policy for %s: %w", agent, err)
	}
	if err := validateSSH(p.SSH); err != nil {
		return core.Egress{}, fmt.Errorf("egress policy for %s: %w", agent, err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.runs == nil {
		d.runs = map[string]*run{}
	}
	if _, ok := d.runs[agent]; ok {
		return core.Egress{}, fmt.Errorf("egress for %s is already open", agent)
	}
	r, env, err := d.open(agent, p, false)
	if err != nil {
		return core.Egress{}, err
	}
	d.runs[agent] = r
	d.start(r)
	return r.egress(env), nil
}

// egress is what the agent's launch needs from r: a run that is not open is
// reached at its Unix socket, an open one at its loopback address, which env
// already names.
func (r *run) egress(env []string) core.Egress {
	eg := core.Egress{Env: env, SSHDir: r.sshDir}
	if !r.open {
		eg.Socket = r.ln.Addr().String()
	}
	return eg
}

// Reopen serves the agent's egress again in the directory a previous run of
// the node left for it, so a confined command started then, which still sees
// that directory, reaches the new proxy at the socket it already knew. Only a
// run's placeholders and authority are kept in that directory, so the agent's
// variables and its trust still hold for the run served again.
func (d *Driver) Reopen(_ context.Context, agent string, p core.EgressPolicy) (core.Egress, error) {
	if !namePattern.MatchString(agent) {
		return core.Egress{}, fmt.Errorf("agent name %q", agent)
	}
	if err := validate(p); err != nil {
		return core.Egress{}, fmt.Errorf("egress policy for %s: %w", agent, err)
	}
	if err := validateSSH(p.SSH); err != nil {
		return core.Egress{}, fmt.Errorf("egress policy for %s: %w", agent, err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.runs == nil {
		d.runs = map[string]*run{}
	}
	if _, ok := d.runs[agent]; ok {
		return core.Egress{}, fmt.Errorf("egress for %s is already open", agent)
	}
	r, env, err := d.open(agent, p, true)
	if err != nil {
		return core.Egress{}, err
	}
	d.runs[agent] = r
	d.start(r)
	return r.egress(env), nil
}

// start serves the run's proxy and, where it carries ssh, its key's agent.
func (d *Driver) start(r *run) {
	r.wg.Add(1)
	go d.serve(r)
	if r.agentLn != nil {
		r.wg.Add(1)
		go d.serveAgent(r)
	}
}

func (d *Driver) open(agent string, p core.EgressPolicy, again bool) (r *run, env []string, err error) {
	r = &run{agent: agent, id: rand.Text(), inject: map[string][]*rule{}, conns: map[net.Conn]struct{}{}, open: p.Open}
	kept := map[string]string{}
	if again {
		kept = readPlaceholders(filepath.Join(d.Dir, agent))
	}
	var injectHosts []string
	// One placeholder a variable: secrets sharing it are told apart at each
	// request by the tags the agent carries then.
	byEnv := map[string]string{}
	keptEnv := map[string]bool{}
	for _, ir := range p.Inject {
		if ph := kept[ir.Secret]; ph != "" && byEnv[ir.Env] == "" {
			byEnv[ir.Env] = ph
			keptEnv[ir.Env] = true
		}
	}
	for _, ir := range p.Inject {
		ph := byEnv[ir.Env]
		if ph == "" {
			if ph, err = newPlaceholder(); err != nil {
				return nil, nil, err
			}
			byEnv[ir.Env] = ph
		}
		shared := slices.ContainsFunc(r.rules, func(o *rule) bool { return o.placeholder == ph })
		ru := &rule{secret: ir.Secret, placeholder: ph, hosts: slices.Clone(ir.Hosts), tags: slices.Clone(ir.Tags), given: !again || keptEnv[ir.Env]}
		r.rules = append(r.rules, ru)
		for _, h := range ir.Hosts {
			if len(r.inject[h]) == 0 {
				injectHosts = append(injectHosts, h)
			}
			r.inject[h] = append(r.inject[h], ru)
		}
		if !shared {
			env = append(env, ir.Env+"="+ph)
		}
	}
	// The run being made, held apart from r, which a failure returns as nil.
	made := r
	defer func() {
		if err != nil {
			made.wipe()
			if made.dir != "" {
				_ = RemoveRun(made.dir)
			}
		}
	}()
	if err := os.MkdirAll(d.Dir, 0o700); err != nil {
		return nil, nil, err
	}
	r.dir = filepath.Join(d.Dir, agent)
	if again {
		fi, err := os.Lstat(r.dir)
		if err != nil || !fi.IsDir() {
			r.dir = ""
			return nil, nil, fmt.Errorf("egress for %s: no directory to serve it in again", agent)
		}
		// The proxy's socket of the run before, if it is still there.
		if err := os.Remove(filepath.Join(r.dir, "proxy.sock")); err != nil && !errors.Is(err, os.ErrNotExist) {
			r.dir = ""
			return nil, nil, fmt.Errorf("egress for %s: %w", agent, err)
		}
	} else if err := os.Mkdir(r.dir, 0o700); err != nil {
		r.dir = ""
		return nil, nil, fmt.Errorf("egress for %s: %w", agent, err)
	}
	if !r.open {
		for _, v := range proxyVars {
			env = append(env, v+"=http://"+BridgeAddr)
		}
	}
	// Loopback inside the agent's network holds only pao's own forwards, which
	// are reached directly, never through the proxy.
	for _, v := range noProxyVars {
		env = append(env, v+"="+noProxy)
	}
	if len(injectHosts) > 0 {
		if again {
			r.ca = loadAuthority(r.dir, injectHosts)
		}
		if r.ca == nil {
			if r.ca, err = newAuthority(agent, injectHosts); err != nil {
				return nil, nil, err
			}
			if err := r.ca.save(r.dir); err != nil {
				return nil, nil, err
			}
		}
		caFile := filepath.Join(r.dir, "ca.pem")
		bundleFile := filepath.Join(r.dir, "bundle.pem")
		roots, err := d.systemRoots()
		if err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(caFile, r.ca.pem, 0o644); err != nil {
			return nil, nil, err
		}
		bundle := append(append(roots, '\n'), r.ca.pem...)
		if err := os.WriteFile(bundleFile, bundle, 0o644); err != nil {
			return nil, nil, err
		}
		for _, v := range bundleVars {
			env = append(env, v+"="+bundleFile)
		}
		for _, v := range extraVars {
			env = append(env, v+"="+caFile)
		}
	}
	if p.SSH != nil {
		if err := d.openSSH(r, p.SSH); err != nil {
			return nil, nil, err
		}
	}
	if err := writePlaceholders(r.dir, r.rules); err != nil {
		return nil, nil, err
	}
	if r.open {
		// An agent that is not confined reaches its proxy on loopback, at a
		// port of the system's choosing; only its https is sent there, so
		// its plain http goes out as before.
		// Served again, it listens where the agent's variables already
		// point; a port taken meanwhile is an error, and the agent needs
		// restarting to be given a new one.
		addr := "127.0.0.1:0"
		if again {
			b, err := os.ReadFile(filepath.Join(r.dir, portFile))
			if err != nil {
				return nil, nil, fmt.Errorf("egress for %s: no port kept to serve it at again: %w", agent, err)
			}
			addr = strings.TrimSpace(string(b))
		}
		if r.ln, err = net.Listen("tcp", addr); err != nil {
			return nil, nil, fmt.Errorf("egress for %s: %w", agent, err)
		}
		if err := os.WriteFile(filepath.Join(r.dir, portFile), []byte(r.ln.Addr().String()), 0o600); err != nil {
			return nil, nil, err
		}
		for _, v := range httpsProxyVars {
			env = append(env, v+"=http://"+r.ln.Addr().String())
		}
		return r, env, nil
	}
	if r.ln, err = net.Listen("unix", filepath.Join(r.dir, "proxy.sock")); err != nil {
		return nil, nil, err
	}
	return r, env, nil
}

func (d *Driver) systemRoots() ([]byte, error) {
	if d.SystemBundle != "" {
		return os.ReadFile(d.SystemBundle)
	}
	return SystemRoots()
}

// SystemRoots reads the system's bundle of trusted roots, which an injecting
// agent's trust file starts from when its driver names no bundle of its own.
func SystemRoots() ([]byte, error) {
	for _, f := range systemBundles {
		if b, err := os.ReadFile(f); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("no system root bundle found")
}

// Close stops serving the agent's egress, drops every connection it has open,
// and forgets its secrets. Having nothing open is not an error.
func (d *Driver) Close(agent string) error {
	d.mu.Lock()
	r, ok := d.runs[agent]
	delete(d.runs, agent)
	d.mu.Unlock()
	if !ok {
		return nil
	}
	err := r.ln.Close()
	if r.agentLn != nil {
		_ = r.agentLn.Close()
	}
	r.mu.Lock()
	for c := range r.conns {
		_ = c.Close()
	}
	r.mu.Unlock()
	r.wg.Wait()
	r.wipe()
	if rerr := RemoveRun(r.dir); rerr != nil && err == nil {
		err = rerr
	}
	if errors.Is(err, net.ErrClosed) {
		err = nil
	}
	return err
}

// wipe drops what the run holds of its key's agent; the run is not used
// again. It holds no secret value: each is resolved for one request.
func (r *run) wipe() {
	if r.keyring != nil {
		_ = r.keyring.RemoveAll()
	}
	if r.agentLn != nil {
		_ = r.agentLn.Close()
	}
}

// placeholdersFile keeps a run's placeholders, one "secret placeholder" a
// line, so the run served again after a restart gives the agent the ones its
// variables already hold. A placeholder is not the secret.
const placeholdersFile = "placeholders"

// portFile keeps the loopback address an open run is served at, so the run
// served again listens where the agent's variables point.
const portFile = "addr"

func readPlaceholders(dir string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(filepath.Join(dir, placeholdersFile))
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		if name, ph, ok := strings.Cut(line, " "); ok && strings.HasPrefix(ph, "pao-placeholder-") {
			out[name] = ph
		}
	}
	return out
}

func writePlaceholders(dir string, rules []*rule) error {
	var b strings.Builder
	for _, ru := range rules {
		if ru.given {
			fmt.Fprintf(&b, "%s %s\n", ru.secret, ru.placeholder)
		}
	}
	return os.WriteFile(filepath.Join(dir, placeholdersFile), []byte(b.String()), 0o600)
}

// Holds says the agent's process holds secret's placeholder: its egress is
// open and the placeholder was in the environment it started with. One the
// agent came to carry the tag of later is not, until it starts again.
func (d *Driver) Holds(agent, secret string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	r, ok := d.runs[agent]
	return ok && slices.ContainsFunc(r.rules, func(ru *rule) bool { return ru.secret == secret && ru.given })
}

func (d *Driver) log() *slog.Logger {
	if d.Log != nil {
		return d.Log
	}
	return slog.Default()
}

func (d *Driver) serve(r *run) {
	defer r.wg.Done()
	for {
		c, err := r.ln.Accept()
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
			d.handle(r, c)
		}()
	}
}

func refuse(c net.Conn, why string) {
	_, _ = fmt.Fprintf(c, "HTTP/1.1 403 Forbidden\r\nContent-Type: text/plain\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s\n", len(why)+1, why)
}

func badGateway(c net.Conn) {
	_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
}

const established = "HTTP/1.1 200 Connection Established\r\n\r\n"

func (d *Driver) tunnelTo(r *run, c net.Conn, addr string) {
	up, err := d.dial(context.Background(), r, addr, d.tagged(r, addr))
	if errors.Is(err, errBlocked) {
		metrics.EgressRefused.Inc(refusedHost)
		refuse(c, "destination blocked")
		return
	}
	if err != nil {
		badGateway(c)
		return
	}
	defer func() { _ = up.Close() }()
	if _, err := io.WriteString(c, established); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, c); _ = up.Close(); done <- struct{}{} }()
	var src io.Reader = up
	if r.signsFor(addr) {
		obs := &observer{run: r, addr: addr, remote: up.RemoteAddr()}
		defer obs.close()
		src = io.TeeReader(up, obs)
	}
	go func() { _, _ = io.Copy(c, src); _ = c.Close(); done <- struct{}{} }()
	<-done
	<-done
}

// tagged reports whether addr is an ssh destination a tag the agent carries
// names, read afresh at each CONNECT (issue #919). It is decided by the tags
// alone: a run given no ssh of its own, as a task's one-off or an agent on a
// node with no ssh key is, still reaches its tags' ssh destinations, though
// nothing is signed for it. With no SSHHosts, the hosts its ssh was opened
// with are its tags'.
func (d *Driver) tagged(r *run, addr string) bool {
	if d.SSHHosts != nil {
		_, ok := d.SSHHosts(r.agent)[addr]
		return ok
	}
	return r.signsFor(addr)
}

// signsFor reports whether the run signs for addr with some key.
func (r *run) signsFor(addr string) bool {
	if r.keyFor == nil {
		return false
	}
	_, ok := r.keyFor(addr)
	return ok
}

// bufConn reads what the CONNECT's reader already buffered before the
// connection itself.
type bufConn struct {
	net.Conn
	r io.Reader
}

func (b *bufConn) Read(p []byte) (int, error) { return b.r.Read(p) }

// headerValue is a resolved value as it can go into a header: a file's
// trailing newline is dropped, and a value that is empty, or that carries a
// control character which could end the header, is refused.
func headerValue(v []byte) ([]byte, error) {
	t := bytes.TrimSpace(v)
	if len(t) == 0 {
		return nil, errors.New("its value is empty")
	}
	for _, c := range t {
		if c < 0x20 || c == 0x7f {
			return nil, errors.New("its value holds a control character")
		}
	}
	out := append([]byte(nil), t...)
	clear(v)
	return out, nil
}

func newPlaceholder() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "pao-placeholder-" + hex.EncodeToString(b), nil
}

// CheckHost reports whether h can be named in a policy: an exact, lower-case
// DNS name, with no port and no wildcard.
func CheckHost(h string) error {
	if !hostPattern.MatchString(h) {
		return fmt.Errorf("host %q is not a lower-case DNS name", h)
	}
	return nil
}

// CheckEnv reports whether name can carry a placeholder: a variable name that
// is not one this package sets itself.
func CheckEnv(name string) error {
	if !envPattern.MatchString(name) {
		return fmt.Errorf("%q is not a variable name", name)
	}
	for _, v := range append(append(append(append([]string{}, proxyVars...), bundleVars...), extraVars...), noProxyVars...) {
		if v == name {
			return fmt.Errorf("%q is a variable the egress proxy sets", name)
		}
	}
	return nil
}

func validate(p core.EgressPolicy) error {
	seen := map[string]string{}
	host := func(h, as string) error {
		if err := CheckHost(h); err != nil {
			return err
		}
		if prev, ok := seen[h]; ok {
			return fmt.Errorf("host %q is both %s and %s", h, prev, as)
		}
		seen[h] = as
		return nil
	}
	for _, h := range p.Pass {
		if err := host(h, "pass"); err != nil {
			return err
		}
	}
	if err := CheckShared(p.Inject); err != nil {
		return err
	}
	for _, ir := range p.Inject {
		if !namePattern.MatchString(ir.Secret) {
			return fmt.Errorf("secret name %q", ir.Secret)
		}
		if err := CheckEnv(ir.Env); err != nil {
			return fmt.Errorf("variable %q for secret %q is not a free variable name", ir.Env, ir.Secret)
		}
		if len(ir.Hosts) == 0 {
			return fmt.Errorf("secret %q names no host", ir.Secret)
		}
		for _, h := range ir.Hosts {
			// Several secrets may share a host: the placeholder a request
			// carries says which is put in.
			if seen[h] == "inject" {
				continue
			}
			if err := host(h, "inject"); err != nil {
				return err
			}
		}
	}
	return nil
}

// CheckShared reports two rules that set one variable for the same agents:
// both have no tags, or they share one. Rules may otherwise share a
// variable, and which one an agent is given is decided by the tags it
// carries.
func CheckShared(rules []core.InjectRule) error {
	for i, a := range rules {
		for _, b := range rules[:i] {
			if a.Env == b.Env && bothGiven(a.Tags, b.Tags) {
				return fmt.Errorf("secrets %q and %q both set %s for the same agents", b.Secret, a.Secret, a.Env)
			}
		}
	}
	return nil
}

// bothGiven reports whether every agent given one of two secrets with these
// tags is given the other too: both have no tags, or they share one.
func bothGiven(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	return slices.ContainsFunc(a, func(t string) bool { return slices.Contains(b, t) })
}

// CheckCarried reports a variable the agent carrying tags would be given by
// two secrets at once: each of rules with no tags, or one of whose tags it
// carries, is given to it.
func CheckCarried(rules []core.InjectRule, tags []string) error {
	given := map[string]string{}
	for _, ir := range rules {
		if len(ir.Tags) > 0 && !slices.ContainsFunc(ir.Tags, func(t string) bool { return slices.Contains(tags, t) }) {
			continue
		}
		if prev, ok := given[ir.Env]; ok {
			return fmt.Errorf("secrets %q and %q both set %s for it", prev, ir.Secret, ir.Env)
		}
		given[ir.Env] = ir.Secret
	}
	return nil
}

// intercept ends the agent's TLS with a certificate from the run's authority
// and proxies each request on to the real host with the secret filled in.
func (d *Driver) intercept(r *run, c net.Conn, host string) {
	if _, err := io.WriteString(c, established); err != nil {
		return
	}
	cert, err := r.ca.leaf(host)
	if err != nil {
		d.log().Error("egress: certificate", "agent", r.agent, "host", host, "err", err)
		return
	}
	tc := tls.Server(c, &tls.Config{
		Certificates: []tls.Certificate{*cert},
		NextProtos:   []string{"http/1.1"},
		MinVersion:   tls.VersionTLS12,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	err = tc.HandshakeContext(ctx)
	cancel()
	if err != nil {
		return
	}
	h, transport := d.injector(r, host)
	defer transport.CloseIdleConnections()
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 30 * time.Second,
		ErrorLog:          discardLog,
	}
	_ = srv.Serve(newOneConn(tc))
}

// contextT keeps the transport's dial signature readable.
type contextT = context.Context

// RemoveRun removes a stopped session, including its disposable home.
// Module caches can contain read-only directories. Only repair directory
// permissions inside that home, and never follow a link out of the run.
func RemoveRun(dir string) error {
	err := os.RemoveAll(dir)
	if !errors.Is(err, os.ErrPermission) {
		return err
	}
	root, openErr := os.OpenRoot(dir)
	if openErr != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if walkErr := fs.WalkDir(root.FS(), "home", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return root.Chmod(path, 0700)
		}
		return nil
	}); walkErr != nil {
		return walkErr
	}
	return os.RemoveAll(dir)
}

// ShellAccess describes the environment and public roots of a confined run.
// Placeholders and credentials never enter the launch configuration.
func (d *Driver) ShellAccess(agent string, rules []core.InjectRule) (names, files []string) {
	names = append(names, proxyVars...)
	names = append(names, noProxyVars...)
	if len(rules) > 0 {
		names = append(names, bundleVars...)
		names = append(names, extraVars...)
		for _, r := range rules {
			names = append(names, r.Env)
		}
		dir := filepath.Join(d.Dir, agent)
		files = []string{filepath.Join(dir, "bundle.pem"), filepath.Join(dir, "ca.pem")}
	}
	return names, files
}
