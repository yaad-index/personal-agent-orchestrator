package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/budget"
)

// StatuslineCmd is the status line pao installs on an agent whose backend has
// one (ADR-0110). It reads what the backend gives it on standard input,
// reports the account's limits to the node, and prints the line the backend
// draws. It never fails: a status line is not a gate, and what went wrong is
// drawn in the line instead.
// envAgent is the agent's name, which the control plane gives every agent it
// starts; the status line reports its limits under it.
const envAgent = "PAO_AGENT"

type StatuslineCmd struct {
	Backend string `name:"backend" help:"The backend running the status line, whose format it reads."`
}

// statuslineWithin bounds the report, so a node that does not answer never
// holds the backend's status line.
const statuslineWithin = 3 * time.Second

// Run implements statusline.
func (s StatuslineCmd) Run() error {
	ctx, cancel := context.WithTimeout(context.Background(), statuslineWithin)
	defer cancel()
	sl, _ := builtin.Table().StatusLiner(s.Backend)
	runStatusline(ctx, sl, os.Stdin, os.Stdout, os.Getenv(envAgent), os.Getenv(envGateSocket), budget.PostReport)
	return nil
}

type postReport func(ctx context.Context, socket, agent string, r budget.Report) error

func runStatusline(ctx context.Context, sl backend.StatusLiner, stdin io.Reader, stdout io.Writer, agent, socket string, post postReport) {
	line := func(text string) { _, _ = fmt.Fprintln(stdout, text) }
	if sl == nil {
		line("pao: no status line format for this backend")
		return
	}
	if agent == "" || socket == "" {
		line("pao: not started by pao")
		return
	}
	r, err := sl.ParseStatusLine(stdin)
	if err != nil {
		line("pao: budget not reported: " + err.Error())
		return
	}
	if err := post(ctx, socket, agent, r); err != nil {
		line("pao: budget not reported: " + err.Error())
		return
	}
	if r.Figure == nil {
		return
	}
	line(fmt.Sprintf("week %.0f%% left · five-hour %.0f%% left", r.Figure.Week.Left, r.Figure.FiveHour.Left))
}
