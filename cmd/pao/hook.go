package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// Environment the control plane gives every agent it starts, which the hook
// reads to find the gate. Who is asking is the agent's token, never a name.
const envGateSocket = "PAO_GATE_SOCKET"

// HookCmd is the backend's pre-tool-call hook. It reads the hook payload on
// standard input, asks the node's gate, and prints the backend's decision. It
// fails closed: anything that goes wrong is a denial.
type HookCmd struct {
	// Within bounds how long the gate is waited for. The backend lets a call
	// through when its hook outlasts the backend's own time limit, so the hook
	// must answer, with a denial, before then.
	Within time.Duration `name:"within" help:"Deny if the gate has not answered within this long; zero waits as long as the backend does."`
	// Backend names the backend that runs the hook, whose format it reads and
	// answers in. A hook installed before the node named it has none, and is
	// read in the format of the build's one backend with a hook.
	Backend string `name:"backend" help:"The backend running the hook, whose format it speaks; empty is this build's only backend with a hook."`
}

// Run implements hook.
func (h HookCmd) Run() error {
	ctx := context.Background()
	if h.Within > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, h.Within)
		defer cancel()
	}
	hk, ok := builtin.Table().Hooker(h.Backend)
	if !ok {
		// With no format to answer in, there is nothing the backend would read
		// as an allow: a failing hook is the denial its wrapper makes of it.
		return fmt.Errorf("no backend %q with a hook in this build", h.Backend)
	}
	return runHook(ctx, hk, os.Stdin, os.Stdout, os.Getenv(backend.EnvAgentToken), os.Getenv(envGateSocket))
}

func runHook(ctx context.Context, hk backend.Hooker, stdin io.Reader, stdout io.Writer, token, socket string) error {
	deny := func(reason string) error {
		_, err := stdout.Write(append(hk.HookReply(false, reason), '\n'))
		return err
	}
	if token == "" || socket == "" {
		return deny("this agent was not started by pao, so there is no gate to ask")
	}
	in, err := hk.ParseHook(stdin)
	if err != nil {
		return deny("pao could not read the action: " + err.Error())
	}
	d, err := gate.Ask(ctx, socket, gate.Call{Token: token, Tool: in.Tool, Input: in.Input})
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		d = gate.Decision{Reason: "pao's gate did not answer in time"}
	}
	reason := d.Reason
	if !d.Allow {
		reason += ". Do not retry the same action; ask the operator if it is needed."
	}
	_, err = stdout.Write(append(hk.HookReply(d.Allow, reason), '\n'))
	return err
}
