// Package egress prepares and adopts confined agent sessions. Plane builds
// the filesystem view, grants access to the agent's own proxy and tracks
// live mounts. The proxy package handles outbound connections and confine
// applies the launch specification in the child process.
package egress

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
)

// Plane puts every agent behind the credential-injection plane
// (ADR-0049): where the node can sandbox, its pane runs sandboxed, its only
// way out is its own proxy, and a secret configured for injection reaches it
// as a placeholder. Where the node cannot, only a configured agent whose own
// file sets unconfined is started (ADR-0130 point 2), behind an open egress.
type Plane struct {
	drv  *proxy.Driver
	self string
	// why is set when the node cannot confine.
	why error
	// off runs every agent outside the sandbox: Options.Unsandboxed, for tests.
	off bool
	// noteUnconfined is told when an agent starts, whether it runs outside the
	// sandbox by its own file's say; nil tells no one.
	noteUnconfined func(agent string, unconfined bool)
	// mask and keep are the node's paths hidden from, and kept for, every
	// confined agent; listen is pao's MCP address, forwarded to mcpSock.
	mask, keep      []string
	listen, mcpSock string
	// runSecrets holds each agent's file-held secrets, a directory per agent,
	// which a confined agent keeps its own of (ADR-0109).
	runSecrets string
	// inbox holds each agent's media, one directory per agent (ADR-0066); a
	// confined agent sees its own (ADR-0080).
	inbox string

	// pass gives a profile's pass hosts: its backend's own and its own.
	pass func(core.Profile) []string
	// secrets are the node's secrets; each one pao injects is given to every
	// agent as a placeholder (ADR-0109).
	secrets []config.Secret
	// login gives an agent's account's login rule, when the account's login
	// is delivered at the proxy; direct gives the hosts an unconfined agent
	// reaches with pao out of the connection, when it is delivered directly
	// (ADR-0111).
	login  func(core.Profile) (core.InjectRule, bool)
	direct func(core.Profile) []string

	// home is pao's home directory, which a sandboxed agent sees none of
	// but what is bound back in (ADR-0097); binds gives what of it a
	// profile's backend needs to run, writable and read-only. kept are the
	// directories a backend keeps in a working directory, its settings among
	// them, which a sandboxed agent sees but cannot change.
	home  string
	binds func(core.Profile) (rw, ro []string)
	kept  []string
	// harness is an agent's own home for its backend, ok false for a backend
	// that gives none (ADR-0130 point 2).
	harness func(core.Profile) (h backend.HarnessHome, ok bool, err error)
	// mode is an agent's permission mode as configured, read at its start.
	mode func(agent string) core.Mode
	// ssh gives an agent in auto or skip mode its own ssh (ADR-0104 point
	// 5): the hosts its tags name and the node's key. Nil, or nil for p,
	// gives none.
	ssh func(p core.Profile) *core.SSHReach
	// mounts are the folders tags mount into confined agents (ADR-0112);
	// nil mounts none.
	mounts *tagMounts
	// hides gives the folders in the node user's home hidden from a confined
	// agent, which its backend would load what its profile does not inherit
	// from (ADR-0117 point 2); unconfined refuses a profile whose agent would
	// then run unconfined with no other way to shut that out (point 3). Nil
	// hides and refuses nothing.
	hides      func(core.Profile) []string
	unconfined func(core.Profile) error

	mu      sync.Mutex
	pending map[string]bool
	// confined holds each agent whose session was started confined, until
	// it stops: only there is auto mode in effect (ADR-0097 point 4).
	confined map[string]bool
}

// SetListen records the address pao's MCP is actually served on, which a
// confined agent's network forwards to mcpSock.
func (e *Plane) SetListen(addr string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.listen = addr
}

// errCannotSandbox refuses an agent on a node that cannot sandbox it, whose
// config does not run agents outside the sandbox.
var errCannotSandbox = errors.New("this node cannot sandbox it: only a configured agent whose own file sets unconfined: true runs outside the sandbox; run pao where it can sandbox, which needs unprivileged user namespaces")

// ErrUnconfined is returned by register for a task-agent that runs without the
// plane because the node cannot confine it.
var ErrUnconfined = errors.New("this node cannot confine a task-agent")

// SocketsDir is the directory in pao's state its sockets are in.
const SocketsDir = "sock"

// InboxDir names the per-agent inbox root under node state.
const InboxDir = "inbox"

