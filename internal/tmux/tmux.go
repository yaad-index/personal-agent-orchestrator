// Package tmux is the terminal driver (ADR-0002): it runs agents in tmux
// sessions, pastes input into them and reads their pane. It talks to a
// dedicated tmux server (its own socket), so pao never touches the operator's
// own tmux sessions.
package tmux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// DefaultSocket is the tmux server socket name pao uses.
const DefaultSocket = "pao"

// commitTimeout bounds the tail of a paste that must complete once the text is
// in the pane (the settle pause and the submitting Enter).
const commitTimeout = 5 * time.Second

// SessionPrefix namespaces pao's sessions on the server.
const SessionPrefix = "pao-"

// ErrNoSession is returned when the named session does not exist.
var ErrNoSession = errors.New("no such session")

// Driver drives tmux. The zero value is not usable; use New.
type Driver struct {
	bin    string
	socket string
	// settle is how long to wait between a paste and the Enter that submits
	// it, so the terminal has taken the paste before the key arrives.
	settle time.Duration

	// env, when set, is the environment every tmux command runs with, so a
	// server this driver starts has that and nothing of pao's own, except
	// pao's TMUX_TMPDIR when env has none (see clientEnv).
	env []string

	mu         sync.Mutex
	pasteLocks map[string]*sync.Mutex
}

// Option configures a Driver.
type Option func(*Driver)

// WithSocket sets the tmux server socket name.
func WithSocket(name string) Option { return func(d *Driver) { d.socket = name } }

// WithBinary sets the tmux executable.
func WithBinary(path string) Option { return func(d *Driver) { d.bin = path } }

// WithEnv sets the environment (KEY=value entries) tmux is run with. A
// server it starts holds only that, and every session inherits it. The one
// exception is TMUX_TMPDIR: when env does not set it, pao's own is added,
// since it says where the server's socket is; a TMUX_TMPDIR in env wins.
func WithEnv(env []string) Option {
	return func(d *Driver) { d.env = append([]string{}, env...) }
}

// WithPasteSettle sets the pause between a paste and its submitting Enter.
func WithPasteSettle(dur time.Duration) Option { return func(d *Driver) { d.settle = dur } }

// New returns a Driver.
func New(opts ...Option) *Driver {
	d := &Driver{bin: "tmux", socket: DefaultSocket, settle: 200 * time.Millisecond, pasteLocks: make(map[string]*sync.Mutex)}
	for _, o := range opts {
		o(d)
	}
	return d
}

// SessionName is the tmux session name for an agent.
func SessionName(agent string) string { return SessionPrefix + agent }

// NewSession starts a detached session named for agent, running command in
// dir with env (KEY=value entries) added to its environment. It fails if the
// session already exists.
func (d *Driver) NewSession(ctx context.Context, agent, dir, command string, env []string) error {
	args := []string{"new-session", "-d", "-s", SessionName(agent)}
	if dir != "" {
		args = append(args, "-c", dir)
	}
	// What the driver was given goes to the session itself, not only to a
	// server it starts: a server already running holds what it started with.
	for _, e := range append(slices.Clone(d.env), env...) {
		args = append(args, "-e", e)
	}
	if d.env != nil {
		// Whatever the server holds, which tmux versions pass on to a new
		// pane differently, the command runs with only what the driver was
		// given, the session's own variables and those tmux sets for it.
		command = keepOnly(append(names(d.env), append(names(env), tmuxSets...)...), command)
	}
	// Record the initial pane in the same tmux command queue. The session
	// option survives a daemon restart and stays put when focus moves.
	args = append(args, command, ";", "set-option", "-F", "-t", exact(agent)+":", "@pao-pane", paneIdentity)
	_, err := d.run(ctx, nil, args...)
	return err
}

// KeepOnlyEnv unsets every variable of a running server's global environment
// that keep does not name, so a session started later does not inherit it. A
// server started before pao ran with its own environment still holds pao's
// earlier one until this. No server running is nothing to do.
func (d *Driver) KeepOnlyEnv(ctx context.Context, keep func(name string) bool) error {
	out, err := d.run(ctx, nil, "show-environment", "-g")
	if err != nil {
		if isNoSession(err) {
			return nil
		}
		return err
	}
	for _, line := range strings.Split(string(out), "\n") {
		name, _, _ := strings.Cut(line, "=")
		name = strings.TrimPrefix(name, "-")
		if name == "" || keep(name) {
			continue
		}
		if _, err := d.run(ctx, nil, "set-environment", "-g", "-u", name); err != nil {
			return err
		}
	}
	return nil
}

// HasSession reports whether the agent's session exists.
func (d *Driver) HasSession(ctx context.Context, agent string) (bool, error) {
	_, err := d.run(ctx, nil, "has-session", "-t", exact(agent))
	if err == nil {
		return true, nil
	}
	if isNoSession(err) {
		return false, nil
	}
	return false, err
}

