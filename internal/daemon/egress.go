package daemon

import (
	"context"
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

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
)

// egressPlane puts every task-agent behind the credential-injection plane
// where the node can confine it (ADR-0049): its pane runs confined, its only
// way out is its own proxy, and a secret configured for injection reaches it
// as a placeholder. Where the node cannot confine, a task with a secret to
// inject is refused and any other task-agent runs unconfined, and says so.
type egressPlane struct {
	drv  *egress.Driver
	self string
	// why is set when the node cannot confine.
	why error
	// mask and keep are the node's paths hidden from, and kept for, every
	// confined agent; listen is pao's MCP address, forwarded to mcpSock.
	mask, keep      []string
	listen, mcpSock string
	runSecrets      string
	// inbox holds each agent's media, one directory per agent (ADR-0066); a
	// confined agent sees its own (ADR-0080).
	inbox string

	// pass gives a profile's pass hosts: its backend's own and its own.
	pass func(core.Profile) []string
	// standby gives the hosts of the injectable secrets a confined standing
	// agent may be given for a task's run (ADR-0109): those of every secret
	// one of its tags, or none, grants.
	standby func(core.Profile) []string

	// home is pao's home directory, which an agent in auto mode sees none of
	// but what is bound back in (ADR-0097); binds gives what of it a
	// profile's backend needs to run, writable and read-only. kept are the
	// directories a backend keeps in a working directory, its settings among
	// them, which an agent in auto mode sees but cannot change.
	home  string
	binds func(core.Profile) (rw, ro []string)
	kept  []string
	// mode is an agent's permission mode as configured, read at its start.
	mode func(agent string) core.Mode
	// ssh gives an agent in auto or skip mode its own ssh (ADR-0104 point
	// 5): the hosts its tags name and the node's key. Nil, or nil for p,
	// gives none.
	ssh func(p core.Profile) *core.SSHReach

	mu      sync.Mutex
	pending map[string]*core.InjectRule
	// confined holds each agent whose session was started confined, until
	// it stops: only there is auto mode in effect (ADR-0097 point 4).
	confined map[string]bool
}

// setListen records the address pao's MCP is actually served on, which a
// confined agent's network forwards to mcpSock.
func (e *egressPlane) setListen(addr string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.listen = addr
}

// errUnconfined is returned by register for a task-agent that runs without the
// plane because the node cannot confine it.
var errUnconfined = errors.New("this node cannot confine a task-agent")

// socketsDir is the directory in pao's state its sockets are in.
const socketsDir = "sock"