// LinkSocket makes old, where a socket used to be, a link to sock, so an agent
// started before the sockets moved still reaches it. A link already there is
// made again; anything else is left alone.
func LinkSocket(sock, old string) error {
	if fi, err := os.Lstat(old); err == nil {
		if fi.Mode()&(os.ModeSocket|os.ModeSymlink) == 0 {
			return fmt.Errorf("%s exists and is neither a socket nor a link", old)
		}
		if err := os.Remove(old); err != nil {
			return err
		}
	}
	rel, err := filepath.Rel(filepath.Dir(old), sock)
	if err != nil {
		return err
	}
	return os.Symlink(rel, old)
}

// Options supplies the node services used at launch and on adoption.
// Config is read on demand for settings that follow reloads.
type Options struct {
	Config                     func() config.Orchestrator
	Self, SocketDir, MCPSocket string
	FromEnv                    map[string]string
	Backends                   backend.Table
	Logins                     AccountLogins
	KeptDirs                   []string
	Mode                       func(string) core.Mode
	Carries, SSHHosts          func(string) []string
	Unsandboxed                bool
	NoteUnconfined             func(string, bool)
}

// NewPlane builds the node's confinement plane and checks sandbox availability.
func NewPlane(opts Options) *Plane {
	o, self := opts.Config(), opts.Self
	home, _ := os.UserHomeDir()
	drivers := opts.Backends
	e := &Plane{
		home:           home,
		pass:           drivers.Pass,
		kept:           opts.KeptDirs,
		mode:           opts.Mode,
		off:            opts.Unsandboxed,
		noteUnconfined: opts.NoteUnconfined,
		login:          opts.Logins.rule,
		direct:         opts.Logins.directHosts,
		binds:          func(p core.Profile) ([]string, []string) { return drivers.HomeBinds(p, home) },
		harness:        func(p core.Profile) (backend.HarnessHome, bool, error) { return drivers.HarnessHome(p, home) },
		hides:          func(p core.Profile) []string { return drivers.HomeHides(p, home) },
		unconfined:     drivers.CheckUnconfined,
		ssh:            SSHFor(opts.Config, self),
		mounts:         NewTagMounts(opts.Config),
		secrets:        o.Secrets,
		drv: &proxy.Driver{
			Carries:  opts.Carries,
			SSHHosts: opts.SSHHosts,
			LAN:      o.EgressLAN,
			Dir:      filepath.Join(o.StateDir, "egress"),
			Secrets:  core.SecretResolverFunc(ProxySecret(o, opts.FromEnv)),
			SSHKey:   sshKey(o, opts.FromEnv),
		},
		self:       self,
		mask:       nodeMasks(o),
		keep:       []string{opts.SocketDir},
		mcpSock:    opts.MCPSocket,
		runSecrets: filepath.Join(o.StateDir, "run-secrets"),
		inbox:      filepath.Join(o.StateDir, InboxDir),
		pending:    map[string]bool{},
		confined:   map[string]bool{},
	}
	if self == "" {
		e.why = errors.New("no pao binary to confine with")
	} else if err := confine.Available(self); err != nil {
		e.why = err
	}
	return e
}

// nodeMasks are the host paths no confined agent sees: pao's own state, which
// holds the node's key, every agent's workdir and every agent's proxy; the
// files the operator keeps secrets in; and the host sockets that would run a
// command on the host or sign with the user's keys (ADR-0049 point 3).
func nodeMasks(o config.Orchestrator) []string {
	uid := strconv.Itoa(os.Getuid())
	m := []string{o.StateDir}
	for _, s := range o.Secrets {
		if s.File != "" {
			m = append(m, s.File)
		}
	}
	tmuxDir := os.Getenv("TMUX_TMPDIR")
	if tmuxDir == "" {
		tmuxDir = os.TempDir()
	}
	m = append(m,
		filepath.Join("/run/user", uid),
		filepath.Join(tmuxDir, "tmux-"+uid),
		"/var/run/docker.sock", "/run/docker.sock",
		"/run/containerd/containerd.sock",
	)
	for _, v := range []string{"XDG_RUNTIME_DIR", "SSH_AUTH_SOCK"} {
		if p := os.Getenv(v); p != "" {
			m = append(m, p)
		}
	}
	if h, ok := strings.CutPrefix(os.Getenv("DOCKER_HOST"), "unix://"); ok && h != "" {
		m = append(m, h)
	}
	return m
}

