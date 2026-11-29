package main

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/claudecode"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// Environment the control plane gives every agent it starts, which the hook
// reads to find the gate and say who is asking.
const (
	envAgent      = "PAO_AGENT"
	envGateSocket = "PAO_GATE_SOCKET"
)

// HookCmd is the backend's pre-tool-call hook. It reads the hook payload on
// standard input, asks the node's gate, and prints the backend's decision. It
// fails closed: anything that goes wrong is a denial.
type HookCmd struct {
	// Within bounds how long the gate is waited for. The backend lets a call
	// through when its hook outlasts the backend's own time limit, so the hook
	// must answer, with a denial, before then.
	Within time.Duration `name:"within" help:"Deny if the gate has not answered within this long; zero waits as long as the backend does."`
}

// Run implements hook.
func (h HookCmd) Run() error {
	ctx := context.Background()
	if h.Within > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, h.Within)
		defer cancel()
	}
	return runHook(ctx, os.Stdin, os.Stdout, os.Getenv(envAgent), os.Getenv(envGateSocket))
}

func runHook(ctx context.Context, stdin io.Reader, stdout io.Writer, agent, socket string) error {
	deny := func(reason string) error {
		_, err := stdout.Write(append(claudecode.HookOutput(false, reason), '\n'))
		return err
	}
	if agent == "" || socket == "" {
		return deny("this agent was not started by pao, so there is no gate to ask")
	}
	in, err := claudecode.ParseHookInput(stdin)
	if err != nil {
		return deny("pao could not read the action: " + err.Error())
	}
	d, err := gate.Ask(ctx, socket, gate.Request{Agent: agent, Tool: in.Tool, Input: in.Input})
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		d = gate.Decision{Reason: "pao's gate did not answer in time"}
	}
	reason := d.Reason
	if !d.Allow {
		reason += ". Do not retry the same action; ask the operator if it is needed."
	}
	_, err = stdout.Write(append(claudecode.HookOutput(d.Allow, reason), '\n'))
	return err
}
