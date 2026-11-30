package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
)

// AgentCmd groups the commands that bring a configured agent up and down, and
// change the tags an agent carries.
type AgentCmd struct {
	Start   AgentStartCmd   `cmd:"" help:"Start a configured agent now, without waiting for a message."`
	Stop    AgentStopCmd    `cmd:"" help:"Stop a configured agent; its next message starts it again."`
	Restart AgentRestartCmd `cmd:"" help:"Stop a configured agent and start it again."`
	Tags    AgentTagsCmd    `cmd:"" help:"Add or remove tags an agent carries, from its next call on, without a restart (ADR-0068)."`
}

// AgentStartCmd starts an agent.
type AgentStartCmd struct {
	NodeFlags
	Name string `arg:"" help:"Agent to start; on this node or, at the master, on another."`
}

// Run implements agent start.
func (c AgentStartCmd) Run() error { return agentAction(c.NodeFlags, os.Stdout, c.Name, "start") }

// AgentStopCmd stops an agent.
type AgentStopCmd struct {
	NodeFlags
	Name string `arg:"" help:"Agent to stop; on this node or, at the master, on another."`
}

// Run implements agent stop.
func (c AgentStopCmd) Run() error { return agentAction(c.NodeFlags, os.Stdout, c.Name, "stop") }

// AgentRestartCmd restarts an agent.
type AgentRestartCmd struct {
	NodeFlags
	Name string `arg:"" help:"Agent to restart; on this node or, at the master, on another."`
}

// Run implements agent restart.
func (c AgentRestartCmd) Run() error { return agentAction(c.NodeFlags, os.Stdout, c.Name, "restart") }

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
	tags, err := cl.ChangeAgentTags(ctx, c.Name, local.TagChangeJSON{Add: c.Add, Remove: c.Remove})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "agent %s carries: %s\n", c.Name, tagList(tags))
	return err
}