// Register records agent as a task-agent before it starts, so it is started
// confined where the node can confine. Where the node cannot, it returns
// ErrUnconfined: the agent runs behind an open egress, and the caller says
// so.
func (e *Plane) Register(agent string) error {
	if e.off {
		return fmt.Errorf("%w: every agent runs outside the sandbox", ErrUnconfined)
	}
	if e.why != nil {
		return fmt.Errorf("agent %q is not started: %w (%v)", agent, errCannotSandbox, e.why)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pending[agent] = true
	return nil
}

// WrapStart returns the pane command and environment for p. Every agent is given
// a placeholder for each secret pao injects, put in at its egress while it
// carries one of the secret's tags (ADR-0109). Every agent, whatever its mode,
// is sandboxed behind its own proxy with a default-deny view of pao's home
// (ADR-0130 point 3), but a configured agent whose own file sets unconfined,
// which runs behind an open egress that only its https reaches, and is asked
// as in ask mode in auto or skip mode. A profile requiring settings refuses an
// unconfined start. Where the node cannot sandbox, no other agent starts.
func (e *Plane) WrapStart(p core.Profile, start backend.Start) (string, []string, error) {
	command, env := start.Command, start.Env
	policy := start.Project != nil && start.Project.Policy != nil
	if policy && !p.Provisioned {
		return "", nil, errors.New("agent settings: system policy requires a provisioned project")
	}
	if start.Policy != nil {
		if policy || p.Provisioned || p.Unconfined || e.off {
			return "", nil, errors.New("agent settings: configured policy requires a confined configured session")
		}
		policy = true
	}
	auto := e.mode != nil && e.mode(p.Name).Confined()
	e.mu.Lock()
	delete(e.confined, p.Name)
	task := e.pending[p.Name]
	listen := e.listen
	e.mu.Unlock()
	if p.Unconfined && (p.Provisioned || task) {
		return "", nil, fmt.Errorf("agent %q is a temporary agent, which is never unconfined", p.Name)
	}
	// Every agent is sandboxed where the node can sandbox, whatever its mode,
	// but one whose file sets unconfined. Where the node cannot, no other is
	// started.
	unconfined := p.Unconfined || e.off
	if !unconfined && e.why != nil {
		return "", nil, fmt.Errorf("agent %q is not started: %w (%v)", p.Name, errCannotSandbox, e.why)
	}
	if !task && auto && unconfined {
		slog.Warn("an agent in auto or skip mode runs unconfined, so it is asked as in ask mode", "agent", p.Name)
	}
	if e.noteUnconfined != nil && !task {
		e.noteUnconfined(p.Name, p.Unconfined && !e.off)
	}
	var ms []config.Mount
	if e.mounts != nil {
		ms = e.mounts.Of(p.Tags)
	}
	var own backend.HarnessHome
	hasOwn := false
	if e.harness != nil {
		var err error
		if own, hasOwn, err = e.harness(p); err != nil {
			return "", nil, fmt.Errorf("agent %q's own home: %w", p.Name, err)
		}
	}
	if hasOwn {
		if err := clearShown(own.Managed); err != nil {
			return "", nil, fmt.Errorf("agent %q's own home: %w", p.Name, err)
		}
		env = append(slices.Clone(env), own.Env...)
	}
	if unconfined {
		if hasOwn {
			linkShown(p.Name, own.Shown)
		}
		if p.Provisioned && start.Project != nil {
			return "", nil, errors.New("agent settings: a provisioned project requires a confined settings mount")
		}
		if err := refuseUnconfined(p, ms); err != nil {
			return "", nil, err
		}
		if e.unconfined != nil {
			if err := e.unconfined(p); err != nil {
				return "", nil, fmt.Errorf("agent %q would run unconfined: %w", p.Name, err)
			}
		}
		eg, err := e.drv.Open(context.Background(), p.Name, core.EgressPolicy{Open: true, Inject: e.rulesFor(p)})
		if err != nil {
			return "", nil, err
		}
		if !task {
			if err := os.WriteFile(filepath.Join(e.drv.Dir, p.Name, againMarker), []byte(openMarker), 0o600); err != nil {
				_ = e.drv.Close(p.Name)
				return "", nil, fmt.Errorf("egress: %w", err)
			}
		}
		env = append(env, eg.Env...)
		if e.direct != nil {
			env = withNoProxy(env, e.direct(p))
		}
		return command, env, nil
	}
	if listen == "" {
		return "", nil, errors.New("egress: pao's MCP address is not known yet")
	}
	pol := core.EgressPolicy{Inject: e.rulesFor(p)}
	pol.Pass = passLess(e.pass(p), pol.Inject)
	if !task && e.ssh != nil {
		// Its ssh reaches the hosts its tags name, as the home it would
		// otherwise use is hidden.
		pol.SSH = e.ssh(p)
	}
	// The agent's own inbox is made now, so it is there to keep: media its
	// user sends while it runs lands in it, in its sight, while every other
	// agent's stays hidden with the rest of pao's state (ADR-0080).
	ownInbox := filepath.Join(e.inbox, p.Name)
	if err := os.MkdirAll(ownInbox, 0o700); err != nil {
		return "", nil, fmt.Errorf("egress: make the agent's inbox: %w", err)
	}
	spec := confine.Spec{
		Mask:     slices.Clone(e.mask),
		Forwards: []confine.Forward{{Addr: listen, Socket: e.mcpSock}},
	}
	if err := e.homeView(&spec, p); err != nil {
		return "", nil, err
	}
	if hasOwn {
		spec.Keep = append(spec.Keep, own.Dir)
		for _, s := range own.Shown {
			spec.Places = append(spec.Places, confine.Place{From: s.From, At: s.At})
		}
	}
	if e.hides != nil {
		hide, err := hidden(e.hides(p))
		if err != nil {
			return "", nil, err
		}
		spec.Hide = hide
	}
	eg, err := e.drv.Open(context.Background(), p.Name, pol)
	if err != nil {
		return "", nil, err
	}
	spec.Socket = eg.Socket
	if err := e.privateHome(&spec, p, task, ms); err != nil {
		_ = e.drv.Close(p.Name)
		return "", nil, fmt.Errorf("private home: %w", err)
	}
	if start.Policy != nil {
		if err := placePolicy(&spec, start.Policy); err != nil {
			_ = e.drv.Close(p.Name)
			return "", nil, fmt.Errorf("agent policy: %w", err)
		}
	}
	if start.Project != nil && (p.Provisioned || (auto && p.AssignedHome)) {
		placed, err := e.placeSettings(&spec, p, start.Project, ms)
		if err != nil {
			_ = e.drv.Close(p.Name)
			return "", nil, fmt.Errorf("agent settings: %w", err)
		}
		if placed {
			command = start.Project.Command
		}
	}
	spec.Keep = append([]string{p.Workdir, filepath.Join(e.runSecrets, p.Name), ownInbox}, spec.Keep...)
	if e.mounts != nil || policy {
		spec.PidFile = filepath.Join(filepath.Dir(eg.Socket), nsPidFile)
	}
	if e.mounts != nil {
		e.mu.Lock()
		err := e.mounts.claim(p.Name, p.Workdir, ms)
		if err == nil {
			if memory := e.mounts.memoryOf(p.Tags); memory != "" {
				e.mounts.memory[p.Name] = memory
			}
			if err = e.mounts.apply(&spec, p.Workdir, ms); err != nil {
				e.mounts.release(p.Name)
			}
		}
		e.mu.Unlock()
		if err != nil {
			_ = e.drv.Close(p.Name)
			return "", nil, err
		}
	}
	// pao's sockets and the agent's proxy are reached, never changed: a
	// socket is connected to on a read-only mount all the same.
	spec.ReadOnly = append(append(slices.Clone(e.keep), filepath.Dir(eg.Socket)), spec.ReadOnly...)
	if eg.SSHDir != "" {
		// Where its ssh looks, in the home it otherwise does not see.
		spec.Places = append(spec.Places, confine.Place{From: eg.SSHDir, At: filepath.Join(filepath.Clean(e.home), ".ssh")})
	}
	if e.mounts != nil {
		// Its home is hidden: its folders are shown there too, last, so
		// nothing else it sees is covered by them.
		e.mu.Lock()
		e.mounts.showInHidden(&spec, p.Name, e.home, ms)
		e.mu.Unlock()
	}
	if !task || auto || policy {
		// The agent's proxy is served again for it if pao restarts while it
		// runs; nothing else of its network would reach it then.
		var marker []byte
		if task {
			marker = []byte(taskMarker)
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(eg.Socket), againMarker), marker, 0o600); err != nil {
			_ = e.drv.Close(p.Name)
			return "", nil, fmt.Errorf("egress: %w", err)
		}
		if e.mounts != nil {
			e.mu.Lock()
			h := held{Mounts: ms, Memory: e.mounts.memory[p.Name], Shown: e.mounts.shown[p.Name]}
			e.mu.Unlock()
			if err := writeHeld(filepath.Dir(eg.Socket), h); err != nil {
				e.mu.Lock()
				e.mounts.release(p.Name)
				e.mu.Unlock()
				_ = e.drv.Close(p.Name)
				return "", nil, fmt.Errorf("egress: %w", err)
			}
		}
	}
	e.mu.Lock()
	e.confined[p.Name] = true
	e.mu.Unlock()
	return confine.PaneCommand(e.self, spec, command), append(env, eg.Env...), nil
}

