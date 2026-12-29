package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
)

// AgentCmd groups the commands that bring a configured agent up and down, and
// change the tags an agent carries and its permission mode.
type AgentCmd struct {
	Start   AgentStartCmd   `cmd:"" help:"Start a configured agent now, without waiting for a message."`
	Stop    AgentStopCmd    `cmd:"" help:"Stop a configured agent; its next message starts it again."`
	Restart AgentRestartCmd `cmd:"" help:"Restart an agent with a fresh conversation or use --resume to continue it."`
	Tags    AgentTagsCmd    `cmd:"" help:"Add or remove tags an agent carries, from its next call on, without a restart (ADR-0068)."`
	Workdir AgentWorkdirCmd `cmd:"" help:"Print the working directory of a configured agent on this node."`
	Mode    AgentModeCmd    `cmd:"" help:"Show an agent's permission mode, or set it to ask, auto, skip or plan, from its next call on (ADR-0094, ADR-0104)."`
}

// AgentStartCmd starts an agent.
type AgentStartCmd struct {
	NodeFlags
	Name string `arg:"" help:"Agent to start."`
}

// Run implements agent start.
func (c AgentStartCmd) Run() error { return agentAction(c.NodeFlags, os.Stdout, c.Name, "start") }

// AgentStopCmd stops an agent.
type AgentStopCmd struct {
	NodeFlags
	Name string `arg:"" help:"Agent to stop."`
}

// Run implements agent stop.
func (c AgentStopCmd) Run() error { return agentAction(c.NodeFlags, os.Stdout, c.Name, "stop") }

// AgentRestartCmd restarts an agent.
type AgentRestartCmd struct {
	Resume bool `help:"Reopen the recorded conversation with the running profile."`
	NodeFlags
	Name string `arg:"" help:"Agent to restart."`
}

// Run implements agent restart.
func (c AgentRestartCmd) Run() error {
	if c.Resume {
		return agentAction(c.NodeFlags, os.Stdout, c.Name, "resume")
	}
	return agentAction(c.NodeFlags, os.Stdout, c.Name, "restart")
}

func agentAction(f NodeFlags, w io.Writer, name, action string) error {
	cl, err := f.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	if err := cl.AgentAction(ctx, name, action); err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s: %s done\n", name, action)
	return err
}

// AgentTagsCmd changes the tags an agent carries while it runs (ADR-0068
// point 7). A configured agent's file is rewritten, so the change outlasts a
// restart; a task the agent works that needs a removed tag is paused.
type AgentTagsCmd struct {
	NodeFlags
	Name   string   `arg:"" help:"Agent whose tags to change, on this node."`
	Add    []string `help:"A tag to add (repeatable)."`
	Remove []string `help:"A tag to remove (repeatable)."`
}

// Run implements agent tags.
func (c AgentTagsCmd) Run() error { return c.run(os.Stdout) }

func (c AgentTagsCmd) run(w io.Writer) error {
	if len(c.Add) == 0 && len(c.Remove) == 0 {
		return errors.New("give --add or --remove")
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	out, err := cl.ChangeAgentTags(ctx, c.Name, local.TagChangeJSON{Add: c.Add, Remove: c.Remove})
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(w, "agent %s carries: %s\n", c.Name, tagList(out.Tags)); err != nil {
		return err
	}
	for _, m := range out.Mounts {
		if _, err := fmt.Fprintln(w, m); err != nil {
			return err
		}
	}
	return nil
}

// AgentWorkdirCmd prints the path resolved by the running node.
type AgentWorkdirCmd struct {
	NodeFlags
	Name string `arg:"" help:"Configured agent on this node."`
}

// Run implements agent workdir.
func (c AgentWorkdirCmd) Run() error { return c.run(os.Stdout) }

func (c AgentWorkdirCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	node, err := cl.Node(ctx)
	if err != nil {
		return err
	}
	for _, a := range node.Agents {
		if a.Name != c.Name {
			continue
		}
		if a.Workdir == "" {
			return fmt.Errorf("agent %q has no working directory available on this node", c.Name)
		}
		_, err = fmt.Fprintln(w, a.Workdir)
		return err
	}
	return fmt.Errorf("unknown agent %q", c.Name)
}

// AgentModeCmd shows or sets an agent's own permission mode (ADR-0094 point
// 6). A configured agent's file is rewritten, so the mode outlasts a restart.
type AgentModeCmd struct {
	NodeFlags
	Name string `arg:"" help:"Agent whose mode to show or set, on this node."`
	Mode string `arg:"" optional:"" enum:",ask,auto,skip,plan" default:"" help:"The mode to set: ask, auto, skip or plan. None shows the mode."`
}

// Run implements agent mode.
func (c AgentModeCmd) Run() error { return c.run(os.Stdout) }

func (c AgentModeCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	var m local.AgentModeJSON
	if c.Mode == "" {
		m, err = cl.AgentMode(ctx, c.Name)
	} else {
		m, err = cl.SetAgentMode(ctx, c.Name, c.Mode)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, command.ModeReply(c.Name, command.AgentMode{Set: m.Set, Mode: m.Mode, From: m.From}, c.Mode != ""))
	return err
}
