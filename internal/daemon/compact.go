package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/compact"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
)

// DefaultCompactQuiet is how long an agent whose turn has ended must have had
// nothing reach it or come from it before it is idle enough to compact in its
// ok zone (ADR-0069 point 3).
const DefaultCompactQuiet = time.Minute

// compactEnv is the node as the compactor sees it (ADR-0069): the gauge the
// followers feed, the gate's and the menus' pending questions, the agent's
// pane, and the paths into its session.
type compactEnv struct {
	work   *sync.Map // agent name to session work lock
	gauge  *compact.Gauge
	reg    *registry.Registry
	gates  *gate.Pending
	menus  *prompt.Pending
	plane  core.SessionContext
	router *route.Router
	// label gives what marks the prep prompt as pao's own notice (ADR-0061
	// point 3), as configured now.
	label func() string
	quiet time.Duration
	now   func() time.Time
}

var _ compact.Env = compactEnv{}

func (e compactEnv) Usage(agent string) (compact.Usage, bool) { return e.gauge.Latest(agent) }

// Quiet is the quiet reading of ADR-0067 point 4: the agent runs, its last
// turn has ended, and nothing has reached it or come from it for the quiet
// interval.
func (e compactEnv) Quiet(agent string) bool {
	if _, state, ok := e.reg.Lookup(agent); !ok || state != core.Running {
		return false
	}
	u, ok := e.gauge.Latest(agent)
	if !ok || !u.TurnEnded {
		return false
	}
	at, ok := e.reg.LastActive(agent)
	return ok && e.now().Sub(at) >= e.quiet
}

func (e compactEnv) GateAsked(agent string) bool {
	for _, w := range e.gates.List() {
		if w.Agent == agent {
			return true
		}
	}
	return false
}

func (e compactEnv) MenuAsked(agent string) bool {
	for _, w := range e.menus.List() {
		if w.Agent == agent {
			return true
		}
	}
	return false
}

// Blocked reports whether agent's pane matches its template's blocking
// pattern. A template with none has no menu pao can see. An agent that is not
// running, such as one still starting, is blocked, and so is one whose pane
// cannot be read: what is sent could land anywhere.
func (e compactEnv) Blocked(ctx context.Context, agent string) bool {
	p, state, ok := e.reg.Lookup(agent)
	if !ok || state != core.Running {
		return true
	}
	if p.Blocking == "" {
		return false
	}
	re, err := regexp.Compile(p.Blocking)
	if err != nil {
		return true
	}
	pane, err := e.plane.Pane(ctx, agent)
	return err != nil || re.MatchString(pane)
}

// Notice sends the prep prompt the way a task's notice reaches a running
// agent: from pao, through the router, with the notice label before it.
func (e compactEnv) Notice(ctx context.Context, agent, text string) error {
	// The router starts an agent that is not running; a prep prompt never
	// does.
	p, state, ok := e.reg.Lookup(agent)
	if !ok || state != core.Running {
		return fmt.Errorf("agent %q is not running", agent)
	}
	for _, r := range e.router.Deliver(ctx, []core.Profile{p}, core.Message{Sender: core.Pao, Text: e.label() + " " + text}) {
		if r.Err != nil {
			return r.Err
		}
	}
	return nil
}

func (e compactEnv) Send(ctx context.Context, agent, command string) error {
	return e.plane.Type(ctx, agent, command)
}

func (e compactEnv) Hold(agent string) func() {
	if e.work == nil {
		return e.plane.Hold(agent)
	}
	lock := e.sessionLock(agent)
	lock.Lock()
	release := e.plane.Hold(agent)
	return sync.OnceFunc(func() { defer lock.Unlock(); release() })
}

// compactLog writes each compaction to the node's log and, at the log level,
// to the agent's own output, so its owner sees it where it sees the agent's
// other activity (ADR-0069 point 5). The record is pao's words, not the
// agent's, so its text is marked as pao's; it stays the agent's message, which
// is what routes it to the agent's output.
func compactLog(ctx context.Context, layer *comm.Layer, views *views, level func() int) func(compact.Record) {
	return func(r compact.Record) {
		slog.Info("compaction", "agent", r.Agent, "moment", r.Trigger, "prepped", r.Prepped, "before", r.Before, "after", r.After, "done", r.Done)
		m := core.Message{Sender: r.Agent, Kind: core.MessageSystemEvent, Text: core.FromPao(r.String()), Time: time.Now()}
		at := func(l int) (core.Message, bool) { return m, l >= core.LevelLog }
		if err := layer.SendEntry(ctx, r.Agent, views.level(r.Agent, level()), at, nil); err != nil {
			slog.Warn("could not show a compaction in the agent's output", "agent", r.Agent, "error", err)
		}
	}
}

// alongside runs a and b together, and returns once both have.
func alongside(a, b func(ctx context.Context, p core.Profile)) func(ctx context.Context, p core.Profile) {
	return func(ctx context.Context, p core.Profile) {
		var wg sync.WaitGroup
		wg.Add(1)
		go func() { defer wg.Done(); b(ctx, p) }()
		a(ctx, p)
		wg.Wait()
	}
}