// hidden are the folders to hide, each made empty on the host where there is
// none yet: one the user makes while the agent runs is then hidden too, as a
// folder hidden only where it exists would not be (ADR-0117 point 2).
func hidden(dirs []string) ([]string, error) {
	for _, d := range dirs {
		if !filepath.IsAbs(d) {
			return nil, fmt.Errorf("egress: %q to hide is not an absolute path: no home directory to hide it in", d)
		}
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("egress: make %s, to hide it: %w", d, err)
		}
	}
	return dirs, nil
}

// againMarker marks an agent's egress directory as one to serve again if pao
// restarts while the agent runs. An empty marker is a sandboxed agent, served
// again with its ssh; openMarker an unconfined one; taskMarker a task-agent,
// and any other an older pao wrote, served with no ssh.
const (
	againMarker = "serve-again"
	openMarker  = "open"
	taskMarker  = "task"
)

// rulesFor are p's inject rules: the node's, and its account's login when the
// account has one (ADR-0111).
func (e *Plane) rulesFor(p core.Profile) []core.InjectRule {
	var out []core.InjectRule
	for _, r := range e.injectRules() {
		// A secret reaches an agent only through a tag it carries: one with no
		// tags reaches none, and one it gains later reaches it at its next
		// start. A tag it loses stops the fill at once, at the proxy.
		if carriesOne(p.Tags, r.Tags) {
			out = append(out, r)
		}
	}
	if e.login != nil {
		if r, ok := e.login(p); ok {
			out = append(out, r)
		}
	}
	return out
}

