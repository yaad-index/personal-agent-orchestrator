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
	"os/exec"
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

	mu         sync.Mutex
	pasteLocks map[string]*sync.Mutex
}

// Option configures a Driver.
type Option func(*Driver)

// WithSocket sets the tmux server socket name.
func WithSocket(name string) Option { return func(d *Driver) { d.socket = name } }

// WithBinary sets the tmux executable.
func WithBinary(path string) Option { return func(d *Driver) { d.bin = path } }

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
	for _, e := range env {
		args = append(args, "-e", e)
	}
	args = append(args, command)
	_, err := d.run(ctx, nil, args...)
	return err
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
	out, err := d.run(ctx, nil, "display-message", "-p", "-t", pane(agent), "#{PAO_SESSION_LABEL}")
	return strings.TrimSuffix(string(out), "\n"), err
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
	out, err := d.run(ctx, nil, "capture-pane", "-p", "-t", pane(agent))
	return string(out), err
}

// SendKeys sends tmux key names, such as "Down" or "Enter", to the agent's pane,
// in order.
func (d *Driver) SendKeys(ctx context.Context, agent string, keys ...string) error {
	for _, k := range keys {
		if _, err := d.run(ctx, nil, "send-keys", "-t", pane(agent), k); err != nil {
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

	buf := SessionName(agent)
	if _, err := d.run(ctx, strings.NewReader(text), "load-buffer", "-b", buf, "-"); err != nil {
		return err
	}
	if _, err := d.run(ctx, nil, "paste-buffer", "-p", "-d", "-b", buf, "-t", pane(agent)); err != nil {
		return err
	}
	// The text is now in the pane, unsubmitted. From here the paste is one unit
	// that must finish: abandoning it on a cancelled context would leave the
	// text sitting in the input for the next paste to land on top of. So the
	// settle pause and the Enter run detached from ctx, bounded by commitTimeout.
	commit, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	time.Sleep(d.settle)
	_, err := d.run(commit, nil, "send-keys", "-t", pane(agent), "Enter")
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

// pane targets the active pane of the agent's session, matching the session
// name exactly (a pane target needs the trailing colon).
func pane(agent string) string { return exact(agent) + ":" }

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
