package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi/client"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/daemon"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodelog"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

// RunCmd runs the node daemon.
type RunCmd struct {
	Path string `arg:"" type:"existingfile" help:"Path to the orchestrator config file."`
}

// Run implements run.
func (c RunCmd) Run() error {
	cfg, problems, err := config.LoadForStartup(c.Path)
	if err != nil {
		return err
	}
	token := os.Getenv(cfg.Orchestrator.TokenEnv)
	if token == "" {
		return fmt.Errorf("environment variable %s (token_env) is empty: the local channel has no unauthenticated mode", cfg.Orchestrator.TokenEnv)
	}
	if err := os.MkdirAll(cfg.Orchestrator.StateDir, 0700); err != nil {
		return err
	}
	nodelog.Install(cfg.Orchestrator.StateDir, cfg.Orchestrator.Logs.MaxSize(), cfg.Orchestrator.Logs.Kept())
	slog.Info("node starting")
	for _, problem := range problems {
		slog.Warn("skills source problem", "error", problem)
	}
	// A node started by a supervising update says when it serves (ADR-0137
	// point 4); a later start of its own does not.
	handoff, env := update.TakeHandoff(startEnv)
	startEnv = env
	// The supervisor reads an update this node hands back where this node
	// keeps it, in its own state directory.
	record := daemon.UpdatePath(cfg.Orchestrator.StateDir)
	handoff.UpdateAt(record)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// A task-agent's pane runs this same binary to confine itself (ADR-0049).
	self, err := os.Executable()
	if err != nil {
		return err
	}
	path, err := filepath.Abs(c.Path)
	if err != nil {
		return err
	}
	if handoff == nil {
		// A start no supervisor made: a self-update a killed supervisor left
		// unfinished is undone before this build runs (#952).
		recoverSelfUpdate(self, cfg.Orchestrator.StateDir)
	}
	err = daemon.Run(ctx, cfg, token, daemon.Options{Self: self, ConfigPath: path, StartEnv: lookupStartEnv, StartEnviron: startEnv, Version: buildVersion(), Serving: handoff.Serving, LegacySupervisor: !handoff.InstallsStaged()})
	slog.Info("node stopped")
	if handoff != nil {
		// A supervised node hands its restart or update to its supervisor,
		// which makes it and stays the node's only one, however many updates
		// follow (ADR-0137 point 4).
		switch {
		case errors.Is(err, daemon.ErrUpdate):
			os.Exit(update.ExitUpdate)
		case errors.Is(err, daemon.ErrRestart):
			os.Exit(update.ExitRestart)
		}
		return err
	}
	if errors.Is(err, daemon.ErrUpdate) {
		// An agent's update (ADR-0137 point 4). This process stays up as the
		// supervisor: it installs the release, starts it as its child and
		// keeps the previous build until the child serves, starting the
		// previous one in its place if it does not. The child reports how it
		// went, and this process supervises it from then on, making the
		// restarts and updates it hands back.
		sup := &update.Supervisor{Args: os.Args[1:], Env: startEnv, Config: path, Record: record}
		sigs := make(chan os.Signal, 1)
		signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
		installUpdate(ctx, update.Install, record, self, sup)
		if sup.Running() {
			if ctx.Err() != nil {
				// Stopped while updating: stop the build that came up too.
				sup.Stop()
				return nil
			}
			stop()
			code := sup.Serve(sigs, self, func(ctx context.Context, record string) {
				installUpdate(ctx, update.Install, record, self, sup)
			})
			if code != 0 {
				os.Exit(code)
			}
			return nil
		}
		signal.Stop(sigs)
		if ctx.Err() != nil {
			return nil
		}
		// No build serves: the update was not installed, or neither build
		// came up. Start whichever is in place, as a restart does.
		err = daemon.ErrRestart
	}
	if errors.Is(err, daemon.ErrRestart) {
		// Start again in this same process, as the same binary at the same
		// path, so a new build there is the one that starts. It gets the
		// environment pao started with, which the node took its credentials
		// out of when it started.
		return syscall.Exec(self, os.Args, startEnv)
	}
	return err
}

// recoverSelfUpdate puts the previous build back when a self-update was
// swapped in but never finished, records that it was rolled back, and starts
// the build put back in place of this one.
func recoverSelfUpdate(self, stateDir string) {
	tag, err := update.Recover(self)
	if err != nil {
		slog.Error("self-update: an unfinished update could not be undone; updates are blocked until it is", "error", err)
		return
	}
	if tag == "" {
		return
	}
	slog.Error("self-update: an update was interrupted before the new build served; the previous build is back", "release", tag)
	// This image may be the build that failed; the one put back is the
	// previous one, whatever its version.
	o := update.Outcome{From: "the previous build", To: tag, Reason: "the update was interrupted before the new build served"}
	if err := update.RecordOutcome(stateDir, o); err != nil {
		slog.Error("self-update: the rollback could not be recorded", "error", err)
	}
	// The binary at self is now the previous build: run it, not this image.
	if err := syscall.Exec(self, os.Args, startEnv); err != nil {
		slog.Error("self-update: could not start the previous build", "error", err)
	}
}