// injectRules are a rule for each secret pao injects, with the tags one of
// which an agent must carry for it to be put in (ADR-0109).
func (e *Plane) injectRules() []core.InjectRule {
	return injectRules(e.secrets)
}

func injectRules(secrets []config.Secret) []core.InjectRule {
	var out []core.InjectRule
	for _, s := range secrets {
		if s.Inject == nil {
			continue
		}
		out = append(out, core.InjectRule{Secret: s.Name, Hosts: slices.Clone(s.Inject.Hosts), Env: s.Inject.Env, Tags: slices.Clone(s.Tags)})
	}
	return out
}

// passLess is pass without the hosts a secret is put into calls to: such a
// host is intercepted, and a call to it with no placeholder goes on
// untouched.
func passLess(pass []string, rules []core.InjectRule) []string {
	var out []string
	for _, h := range pass {
		if !slices.ContainsFunc(rules, func(r core.InjectRule) bool { return slices.Contains(r.Hosts, h) }) {
			out = append(out, h)
		}
	}
	return out
}

// Adopt serves again the proxy of an agent taken back after a restart, if its
// session was started confined by the run before, and holds it confined: the
// confinement it was started in is still the one it runs in. It reports
// whether it did.
func (e *Plane) Adopt(p core.Profile) (bool, error) {
	marker, err := os.ReadFile(filepath.Join(e.drv.Dir, p.Name, againMarker))
	if err != nil {
		return false, nil
	}
	if string(marker) == openMarker {
		if _, err := e.drv.Reopen(context.Background(), p.Name, core.EgressPolicy{Open: true, Inject: e.rulesFor(p)}); err != nil {
			return false, err
		}
		return true, nil
	}
	pol := core.EgressPolicy{Inject: e.rulesFor(p)}
	pol.Pass = passLess(e.pass(p), pol.Inject)
	if len(marker) == 0 && e.ssh != nil {
		pol.SSH = e.ssh(p)
	}
	if _, err := e.drv.Reopen(context.Background(), p.Name, pol); err != nil {
		return false, err
	}
	e.mu.Lock()
	e.confined[p.Name] = true
	if e.mounts != nil {
		// It holds what is mounted in it, as recorded when it started and
		// whenever a folder was taken back: a tag it gained since names a
		// folder mounted only at its next start. With no record, as for an
		// agent an older pao started, it holds what its tags say, but that is
		// not told to it. A folder another holds read-write as well is said,
		// not taken from either (ADR-0112 point 3).
		h, known := readHeld(filepath.Join(e.drv.Dir, p.Name))
		ms := h.Mounts
		if !known {
			ms = e.mounts.Of(p.Tags)
		}
		if err := e.mounts.claim(p.Name, p.Workdir, ms); err != nil {
			slog.Warn("tag mounts: an agent taken back holds a folder another holds read-write", "agent", p.Name, "error", err)
			e.mounts.held[p.Name] = ms
			e.mounts.home[p.Name] = p.Workdir
		}
		if h.Memory != "" {
			e.mounts.memory[p.Name] = h.Memory
		}
		if len(h.Shown) > 0 {
			e.mounts.shown[p.Name] = h.Shown
		}
		if !known {
			e.mounts.unsure[p.Name] = true
			slog.Info("tag mounts: an agent taken back has no record of what is mounted in it, so its folders are not told to it until it starts again", "agent", p.Name)
		}
	}
	e.mu.Unlock()
	return true, nil
}

