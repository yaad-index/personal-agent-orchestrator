// Package hostexec runs one granted command on a host over pao's own ssh
// connection (ADR-0064). The connection is pinned: no ssh configuration is
// read, the host key must match one pao holds, the key is materialized for the
// run alone and removed when it ends, and nothing is forwarded. The command is
// an argv, each word quoted for the login user's POSIX shell, so that shell
// rebuilds exactly the argv that was checked. A run is capped in time, output
// and concurrency, and a cap that ends it is a typed failure.
package hostexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/shell"
)

// Target is where a run goes and as whom.
type Target struct {
	// Host is the host's name: the one its pinned keys are listed under.
	Host string
	// Address, when set, is where to connect: Host as resolved and checked by
	// the caller, so the name cannot resolve elsewhere between the check and
	// the connection. The host key is still checked under Host.
	Address string
	User    string
	// Port is the ssh port; empty for 22.
	Port string
	// KnownHosts are the host key lines pao trusts for Host, in known_hosts
	// form under Host's name alone, whatever the port. A run with none is
	// refused: the first key a host offers is never trusted.
	KnownHosts string
	// Key names the secret holding the private key, resolved for the run.
	Key string
}

// Run is one command to run.
type Run struct {
	Target
	// Argv is the checked command, run as written.
	Argv []string
	// Stdin is what the command reads, such as a script's fixed bytes; nil
	// for none.
	Stdin []byte
	// Resolve, when set, resolves the run's key in place of the runner's
	// Resolve: by the configuration its host was taken from.
	Resolve func(name string) ([]byte, error)
}

// Class is why a run ended short of the command's own exit.
type Class string

const (
	// ClassTimeout is a run that outlived its time cap.
	ClassTimeout Class = "timeout"
	// ClassOutput is a run whose output passed its cap.
	ClassOutput Class = "output-cap"
	// ClassBusy is a run refused because as many as the cap allows are
	// already running.
	ClassBusy Class = "busy"
	// ClassCanceled is a run whose caller ended it, as when its task was
	// canceled.
	ClassCanceled Class = "canceled"
)

// Failure is a run ended by pao, by class (ADR-0064 point 6).
type Failure struct {
	Class  Class
	Detail string
}

func (f *Failure) Error() string { return string(f.Class) + ": " + f.Detail }

// Result is what a run produced, up to where it ended.
type Result struct {
	Stdout, Stderr []byte
	// Exit is the remote command's exit status, or ssh's own 255 when the
	// connection failed; -1 when the run was ended by a Failure.
	Exit int
	// Failure says why pao ended the run, if it did.
	Failure *Failure
}

// Defaults for the caps.
const (
	DefaultTimeout    = 10 * time.Minute
	DefaultMaxOutput  = 1 << 20
	DefaultConcurrent = 4
)

// Runner runs commands. Its zero caps take the defaults.
type Runner struct {
	// SSH is the ssh binary; empty for "ssh" on PATH.
	SSH string
	// Dir holds each run's key and known hosts while it runs, one private
	// directory per run.
	Dir string
	// Resolve returns a secret's value. Its error never carries the value.
	Resolve func(name string) ([]byte, error)
	// Timeout caps a run's wall-clock time.
	Timeout time.Duration
	// MaxOutput caps a run's stdout and stderr together, in bytes.
	MaxOutput int
	// Concurrent caps how many runs are under way at once.
	Concurrent int
	// Live, when set, gives the caps the node's configuration holds now, read
	// as each run starts; a run keeps the caps it started with. Nil keeps
	// Timeout, MaxOutput and Concurrent as they are.
	Live func() Caps

	mu      sync.Mutex
	running int
}

// Caps are a run's limits. Zero in any is its default.
type Caps struct {
	Timeout    time.Duration
	MaxOutput  int
	Concurrent int
}

// caps are the limits a run starting now is held to.
func (r *Runner) caps() Caps {
	c := Caps{Timeout: r.Timeout, MaxOutput: r.MaxOutput, Concurrent: r.Concurrent}
	if r.Live != nil {
		c = r.Live()
	}
	if c.Timeout <= 0 {
		c.Timeout = DefaultTimeout
	}
	if c.MaxOutput <= 0 {
		c.MaxOutput = DefaultMaxOutput
	}
	if c.Concurrent <= 0 {
		c.Concurrent = DefaultConcurrent
	}
	return c
}