// SessionLabel reads the launch label passed to NewSession. Older
// sessions have no label. Read only this value from the environment.
func (d *Driver) SessionLabel(ctx context.Context, agent string) (string, error) {
	p, err := d.agentPane(ctx, agent)
	return p.label, err
}

// SessionPane returns the window and pane IDs relative to the session,
// so an attaching client starts on the same pane that receives input.
func (d *Driver) SessionPane(ctx context.Context, agent string) (string, error) {
	p, err := d.agentPane(ctx, agent)
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(p.target, exact(agent)+":"), nil
}

// Sessions lists the agents that have a session on this server. A server
// that is not running has none.
func (d *Driver) Sessions(ctx context.Context) ([]string, error) {
	out, err := d.run(ctx, nil, "list-sessions", "-F", "#{session_name}")
	if err != nil {
		if isNoSession(err) {
			return nil, nil
		}
		return nil, err
	}
	var agents []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if agent, ok := strings.CutPrefix(line, SessionPrefix); ok && agent != "" {
			agents = append(agents, agent)
		}
	}
	return agents, nil
}

// KillSession ends the agent's session.
func (d *Driver) KillSession(ctx context.Context, agent string) error {
	_, err := d.run(ctx, nil, "kill-session", "-t", exact(agent))
	return err
}

// Capture returns the visible text of the agent's pane.
func (d *Driver) Capture(ctx context.Context, agent string) (string, error) {
	p, err := d.agentPane(ctx, agent)
	if err != nil {
		return "", err
	}
	out, err := d.run(ctx, nil, "capture-pane", "-p", "-t", p.target)
	return string(out), err
}

// SendKeys sends tmux key names, such as "Down" or "Enter", to the agent's pane,
// in order.
func (d *Driver) SendKeys(ctx context.Context, agent string, keys ...string) error {
	p, err := d.agentPane(ctx, agent)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if _, err := d.run(ctx, nil, "send-keys", "-t", p.target, k); err != nil {
			return err
		}
	}
	return nil
}

// Paste pastes text into the agent's terminal as one bracketed paste and then
// submits it with Enter. The text goes through a tmux buffer, never through
// shell or key parsing, so it arrives verbatim. Once the text is pasted the
// Enter is sent even if ctx is cancelled meanwhile; a cancelled ctx only stops a
// paste that has not started. Pastes to one agent are
// serialized: the buffer is per agent and a paste plus its Enter is one unit,
// so two inputs arriving together reach the terminal one after the other
// instead of interleaving.
func (d *Driver) Paste(ctx context.Context, agent, text string) error {
	lock := d.pasteLock(agent)
	lock.Lock()
	defer lock.Unlock()

	p, err := d.agentPane(ctx, agent)
	if err != nil {
		return err
	}
	buf := SessionName(agent)
	if _, err := d.run(ctx, strings.NewReader(text), "load-buffer", "-b", buf, "-"); err != nil {
		return err
	}
	if _, err := d.run(ctx, nil, "paste-buffer", "-p", "-d", "-b", buf, "-t", p.target); err != nil {
		return err
	}
	// The text is now in the pane, unsubmitted. From here the paste is one unit
	// that must finish: abandoning it on a cancelled context would leave the
	// text sitting in the input for the next paste to land on top of. So the
	// settle pause and the Enter run detached from ctx, bounded by commitTimeout.
	commit, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	time.Sleep(d.settle)
	current, err := d.agentPane(commit, agent)
	if err != nil {
		return err
	}
	if current != p {
		return fmt.Errorf("tmux pane for agent %q changed during paste", agent)
	}
	_, err = d.run(commit, nil, "send-keys", "-t", p.target, "Enter")
	return err
}

func (d *Driver) pasteLock(agent string) *sync.Mutex {
	d.mu.Lock()
	defer d.mu.Unlock()
	l, ok := d.pasteLocks[agent]
	if !ok {
		l = &sync.Mutex{}
		d.pasteLocks[agent] = l
	}
	return l
}

// exact makes tmux match the session name exactly rather than by prefix.
func exact(agent string) string { return "=" + SessionName(agent) }

const paneIdentity = "#{window_id}.#{pane_id}:#{pane_pid}"

// AgentGone distinguishes a dead agent from an idle pane and from a probe
// that could not identify the agent. A sibling window can outlive the agent.
func (d *Driver) AgentGone(ctx context.Context, agent string) bool {
	_, err := d.agentPane(ctx, agent)
	if ctx.Err() != nil {
		return false
	}
	if errors.Is(err, errPaneGone) {
		return true
	}
	re, ok := errors.AsType[*runError](err)
	if !ok {
		return false
	}
	// list-panes can report a missing session as a missing window.
	if strings.Contains(re.stderr, "can't find window") {
		_, err = d.run(ctx, nil, "has-session", "-t", exact(agent))
		re, ok = errors.AsType[*runError](err)
		if !ok || ctx.Err() != nil {
			return false
		}
	}
	return strings.Contains(re.stderr, "can't find session") ||
		strings.Contains(re.stderr, "no server running") ||
		(strings.Contains(re.stderr, "error connecting to") && strings.Contains(re.stderr, "No such file or directory"))
}