// HeldMounts are the folders mounted in the confined agent named, its
// session's memory folder, and whether it is confined here with any known
// held: what is mounted, not what its tags say, as a folder a tag it gained
// names waits for its next start. An agent taken back with no record of what
// is mounted in it has none known.
func (e *Plane) HeldMounts(agent string) ([]config.Mount, string, bool) {
	if e.mounts == nil {
		return nil, "", false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	ms, ok := e.mounts.held[agent]
	if e.mounts.unsure[agent] {
		return nil, "", false
	}
	return slices.Clone(ms), e.mounts.memory[agent], ok
}

// Retag takes back, at once, the folders a confined agent no longer carries a
// tag for (ADR-0112 point 6).
func (e *Plane) Retag(agent string, tags []string) error {
	if e.mounts == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.mounts.retag(agent, filepath.Join(e.drv.Dir, agent), tags)
}

// privateHome never persists the root: startup files and mount points must
// be fresh on each launch. Configured agents keep only tool caches between
// sessions. Provisioned agents lose everything here when the run ends.
func (e *Plane) privateHome(s *confine.Spec, p core.Profile, task bool, ms []config.Mount) error {
	s.Home = filepath.Clean(e.home)
	if err := os.Mkdir(filepath.Join(filepath.Dir(s.Socket), "home"), 0700); err != nil {
		return err
	}
	if p.Provisioned || task {
		return nil
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(p.User+"\x00"+p.Name)))
	root := filepath.Join(filepath.Dir(e.drv.Dir), "agent-caches", id)
	reserved := slices.Concat(s.Keep, s.ReadOnly, s.Hide, e.keep, []string{p.Workdir, e.self, filepath.Dir(s.Socket), filepath.Join(e.inbox, p.Name), filepath.Join(e.runSecrets, p.Name)})
	for _, pl := range s.Places {
		reserved = append(reserved, pl.At)
	}
	for _, m := range ms {
		reserved = append(reserved, mountPoint(s.Home, m))
	}
	for _, name := range []string{".cache", "go"} {
		target := filepath.Join(s.Home, name)
		// Never cover a kept path (for example a checkout under ~/go/src).
		if slices.ContainsFunc(reserved, func(path string) bool { return under(target, path) || under(path, target) }) {
			continue
		}
		source := filepath.Join(root, name)
		if err := os.MkdirAll(source, 0700); err != nil {
			return err
		}
		s.Places = append(s.Places, confine.Place{From: source, At: target, Write: true})
	}
	return nil
}

// homeView hides pao's home from a sandboxed agent but for what is bound
// back (ADR-0097 points 1 and 2): writable, what its backend keeps of its
// own there; read-only, the pao binary its gate hook runs, the program its
// profile starts, what of its backend's settings could turn the hook off, and
// the backend's directories in its working directory, made first where there
// are none so that none can be made with settings in it. Its working
// directory, its inbox and pao's sockets are kept as for every confined
// agent.
func (e *Plane) homeView(s *confine.Spec, p core.Profile) error {
	home := filepath.Clean(e.home)
	if !filepath.IsAbs(home) || home == "/" {
		return fmt.Errorf("sandbox: no home directory to hide from %s", p.Name)
	}
	if p.Workdir == "" {
		return fmt.Errorf("sandbox: %s has no working directory to sandbox it in: set workdir in its file", p.Name)
	}
	if under(filepath.Clean(p.Workdir), home) {
		return fmt.Errorf("sandbox: %s's working directory %q holds pao's home, which a sandboxed agent may not see", p.Name, p.Workdir)
	}
	s.Mask = append(s.Mask, home)
	var rw, ro []string
	if e.binds != nil {
		rw, ro = e.binds(p)
	}
	s.Keep = append(s.Keep, rw...)
	s.ReadOnly = append(s.ReadOnly, e.self)
	s.ReadOnly = append(s.ReadOnly, program(p, home)...)
	s.ReadOnly = append(s.ReadOnly, ro...)
	for _, k := range e.kept {
		d := filepath.Join(p.Workdir, k)
		if err := os.Mkdir(d, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("sandbox: make %s, to hold it read-only: %w", d, err)
		}
		s.ReadOnly = append(s.ReadOnly, d)
	}
	return nil
}

// Reopen the live mount for every check, including adoption after a
// daemon restart. A policy left in the staging area alone proves nothing.
func (e *Plane) PolicyCheck(agent string) func(backend.SystemPolicy) bool {
	dir := filepath.Join(e.drv.Dir, agent)
	return func(want backend.SystemPolicy) bool {
		pid, err := namespacePID(dir)
		if err != nil {
			return false
		}
		source := filepath.Join(dir, "policy", filepath.Base(want.Path))
		return confine.PolicyMounted(pid, source, want.Path, want.Data)
	}
}

