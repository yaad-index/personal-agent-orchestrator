package update

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// FirstSupervised is the first release that serves under a Supervisor: it
// says when it serves and then reports the update it was installed by. An
// update to an earlier release is refused, as nothing would report it.
const FirstSupervised = "pao-v0.35.0"

const (
	// readyWithin bounds how long a started build has to say it serves.
	readyWithin = 2 * time.Minute
	// upgradeWithin bounds a build's configuration upgrade.
	upgradeWithin = 2 * time.Minute
	// stopWithin is how long a build that failed to start has to stop when
	// asked before it is killed.
	stopWithin = 10 * time.Second
)

// Supervisor is the Lifecycle of a node updating its own build. The process
// that ran the node stays up as the supervisor: it starts each build as its
// child, and Install keeps the previous build until the child says it serves,
// so a build that accepts the configuration and then fails to start (on its
// listener, say) is stopped and the previous one started in its place. Once a
// build serves, the supervisor records the outcome, Releases the build to
// report it, and Supervises it for the rest of its run.
type Supervisor struct {
	// Args are the arguments a build runs the node with, after the binary.
	Args []string
	// Env is the environment a build starts with: the one the node started
	// with, so its configuration reads as it did.
	Env []string
	// Config is the path of the node's configuration file, which a build's
	// upgrade may change and a failed start puts back.
	Config string
	// ReadyWithin bounds how long a build has to say it serves; zero is
	// two minutes.
	ReadyWithin time.Duration

	child   *exec.Cmd
	exited  chan struct{}
	proceed *os.File
}

// Migrate runs binary's upgrades of the configuration (`pao config upgrade`),
// keeping the file as it was to put back if the build then fails to start.
func (s *Supervisor) Migrate(ctx context.Context, binary string) (func() error, error) {
	if s.Config == "" {
		return nil, errors.New("no configuration to upgrade")
	}
	info, err := os.Stat(s.Config)
	if err != nil {
		return nil, err
	}
	before, err := os.ReadFile(s.Config)
	if err != nil {
		return nil, err
	}
	undo := func() error { return putBack(s.Config, before, info.Mode().Perm()) }
	ctx, cancel := context.WithTimeout(ctx, upgradeWithin)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "config", "upgrade", s.Config)
	cmd.Env = s.Env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return undo, fmt.Errorf("the build's configuration upgrade failed: %w%s", err, said(out))
	}
	return undo, nil
}

// Restart starts binary as the supervisor's child and waits for it to say it
// serves. One that stops first, or does not say so in time, is stopped and
// its failure returned.
func (s *Supervisor) Restart(ctx context.Context, binary string) error {
	readyR, readyW, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = readyR.Close() }()
	proceedR, proceedW, err := os.Pipe()
	if err != nil {
		_ = readyW.Close()
		return err
	}
	cmd := exec.Command(binary, s.Args...)
	cmd.Env = append(withoutHandoff(s.Env), HandoffEnv+"="+handoffFDs)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, os.Stdout, os.Stderr
	cmd.ExtraFiles = []*os.File{readyW, proceedR}
	err = cmd.Start()
	_ = readyW.Close()
	_ = proceedR.Close()
	if err != nil {
		_ = proceedW.Close()
		return fmt.Errorf("start %s: %w", filepath.Base(binary), err)
	}
	exited := make(chan struct{})
	var exit error
	go func() { exit = cmd.Wait(); close(exited) }()
	ready := make(chan bool, 1)
	go func() {
		line, _ := bufio.NewReader(readyR).ReadString('\n')
		ready <- strings.TrimSpace(line) == "serving"
	}()
	within := s.ReadyWithin
	if within <= 0 {
		within = readyWithin
	}
	timer := time.NewTimer(within)
	defer timer.Stop()
	var failure error
	select {
	case ok := <-ready:
		if ok {
			s.child, s.exited, s.proceed = cmd, exited, proceedW
			return nil
		}
	case <-exited:
	case <-timer.C:
		failure = fmt.Errorf("the build did not say it serves within %s", within)
	case <-ctx.Done():
		failure = ctx.Err()
	}
	stop(cmd, exited)
	_ = proceedW.Close()
	if failure == nil {
		failure = fmt.Errorf("the build stopped before it served: %v", exit)
	}
	return failure
}

// Running says a build Restart started serves under the supervisor.
func (s *Supervisor) Running() bool { return s.child != nil }

// Release lets the serving build report the update, once its outcome is
// recorded.
func (s *Supervisor) Release() {
	if s.proceed != nil {
		_ = s.proceed.Close()
		s.proceed = nil
	}
}

// Supervise passes each signal from sigs on to the serving build and returns
// its exit status once it stops.
func (s *Supervisor) Supervise(sigs <-chan os.Signal) int {
	s.Release()
	if s.child == nil {
		return 0
	}
	for {
		select {
		case sig := <-sigs:
			_ = s.child.Process.Signal(sig)
		case <-s.exited:
			if code := s.child.ProcessState.ExitCode(); code >= 0 {
				return code
			}
			return 1
		}
	}
}

// Stop stops the serving build.
func (s *Supervisor) Stop() {
	s.Release()
	if s.child != nil {
		stop(s.child, s.exited)
	}
}

// stop asks cmd to stop and kills it if it has not within stopWithin.
func stop(cmd *exec.Cmd, exited <-chan struct{}) {
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(stopWithin):
		_ = cmd.Process.Kill()
		<-exited
	}
}

func withoutHandoff(env []string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, HandoffEnv+"=") {
			out = append(out, kv)
		}
	}
	return out
}

// putBack writes b to path whole, with perm.
func putBack(path string, b []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Chmod(perm)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	return err
}

// said is the tail of what a build printed, for an error.
func said(out []byte) string {
	s := strings.TrimSpace(string(out))
	if s == "" {
		return ""
	}
	if len(s) > 500 {
		s = "..." + s[len(s)-500:]
	}
	return ": " + s
}