var (
	hostPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	userPattern = regexp.MustCompile(`^[a-z_][a-z0-9_.-]*$`)
	portPattern = regexp.MustCompile(`^[0-9]{1,5}$`)
)

// take holds a slot for a run, if fewer than limit are under way; a lower
// limit leaves the runs already under way to end as they would.
func (r *Runner) take(limit int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running >= limit {
		return false
	}
	r.running++
	return true
}

func (r *Runner) release() {
	r.mu.Lock()
	r.running--
	r.mu.Unlock()
}

// underWay is how many runs hold a slot.
func (r *Runner) underWay() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

// Run runs one command and returns what it produced. An error means the run
// never started: a bad target, no host key, a key that could not be had, or
// ssh that could not be run. A run that started returns its Result, with a
// Failure when pao ended it.
func (r *Runner) Run(ctx context.Context, run Run) (Result, error) {
	if err := run.validate(); err != nil {
		return Result{}, err
	}
	caps := r.caps()
	if !r.take(caps.Concurrent) {
		return Result{Exit: -1, Failure: &Failure{Class: ClassBusy, Detail: fmt.Sprintf("the limit of %d runs at once is reached", caps.Concurrent)}}, nil
	}
	defer r.release()

	dir, err := r.materialize(run)
	if err != nil {
		return Result{}, err
	}
	// The key lives for the run alone: gone when it ends, however it ends
	// (ADR-0064 point 4); a crash leaves it for Sweep.
	defer func() { _ = os.RemoveAll(dir) }()

	timeout := caps.Timeout
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ssh := r.SSH
	if ssh == "" {
		ssh = "ssh"
	}
	cmd := exec.Command(ssh, args(run, dir)...)
	// Only what ssh needs: no agent socket, no askpass, nothing of pao's.
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if run.Stdin != nil {
		cmd.Stdin = bytes.NewReader(run.Stdin)
	} // else stdin is the null device
	out := &capped{max: caps.MaxOutput, over: cancel}
	cmd.Stdout = out.stream(&out.stdout)
	cmd.Stderr = out.stream(&out.stderr)
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("ssh: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var werr error
	select {
	case werr = <-done:
	case <-rctx.Done():
		// The whole group: ssh and anything it started.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		werr = <-done
	}

	res := Result{Stdout: out.stdout.Bytes(), Stderr: out.stderr.Bytes(), Exit: cmd.ProcessState.ExitCode()}
	switch {
	case out.exceeded():
		res.Exit, res.Failure = -1, &Failure{Class: ClassOutput, Detail: fmt.Sprintf("the output passed %d bytes", caps.MaxOutput)}
	case ctx.Err() != nil:
		res.Exit, res.Failure = -1, &Failure{Class: ClassCanceled, Detail: "the run was ended by its caller"}
	case rctx.Err() != nil:
		res.Exit, res.Failure = -1, &Failure{Class: ClassTimeout, Detail: fmt.Sprintf("the run passed %s", timeout)}
	case werr != nil && res.Exit < 0:
		return res, fmt.Errorf("ssh: %w", werr)
	}
	return res, nil
}

func (run Run) validate() error {
	t := run.Target
	switch {
	case !hostPattern.MatchString(t.Host):
		return fmt.Errorf("host %q is not a host name", t.Host)
	case t.Address != "" && net.ParseIP(t.Address) == nil:
		return fmt.Errorf("address %q is not an IP address", t.Address)
	case !userPattern.MatchString(t.User):
		return fmt.Errorf("user %q is not a login user name", t.User)
	case t.Port != "" && !portPattern.MatchString(t.Port):
		return fmt.Errorf("port %q is not a number", t.Port)
	case strings.TrimSpace(t.KnownHosts) == "":
		return fmt.Errorf("no host key is pinned for %s: pao never trusts the first one a host offers", t.Host)
	case t.Key == "":
		return errors.New("no key is named")
	case len(run.Argv) == 0 || run.Argv[0] == "":
		return errors.New("no command")
	}
	return nil
}

// materialize makes the run's private directory with its key and known
// hosts, readable by the node user alone.
func (r *Runner) materialize(run Run) (string, error) {
	t, resolve := run.Target, run.Resolve
	if resolve == nil {
		resolve = r.Resolve
	}
	if resolve == nil {
		return "", errors.New("no way to resolve the run's key")
	}
	if r.Dir == "" {
		return "", errors.New("no directory for run material")
	}
	if err := os.MkdirAll(r.Dir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(r.Dir, 0o700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(r.Dir, "run-")
	if err != nil {
		return "", err
	}
	key, err := resolve(t.Key)
	if err == nil && len(key) == 0 {
		err = fmt.Errorf("key %q is empty", t.Key)
	}
	if err == nil {
		err = writePrivate(filepath.Join(dir, "key"), key)
	}
	if err == nil {
		err = writePrivate(filepath.Join(dir, "known_hosts"), []byte(t.KnownHosts+"\n"))
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func writePrivate(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(b)
	return errors.Join(werr, f.Close())
}

// args are ssh's arguments for run: no configuration read, the pinned key
// and host keys alone, nothing forwarded, no terminal, no prompt, and the
// destination as written (with no configuration, no alias can move it).
func args(run Run, dir string) []string {
	port := run.Port
	if port == "" {
		port = "22"
	}
	a := []string{"-F", "/dev/null"}
	for _, o := range []string{
		"IdentityFile=" + filepath.Join(dir, "key"),
		"IdentitiesOnly=yes",
		"IdentityAgent=none",
		"CertificateFile=none",
		"BatchMode=yes",
		"StrictHostKeyChecking=yes",
		"UserKnownHostsFile=" + filepath.Join(dir, "known_hosts"),
		"GlobalKnownHostsFile=/dev/null",
		"HostKeyAlias=" + run.Host,
		"UpdateHostKeys=no",
		"ProxyCommand=none",
		"ProxyJump=none",
		"ControlMaster=no",
		"ControlPath=none",
		"PermitLocalCommand=no",
		"ForwardAgent=no",
		"ForwardX11=no",
		"ClearAllForwardings=yes",
		"Tunnel=no",
		"RequestTTY=no",
		"ConnectTimeout=15",
		"ServerAliveInterval=15",
		"LogLevel=ERROR",
		"User=" + run.User,
		"Port=" + port,
	} {
		a = append(a, "-o", o)
	}
	dest := run.Host
	if run.Address != "" {
		dest = run.Address
	}
	return append(a, "-T", "--", dest, remote(run.Argv))
}

// remote is the command line the login shell on the host parses: each word
// single-quoted, so that shell splits it back into exactly argv and expands
// nothing (ADR-0064 point 2).
func remote(argv []string) string {
	q := make([]string, len(argv))
	for i, a := range argv {
		q[i] = shell.Quote(a)
	}
	return strings.Join(q, " ")
}

// Sweep removes every run's material: at start no run is under way, so any
// left is from one that ended without its cleanup.
func (r *Runner) Sweep() error {
	entries, err := os.ReadDir(r.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		errs = append(errs, os.RemoveAll(filepath.Join(r.Dir, e.Name())))
	}
	return errors.Join(errs...)
}

// capped collects stdout and stderr up to max bytes together, and calls over
// once when more arrives.
type capped struct {
	max  int
	over func()

	mu             sync.Mutex
	stdout, stderr bytes.Buffer
	n              int
	past           bool
}

type streamWriter struct {
	c   *capped
	buf *bytes.Buffer
}

func (c *capped) stream(buf *bytes.Buffer) *streamWriter { return &streamWriter{c: c, buf: buf} }

func (w *streamWriter) Write(p []byte) (int, error) {
	c := w.c
	c.mu.Lock()
	defer c.mu.Unlock()
	room := c.max - c.n
	if room > len(p) {
		room = len(p)
	}
	if room > 0 {
		w.buf.Write(p[:room])
		c.n += room
	}
	if room < len(p) && !c.past {
		c.past = true
		c.over()
	}
	// Report it all written, so the copy keeps draining until the kill.
	return len(p), nil
}

func (c *capped) exceeded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.past
}