// Stage only in the new run directory. Keep an operator's project settings
// in use, but cover settings from a profile source for the entire session
// (ADR-0033). Registered tasks can be confined without homeView.
func (e *Plane) placeSettings(spec *confine.Spec, p core.Profile, settings *backend.ProjectSettings, ms []config.Mount) (bool, error) {
	dir := settings.Dir
	if !slices.Contains(e.kept, dir) || settings.Command == "" || len(settings.Files) == 0 {
		return false, errors.New("invalid backend settings directory or command")
	}
	if !filepath.IsAbs(p.Workdir) || filepath.Clean(p.Workdir) != p.Workdir {
		return false, errors.New("expected an absolute, clean agent workdir")
	}
	at, err := settingsTarget(p.Workdir, dir, ms)
	if err != nil {
		return false, err
	}
	if !p.Provisioned {
		entries, err := os.ReadDir(at)
		if err != nil {
			return false, err
		}
		if len(entries) != 0 {
			return false, nil
		}
	}
	from := filepath.Join(filepath.Dir(spec.Socket), "settings")
	if err := os.Mkdir(from, 0700); err != nil {
		return false, err
	}
	for name, data := range settings.Files {
		if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
			return false, errors.New("invalid backend settings file")
		}
		if err := os.WriteFile(filepath.Join(from, name), data, 0600); err != nil {
			return false, err
		}
	}
	if policy := settings.Policy; policy != nil {
		if !p.Provisioned {
			return false, errors.New("project policy requires a provisioned project")
		}
		if err := placePolicy(spec, policy); err != nil {
			return false, err
		}
	}
	spec.Places = append(spec.Places, confine.Place{From: from, At: at})
	if p.Provisioned && len(settings.ProvisionedMasks) > 0 {
		empty := filepath.Join(filepath.Dir(spec.Socket), "empty-settings")
		if err := os.Mkdir(empty, 0700); err != nil {
			return false, err
		}
		for i, name := range settings.ProvisionedMasks {
			if !strings.HasPrefix(name, ".") || name == ".git" || name == dir || slices.Contains(settings.ProvisionedMasks[:i], name) {
				return false, errors.New("invalid profile settings mask")
			}
			target, err := settingsTarget(p.Workdir, name, ms)
			if err != nil {
				return false, err
			}
			spec.Places = append(spec.Places, confine.Place{From: empty, At: target})
		}
	}
	return true, nil
}

func settingsTarget(workdir, dir string, ms []config.Mount) (string, error) {
	if !filepath.IsLocal(dir) || filepath.Base(dir) != dir || dir == "." {
		return "", errors.New("invalid backend settings directory")
	}
	at := filepath.Join(workdir, dir)
	for _, m := range ms {
		if under(at, mountPoint(workdir, m)) {
			return "", fmt.Errorf("mount overlaps settings at %s", at)
		}
	}
	if err := os.Mkdir(at, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	info, err := os.Lstat(at)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("expected a settings directory at %s", at)
	}
	return at, nil
}

// program is what of the program p's startup command runs is in home, to be
// bound back read-only: the name it is found by, and where that really is when
// it is a link, with the directory it is in, which holds what it loads; but
// never home itself, which would show all of it.
func program(p core.Profile, home string) []string {
	f := strings.Fields(p.Startup.Command)
	if len(f) == 0 {
		return nil
	}
	found, err := exec.LookPath(f[0])
	if err != nil {
		return nil
	}
	if found, err = filepath.Abs(found); err != nil {
		return nil
	}
	var out []string
	if strictlyUnder(home, found) {
		out = append(out, found)
	}
	if real, err := filepath.EvalSymlinks(found); err == nil && real != found && strictlyUnder(home, real) {
		if dir := filepath.Dir(real); strictlyUnder(home, dir) {
			out = append(out, dir)
		} else {
			out = append(out, real)
		}
	}
	return out
}

// ConfinedNow reports whether agent's live session was started confined.
func (e *Plane) ConfinedNow(agent string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.confined[agent]
}

// ModeInEffect is mode as the gate holds the agent to it: auto or skip only for
// a session started confined, ask otherwise (ADR-0097 point 4, ADR-0104 point
// 2).
func (e *Plane) ModeInEffect(mode func(string) core.Mode) func(string) core.Mode {
	return EffectiveMode(e.ConfinedNow, mode)
}

// EffectiveMode falls back to ask for modes requiring a confined session.
func EffectiveMode(confined func(string) bool, mode func(string) core.Mode) func(string) core.Mode {
	return func(agent string) core.Mode {
		m := mode(agent)
		if core.Narrowest(m).Confined() && !confined(agent) {
			return core.ModeAsk
		}
		return m
	}
}