// linkSocket makes old, where a socket used to be, a link to sock, so an agent
// started before the sockets moved still reaches it. A link already there is
// made again; anything else is left alone.
func linkSocket(sock, old string) error {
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

// newEgressPlane builds the plane. self is the pao binary a confined pane runs;
// empty means the node does not confine. fromEnv are the secrets' values read
// from the environment at start. sockDir holds pao's sockets.
func newEgressPlane(o config.Orchestrator, self string, fromEnv map[string]string, sockDir, mcpSock string, pass func(core.Profile) []string) *egressPlane {
	e := &egressPlane{
		pass:    pass,
		standby: func(p core.Profile) []string { return standbyHosts(o, p.Tags) },
		drv: &egress.Driver{Dir: filepath.Join(o.StateDir, "egress"),
			Secrets: core.SecretResolverFunc(resolveSecret(o, fromEnv)), SSHKey: sshKey(o, fromEnv)},
		self:       self,
		mask:       nodeMasks(o),
		keep:       []string{sockDir},
		mcpSock:    mcpSock,
		runSecrets: filepath.Join(o.StateDir, "run-secrets"),
		inbox:      filepath.Join(o.StateDir, inboxDir),
		pending:    map[string]*core.InjectRule{},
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

// register records agent as a task-agent before it starts, with the secret to
// inject into its calls, if any. Where the node cannot confine, a secret to
// inject is refused and anything else returns errUnconfined: the agent runs
// as before, and the caller says so.
func (e *egressPlane) register(agent string, inject *core.InjectRule) error {
	if e.why != nil {
		if inject != nil {
			return fmt.Errorf("task needs secret %q injected, and %v; it is refused rather than run unconfined", inject.Secret, e.why)
		}
		return fmt.Errorf("%w: %v", errUnconfined, e.why)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pending[agent] = inject
	return nil
}

// wrap returns the pane command and environment for p: confined behind its
// own proxy for a registered task-agent, and for an agent in auto or skip mode
// with a default-deny view of pao's home besides (ADR-0097, ADR-0104); unchanged
// for any other. An agent in auto or skip mode on a node that cannot confine
// runs as before, and the gate asks it as in ask mode.
func (e *egressPlane) wrap(p core.Profile, command string, env []string) (string, []string, error) {
	auto := e.mode != nil && e.mode(p.Name).Confined()
	e.mu.Lock()
	delete(e.confined, p.Name)
	inject, task := e.pending[p.Name]
	listen := e.listen
	e.mu.Unlock()
	if !task && auto && e.why != nil {
		slog.Warn("an agent in auto or skip mode runs unconfined, so it is asked as in ask mode", "agent", p.Name, "reason", e.why)
		return command, env, nil
	}
	if !task && !auto {
		return command, env, nil
	}
	if listen == "" {
		return "", nil, errors.New("egress: pao's MCP address is not known yet")
	}
	pol := core.EgressPolicy{Pass: e.pass(p)}
	if inject != nil {
		pol.Inject = []core.InjectRule{*inject}
	}
	if !task {
		pol.Standby = e.standbyFor(p, pol.Pass)
	}
	if auto && e.ssh != nil {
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
	if auto {
		if err := e.homeView(&spec, p); err != nil {
			return "", nil, err
		}
	}
	eg, err := e.drv.Open(context.Background(), p.Name, pol)
	if err != nil {
		return "", nil, err
	}
	spec.Socket = eg.Socket
	spec.Keep = append([]string{p.Workdir, filepath.Join(e.runSecrets, p.Name), ownInbox}, spec.Keep...)
	// pao's sockets and the agent's proxy are reached, never changed: a
	// socket is connected to on a read-only mount all the same.
	spec.ReadOnly = append(append(slices.Clone(e.keep), filepath.Dir(eg.Socket)), spec.ReadOnly...)
	if eg.SSHDir != "" {
		// Where its ssh looks, in the home it otherwise does not see.
		spec.Places = append(spec.Places, confine.Place{From: eg.SSHDir, At: filepath.Join(filepath.Clean(e.home), ".ssh")})
	}
	if auto {
		// The agent's proxy is served again for it if pao restarts while it
		// runs; nothing else of its network would reach it then.
		if err := os.WriteFile(filepath.Join(filepath.Dir(eg.Socket), againMarker), nil, 0o600); err != nil {
			_ = e.drv.Close(p.Name)
			return "", nil, fmt.Errorf("egress: %w", err)
		}
		e.mu.Lock()
		e.confined[p.Name] = true
		e.mu.Unlock()
	}
	return confine.PaneCommand(e.self, spec, command), append(env, eg.Env...), nil
}

// standbyFor is the standby hosts of p's egress, less any it passes: a pass
// host is reached untouched, so no secret is put into calls to it.
func (e *egressPlane) standbyFor(p core.Profile, pass []string) []string {
	if e.standby == nil {
		return nil
	}
	var out []string
	for _, h := range e.standby(p) {
		if !slices.Contains(pass, h) && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// standbyHosts are the hosts of every injectable secret that a subject
// carrying tags may name: one of its tags is the secret's, or the secret
// lists none (ADR-0044 point 2).
func standbyHosts(o config.Orchestrator, tags []string) []string {
	var out []string
	for _, s := range o.Secrets {
		if s.Inject == nil {
			continue
		}
		if len(s.Tags) > 0 && !slices.ContainsFunc(s.Tags, func(t string) bool { return slices.Contains(tags, t) }) {
			continue
		}
		out = append(out, s.Inject.Hosts...)
	}
	return out
}

// runningSecrets puts a task's injectable secret into the calls of a
// confined agent already running, for the task's run (ADR-0109). A secret
// held in a file is put only into a one-off's view, at its launch, so it is
// never ready here.
type runningSecrets struct {
	e    *egressPlane
	orch config.Orchestrator
}

func (r runningSecrets) Ready(agent, secret string) bool {
	rule := injectRule(r.orch, secret)
	if rule == nil || r.e.why != nil {
		return false
	}
	r.e.mu.Lock()
	confined := r.e.confined[agent]
	r.e.mu.Unlock()
	return confined && r.e.drv.Ready(agent, rule.Hosts)
}

func (r runningSecrets) Attach(agent, secret string) (string, []string, error) {
	rule := injectRule(r.orch, secret)
	if rule == nil {
		return "", nil, fmt.Errorf("secret %q is not one pao injects", secret)
	}
	ph, err := r.e.drv.Attach(agent, *rule)
	if err != nil {
		return "", nil, err
	}
	return ph, rule.Hosts, nil
}

func (r runningSecrets) Detach(agent, secret string) error { return r.e.drv.Detach(agent, secret) }

// againMarker marks an agent's egress directory as one to serve again if pao
// restarts while the agent runs: an agent in auto mode's, whose policy has
// nothing to inject.
const againMarker = "serve-again"

// adopt serves again the proxy of an agent taken back after a restart, if its
// session was started confined by the run before, and holds it confined: the
// confinement it was started in is still the one it runs in. It reports
// whether it did.
func (e *egressPlane) adopt(p core.Profile) (bool, error) {
	if _, err := os.Stat(filepath.Join(e.drv.Dir, p.Name, againMarker)); err != nil {
		return false, nil
	}
	pol := core.EgressPolicy{Pass: e.pass(p)}
	pol.Standby = e.standbyFor(p, pol.Pass)
	if e.ssh != nil {
		pol.SSH = e.ssh(p)
	}
	if _, err := e.drv.Reopen(context.Background(), p.Name, pol); err != nil {
		return false, err
	}
	e.mu.Lock()
	e.confined[p.Name] = true
	e.mu.Unlock()
	return true, nil
}

// homeView hides pao's home from an agent in auto mode but for what is bound
// back (ADR-0097 points 1 and 2): writable, what its backend keeps of its
// own there; read-only, the pao binary its gate hook runs, the program its
// profile starts, what of its backend's settings could turn the hook off, and
// the backend's directories in its working directory, made first where there
// are none so that none can be made with settings in it. Its working
// directory, its inbox and pao's sockets are kept as for every confined
// agent.
func (e *egressPlane) homeView(s *confine.Spec, p core.Profile) error {
	home := filepath.Clean(e.home)
	if !filepath.IsAbs(home) || home == "/" {
		return fmt.Errorf("auto mode: no home directory to hide from %s", p.Name)
	}
	if p.Workdir == "" || under(filepath.Clean(p.Workdir), home) {
		return fmt.Errorf("auto mode: %s's working directory %q holds pao's home, which an agent in auto mode may not see", p.Name, p.Workdir)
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
			return fmt.Errorf("auto mode: make %s, to hold it read-only: %w", d, err)
		}
		s.ReadOnly = append(s.ReadOnly, d)
	}
	return nil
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

// confinedNow reports whether agent's live session was started confined.
func (e *egressPlane) confinedNow(agent string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.confined[agent]
}

// modeInEffect is mode as the gate holds the agent to it: auto or skip only for
// a session started confined, ask otherwise (ADR-0097 point 4, ADR-0104 point
// 2).
func (e *egressPlane) modeInEffect(mode func(string) core.Mode) func(string) core.Mode {
	return func(agent string) core.Mode {
		m := mode(agent)
		if core.Narrowest(m).Confined() && !e.confinedNow(agent) {
			return core.ModeAsk
		}
		return m
	}
}

// stop closes the agent's egress when its session ends.
func (e *egressPlane) stop(agent string) error {
	e.mu.Lock()
	delete(e.pending, agent)
	delete(e.confined, agent)
	e.mu.Unlock()
	return e.drv.Close(agent)
}

// sweep removes what a previous run of the node left in the egress state,
// but for the directories of agents to serve again (see adopt). Those are for
// prune, once the agents still running are known.
func (e *egressPlane) sweep() error {
	return e.remove(func(_ string, again bool) bool { return !again })
}

// prune removes the directories left to serve again of the agents that were
// not taken back: adopted says which were.
func (e *egressPlane) prune(adopted func(agent string) bool) error {
	return e.remove(func(agent string, again bool) bool { return again && !adopted(agent) })
}

func (e *egressPlane) remove(drop func(agent string, again bool) bool) error {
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
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	return nil
}

// injectRule is the rule for a secret the operator configured for injection,
// or nil for a secret given as a file.
func injectRule(o config.Orchestrator, secret string) *core.InjectRule {
	s, ok := o.Secret(secret)
	if !ok || s.Inject == nil {
		return nil
	}
	return &core.InjectRule{Secret: secret, Hosts: s.Inject.Hosts, Env: s.Inject.Env}
}