var errPaneGone = errors.New("original tmux pane exited")
var validPaneIdentity = regexp.MustCompile(`^@[0-9]+\.%[0-9]+:[0-9]+$`)

type agentPane struct{ target, pid, label string }

// Resolve the agent by its launch identity. Keep the explicit window and pane
// for the whole paste, including Enter. A respawn can reuse the pane ID
// with a different process. Old sessions lack the option and can only be
// identified when there is a single pane across all their windows.
func (d *Driver) agentPane(ctx context.Context, agent string) (agentPane, error) {
	const format = paneIdentity + " #{pane_dead} #{@pao-pane} #{PAO_SESSION_LABEL}"
	out, err := d.run(ctx, nil, "list-panes", "-s", "-t", exact(agent), "-F", format)
	if err != nil {
		return agentPane{}, err
	}
	rows := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	gone := false
	for _, row := range rows {
		fields := strings.SplitN(row, " ", 4)
		if len(fields) != 4 || (fields[1] != "0" && fields[1] != "1") {
			return agentPane{}, fmt.Errorf("invalid tmux pane information for agent %q", agent)
		}
		identity, recorded := fields[0], fields[2]
		legacy := recorded == "" && len(rows) == 1
		if !legacy && recorded == "" {
			continue
		}
		if !validPaneIdentity.MatchString(identity) || (!legacy && !validPaneIdentity.MatchString(recorded)) {
			return agentPane{}, fmt.Errorf("invalid tmux pane identity for agent %q", agent)
		}
		if fields[1] == "1" || (!legacy && recorded != identity) {
			gone = true
			continue
		}
		target, pid, ok := strings.Cut(identity, ":")
		if !ok || pid == "" || target == "" {
			continue
		}
		return agentPane{target: exact(agent) + ":" + target, pid: pid, label: fields[3]}, nil
	}
	if gone {
		return agentPane{}, fmt.Errorf("cannot identify the original tmux pane for agent %q: %w", agent, errPaneGone)
	}
	return agentPane{}, fmt.Errorf("cannot identify the original tmux pane for agent %q", agent)
}

type runError struct {
	args   []string
	stderr string
	err    error
}

func (e *runError) Error() string {
	return fmt.Sprintf("tmux %s: %v: %s", e.args[0], e.err, strings.TrimSpace(e.stderr))
}

func (e *runError) Unwrap() error { return e.err }

// isNoSession reports whether err says the server holds no such session: it
// has none by that name, or there is no server, including one that is exiting
// as its last session ends.
func isNoSession(err error) bool {
	var re *runError
	if !errors.As(err, &re) {
		return false
	}
	s := re.stderr
	return strings.Contains(s, "can't find session") ||
		strings.Contains(s, "no server running") ||
		strings.Contains(s, "error connecting to") ||
		strings.Contains(s, "server exited unexpectedly")
}

func (d *Driver) run(ctx context.Context, stdin *strings.Reader, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, d.bin, append([]string{"-L", d.socket}, args...)...)
	if d.env != nil {
		cmd.Env = clientEnv(d.env)
	}
	if stdin != nil {
		cmd.Stdin = stdin
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, &runError{args: args, stderr: stderr.String(), err: err}
	}
	return stdout.Bytes(), nil
}

// clientEnv is env, which the driver runs tmux with, and pao's own
// TMUX_TMPDIR. tmux finds the server's socket directory in its client's
// TMUX_TMPDIR, so that variable is part of how the driver addresses its
// server, as the socket name is: without it a driver given an environment
// would use /tmp whatever pao's environment says, and nothing else of pao
// would look there. A new pane still holds only what the driver keeps.
func clientEnv(env []string) []string {
	dir, ok := os.LookupEnv("TMUX_TMPDIR")
	if !ok || slices.Contains(names(env), "TMUX_TMPDIR") {
		return env
	}
	return append(slices.Clone(env), "TMUX_TMPDIR="+dir)
}

// tmuxSets are the variables tmux gives every pane itself.
var tmuxSets = []string{"TMUX", "TMUX_PANE", "TERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "COLORTERM", "PWD", "OLDPWD", "SHLVL"}

// names are the variable names of env (KEY=value entries).
func names(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if n, _, ok := strings.Cut(kv, "="); ok && n != "" {
			out = append(out, n)
		}
	}
	return out
}

// keepOnlyScript drops from its environment every variable not named in $0
// (space separated), then runs $1. Only names reach a command line, never a
// value.
const keepOnlyScript = `c=$1; k=" $0 "; set --; ` +
	`for v in $(env | sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p'); do ` +
	`case "$k" in *" $v "*) ;; *) set -- "$@" -u "$v" ;; esac; done; ` +
	`exec env "$@" sh -c "$c"`

// keepOnly is command run with only the variables named in keep.
func keepOnly(keep []string, command string) string {
	return "sh -c " + quote(keepOnlyScript) + " " + quote(strings.Join(keep, " ")) + " " + quote(command)
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