// ChatCmd is a minimal client for the local channel: each line typed is sent
// to the target agent, and everything pao sends comes back as a channel shows
// it: `[sender]: text`, or `(pao): text` and `(pao)(level): text` for pao's
// own.
type ChatCmd struct {
	URL      string `help:"Base URL of the node's local channel." default:"http://127.0.0.1:7744" env:"PAO_URL"`
	TokenEnv string `name:"token-env" help:"Environment variable holding the channel token." default:"PAO_TOKEN"`
	To       string `help:"Agent name to send to." xor:"target"`
	Tag      string `help:"Tag to send to (every agent carrying it)." xor:"target"`
	Sender   string `help:"Sender name shown to the agent." default:"human"`
}

// Run implements chat.
func (c ChatCmd) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return c.run(ctx, os.Stdin, os.Stdout, os.Stderr, isTerminal(os.Stdout))
}

// isTerminal says whether f is a terminal, where bold shows; written to a
// file or a pipe, a line is left plain.
func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// chatLine is the line chat prints for a streamed message: as it is shown on
// every channel, `(pao)(level): text` for pao's notice (#1052). With bold,
// the notice's mark is bold, so it stands apart as it does on other channels.
func chatLine(j apitypes.MessageJSON, bold bool) string {
	m := j.Message()
	line := m.Shown()
	if mark := m.BoldMark(); bold && mark != "" {
		if rest, ok := strings.CutPrefix(line, mark); ok {
			return "\x1b[1m" + mark + "\x1b[0m" + rest
		}
	}
	return line
}

func (c ChatCmd) run(ctx context.Context, in io.Reader, out, errw io.Writer, bold bool) error {
	kind, value := "name", c.To
	if c.Tag != "" {
		kind, value = "tag", c.Tag
	}
	if value == "" {
		return fmt.Errorf("give --to <agent> or --tag <tag>")
	}
	token := os.Getenv(c.TokenEnv)
	if token == "" {
		return fmt.Errorf("environment variable %s is empty", c.TokenEnv)
	}
	client := &client.Client{URL: c.URL, Token: token}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	streamDone := make(chan error, 1)
	go func() {
		streamDone <- client.Stream(ctx, func(m apitypes.MessageJSON) {
			_, _ = fmt.Fprintln(out, chatLine(m, bold))
		})
	}()

	lines := make(chan string)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-streamDone:
			if err != nil {
				return fmt.Errorf("stream: %w", err)
			}
			return nil
		case line, ok := <-lines:
			if !ok {
				return nil
			}
			if strings.TrimSpace(line) == "" {
				continue
			}
			if decision, id, reason, ok := parseDecision(line); ok {
				if err := client.Decide(ctx, id, decision, reason); err != nil {
					_, _ = fmt.Fprintf(errw, "answer failed: %v\n", err)
				}
				continue
			}
			rep, err := client.Post(ctx, c.Sender, line, kind, value)
			if err != nil {
				_, _ = fmt.Fprintf(errw, "send failed: %v\n", err)
				continue
			}
			if rep.Reply != "" {
				_, _ = fmt.Fprintln(out, rep.Reply)
			}
			for _, r := range rep.Results {
				if r.Error != "" {
					_, _ = fmt.Fprintf(errw, "%s: %s\n", r.Agent, r.Error)
				}
			}
		}
	}
}

var questionID = regexp.MustCompile(`^q[0-9]+$`)

// parseDecision recognizes the operator's answers to the gate's questions:
// "/allow q1", "/always q1" and "/deny q1 [reason]". Any other line, including
// one that merely starts with a slash, is a message to the agent.
func parseDecision(line string) (decision, id, reason string, ok bool) {
	f := strings.Fields(line)
	if len(f) < 2 || !questionID.MatchString(f[1]) {
		return "", "", "", false
	}
	switch f[0] {
	case "/allow":
		if len(f) != 2 {
			return "", "", "", false
		}
		return "allow", f[1], "", true
	case "/always":
		// what it remembers: exactly this, or a command with "any" arguments
		// (ADR-0091)
		if len(f) > 3 {
			return "", "", "", false
		}
		return "always", f[1], strings.Join(f[2:], " "), true
	case "/deny":
		return "deny", f[1], strings.Join(f[2:], " "), true
	}
	return "", "", "", false
}

type NodeLogCmd struct {
	Path string `arg:"" type:"existingfile" help:"Node configuration file."`
	nodelog.Filter
}

func (c NodeLogCmd) Run() error {
	cfg, _, err := config.LoadForStartup(c.Path)
	if err != nil {
		return err
	}
	out, err := nodelog.Read(cfg.Orchestrator.StateDir, c.Filter)
	for _, line := range out.Lines {
		fmt.Println(line)
	}
	return err
}
