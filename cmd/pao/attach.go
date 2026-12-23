package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"syscall"
)

// AttachCmd attaches the operator's terminal to an agent's own, on this node.
// Detaching leaves the agent running.
type AttachCmd struct {
	NodeFlags
	Agent    string `arg:"" help:"Agent of this node to attach to."`
	ReadOnly bool   `short:"r" help:"Watch the terminal without typing into it."`
}

// execTmux replaces this process with tmux; a test swaps it out.
var execTmux = func(argv []string) error {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		return fmt.Errorf("attach needs tmux on this host: %w", err)
	}
	return syscall.Exec(bin, argv, os.Environ())
}

var paneSelector = regexp.MustCompile(`^@[0-9]+\.%[0-9]+$`)

// Run implements attach.
func (c AttachCmd) Run() error { return c.run(context.Background()) }

func (c AttachCmd) run(ctx context.Context) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	s, err := cl.AgentSession(ctx, c.Agent)
	if err != nil {
		return err
	}
	target := "=" + s.Session
	if s.Pane != "" {
		if !paneSelector.MatchString(s.Pane) {
			return fmt.Errorf("invalid agent pane returned by node")
		}
		target += ":" + s.Pane
	}
	argv := []string{"tmux", "-L", s.Socket, "attach-session", "-t", target}
	if c.ReadOnly {
		argv = append(argv, "-r")
	}
	return execTmux(argv)
}