// Stop closes the agent's egress when its session ends.
func (e *Plane) Stop(agent string) error {
	e.mu.Lock()
	delete(e.pending, agent)
	delete(e.confined, agent)
	if e.mounts != nil {
		e.mounts.release(agent)
	}
	e.mu.Unlock()
	return e.drv.Close(agent)
}

// Sweep removes what a previous run of the node left in the egress state,
// but for the directories of agents to serve again (see adopt). Those are for
// Prune, once the agents still running are known.
func (e *Plane) Sweep() error {
	return e.remove(func(_ string, again bool) bool { return !again })
}

// Prune removes the directories left to serve again of the agents that were
// not taken back: adopted says which were.
func (e *Plane) Prune(adopted func(agent string) bool) error {
	return e.remove(func(agent string, again bool) bool { return again && !adopted(agent) })
}

func (e *Plane) remove(drop func(agent string, again bool) bool) error {
	ents, err := os.ReadDir(e.drv.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, ent := range ents {
		dir := filepath.Join(e.drv.Dir, ent.Name())
		_, err := os.Lstat(filepath.Join(dir, againMarker))
		if !drop(ent.Name(), err == nil && ent.IsDir()) {
			continue
		}
		if err := proxy.RemoveRun(dir); err != nil {
			return err
		}
	}
	return nil
}

// InjectRule is the rule for a secret the operator configured for injection,
// or nil for a secret given as a file.
func InjectRule(o config.Orchestrator, secret string) *core.InjectRule {
	s, ok := o.Secret(secret)
	if !ok || s.Inject == nil {
		return nil
	}
	return &core.InjectRule{Secret: secret, Hosts: s.Inject.Hosts, Env: s.Inject.Env}
}

// clearShown takes away what showing the user's files in an agent's own home
// left at each of paths: a link, or the empty file or folder a sandbox made to
// put one over. Anything else there is the agent's and stays.
func clearShown(paths []string) error {
	for _, path := range paths {
		fi, err := os.Lstat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return err
		case fi.Mode()&fs.ModeSymlink != 0, fi.Mode().IsRegular() && fi.Size() == 0:
			if err := os.Remove(path); err != nil {
				return err
			}
		case fi.IsDir():
			if entries, err := os.ReadDir(path); err == nil && len(entries) == 0 {
				if err := os.Remove(path); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// linkShown shows the user's files in an unconfined agent's own home by a
// link to each, where the agent has put nothing of its own.
func linkShown(agent string, shown []backend.Shown) {
	for _, s := range shown {
		if err := os.Symlink(s.From, s.At); err != nil {
			slog.Warn("a file the agent's profile inherits is not shown in its own home", "agent", agent, "path", s.At, "error", err)
		}
	}
}

// InjectionCheck returns the credential conflict check for profiles.
func InjectionCheck(loader config.Loader, o config.Orchestrator) func(core.Profile) error {
	return func(p core.Profile) error {
		rules := injectRules(o.Secrets)
		if r, ok := (AccountLogins{Loader: loader, Config: o}).rule(p); ok {
			rules = append(rules, r)
		}
		return proxy.CheckCarried(rules, p.Tags)
	}
}

// SandboxError reports why confinement is unavailable on this node.
func (e *Plane) SandboxError() error { return e.why }

// Holds reports whether the agent started with the secret's placeholder.
func (e *Plane) Holds(agent, secret string) bool { return e.drv.Holds(agent, secret) }

// WatchRefusals connects login notices before serving any agent.
func (e *Plane) WatchRefusals(loader config.Loader, o config.Orchestrator, tell func(string)) {
	e.drv.Answered = (&refusals{loader: loader, o: o, tell: tell}).answered
}

// under reports whether p is dir or below it.
func under(dir, p string) bool { return p == dir || strictlyUnder(dir, p) }

// strictlyUnder reports whether p is below dir.
func strictlyUnder(dir, p string) bool {
	return strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

func placePolicy(spec *confine.Spec, policy *backend.SystemPolicy) error {
	parent := filepath.Dir(policy.Path)
	if filepath.Dir(parent) != "/etc" || filepath.Clean(policy.Path) != policy.Path || len(policy.Data) == 0 {
		return errors.New("invalid backend system policy")
	}
	source := filepath.Join(filepath.Dir(spec.Socket), "policy")
	if err := os.Mkdir(source, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(source, filepath.Base(policy.Path)), policy.Data, 0600); err != nil {
		return err
	}
	spec.Policy = &confine.Place{From: source, At: parent}
	return nil
}

// ShellAccess is available only behind the node's private network namespace.
func (e *Plane) ShellAccess(p core.Profile) ([]string, []string) {
	if e.off || p.Unconfined {
		return nil, nil
	}
	return e.drv.ShellAccess(p.Name, e.rulesFor(p))
}
