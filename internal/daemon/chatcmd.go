package daemon

import (
	"context"
	"errors"
	"fmt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agenthandle"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workfile"
)

// chatCommands is what pao's chat commands run (ADR-0026 point 2): the operator
// surface's own stream, binding, view, temporary-agent and gate operations, with the same checks, so a
// command can do nothing from chat that the operator could not do at the node.
type chatCommands struct {
	prompts  *prompt.Pending
	streams  *streamAPI
	standing *standingAPI
	temps    *tempAPI
	decider  *gateDecider
	// agents is the node's agent list: this node's agents and, on a master, those
	// in the mesh directory.
	agents interface{ Agents() []mcpsrv.AgentInfo }
	auth   access.Authorizer
	// profiles finds an agent of this node by name, for its working directory.
	profiles func(name string) (core.Profile, core.State, bool)
	// logs pauses and resumes the agents' log channels.
	logs interface {
		PauseLog(agent string, pause bool) error
	}
	// mode is an agent's permission mode (ADR-0094); nil shows none.
	mode func(agent string) core.Mode
	// modes reads and sets an agent's own mode (ADR-0094 point 6).
	modes local.AgentModer
	// views gives links to an agent's browser view (ADR-0101); nil gives none.
	views viewLinker
	// owners says whose each channel is, for an agent's log channel.
	owners owners
}

// viewLinker gives a fresh link to an agent's browser view.
type viewLinker interface {
	ViewLink(ctx context.Context, agent string) (upstream.ViewLink, error)
}

// browserViews asks the server marked view for a link, by the agent's handle.
// An agent with no handle has used no per-agent server, so it has no browser:
// asking makes no handle for it.
type browserViews struct {
	handles   *agenthandle.Ledger
	upstreams *upstream.Catalog
}

func (b browserViews) ViewLink(ctx context.Context, agent string) (upstream.ViewLink, error) {
	h, ok := b.handles.Kept(agent)
	if !ok {
		return upstream.ViewLink{}, upstream.ErrNoView
	}
	return b.upstreams.ViewLink(ctx, h)
}

// BrowserLink is a fresh link to the browser view of an agent of this node the
// operator may address. Where there is none to give, the refusal does not say
// whether the agent exists; a server that failed says so.
func (c chatCommands) BrowserLink(ctx context.Context, agent string) (command.BrowserLink, error) {
	refused := fmt.Errorf("no browser of agent %q to show you: it has not used one, or you may not address it", agent)
	p, _, ok := c.profiles(agent)
	if !ok || p.Node != "" || c.views == nil || !access.Allowed(c.auth, access.Operator, access.Route, access.AgentResource(p.Name, p.Tags)) {
		return command.BrowserLink{}, refused
	}
	l, err := c.views.ViewLink(ctx, agent)
	switch {
	case errors.Is(err, upstream.ErrNoView):
		return command.BrowserLink{}, refused
	case err != nil:
		return command.BrowserLink{}, err
	}
	return command.BrowserLink{URL: l.URL, Expires: l.Expires}, nil
}

// Mode is the operator surface's read, and with mode not empty set, of an
// agent's permission mode.
func (c chatCommands) Mode(ctx context.Context, agent, mode string) (command.AgentMode, error) {
	if c.modes == nil {
		return command.AgentMode{}, errors.New("this node does not set modes")
	}
	var (
		m   local.AgentModeJSON
		err error
	)
	if mode == "" {
		m, err = c.modes.AgentMode(ctx, agent)
	} else {
		m, err = c.modes.SetAgentMode(ctx, agent, mode)
	}
	if err != nil {
		return command.AgentMode{}, err
	}
	return command.AgentMode{Set: m.Set, Mode: m.Mode, From: m.From, Unconfined: m.Unconfined}, nil
}

// maxFile is the largest file a command reads from a working directory. A
// channel may carry less, and says so when it can't send one.
const maxFile = 50 << 20

var _ command.Ops = chatCommands{}

func (c chatCommands) SetStream(ctx context.Context, by command.By, agent, channel string, level int) error {
	return c.streams.setStreamBy(ctx, by, agent, channel, level)
}

func (c chatCommands) View(ctx context.Context, by command.By, agent, action string) error {
	return c.streams.viewBy(ctx, by, agent, action)
}

// Log pauses or resumes the agent's log channel: the operator's on every
// channel, and anyone else's for an agent they reach whose log channel they own
// (ADR-0128 point 2).
func (c chatCommands) Log(_ context.Context, by command.By, agent, action string) error {
	if !by.Operator {
		p, _, ok := c.profiles(agent)
		if !ok || p.Node != "" || !access.Allowed(c.auth, subjectOf(by), access.Route, access.AgentResource(p.Name, p.Tags)) {
			return noAgent(nil, agent)
		}
		owner, known := c.owners.channel(p.LogChannel)
		if err := steers(by, owner, p.LogChannel != "" && known, fmt.Errorf("agent %q has no log channel of yours", agent)); err != nil {
			return err
		}
	}
	return c.logs.PauseLog(agent, action == "pause")
}

func (c chatCommands) Decide(_ context.Context, id, decision, reason string) error {
	ans, ok := gate.ParseAnswer(decision, reason)
	if !ok {
		return fmt.Errorf(`decision must be "allow", "always" or "deny", not %q`, decision)
	}
	return c.decider.Answer(id, ans)
}

// Choose answers a menu an agent waits on.
func (c chatCommands) Choose(ctx context.Context, id, choice string) error {
	ch, ok := prompt.ParseChoice(choice)
	if !ok {
		return fmt.Errorf(`choose an option by its number, "leave" or "stop", not %q`, choice)
	}
	return c.prompts.Answer(ctx, id, ch)
}

// Agents lists the agents the operator may see, with the same check the agent
// list over MCP makes for the operator.
func (c chatCommands) Agents(context.Context) ([]command.Agent, error) {
	var out []command.Agent
	for _, a := range c.agents.Agents() {
		if !access.Allowed(c.auth, access.Operator, access.List, access.AgentResource(a.Name, a.Tags)) {
			continue
		}
		ca := command.Agent{Name: a.Name, Tags: a.Tags, State: a.State}
		if c.mode == nil || c.profiles == nil {
			out = append(out, ca)
			continue
		}
		if p, _, ok := c.profiles(a.Name); ok && p.Node == "" {
			if m := c.mode(a.Name); m != core.ModeAsk {
				ca.Mode = string(m)
			}
		}
		out = append(out, ca)
	}
	return out, nil
}

func (c chatCommands) Bind(ctx context.Context, by command.By, b command.Binding) (command.Binding, error) {
	set, err := c.standing.bindBy(ctx, by, local.StandingJSON{Agent: b.Agent, Stream: b.Stream, To: b.To, Level: b.Level, Prefix: b.Prefix})
	return commandBinding(set), err
}

func (c chatCommands) Unbind(ctx context.Context, by command.By, b command.Binding) (command.Binding, error) {
	gone, err := c.standing.unbindBy(ctx, by, local.StandingJSON{Agent: b.Agent, Stream: b.Stream, To: b.To})
	return commandBinding(gone), err
}

func (c chatCommands) Bindings(ctx context.Context, by command.By, agent string) ([]command.Binding, error) {
	list, err := c.standing.bindingsBy(ctx, by, agent)
	if err != nil {
		return nil, err
	}
	out := make([]command.Binding, 0, len(list.Bindings))
	for _, b := range list.Bindings {
		out = append(out, commandBinding(b))
	}
	return out, nil
}

func commandBinding(b local.StandingJSON) command.Binding {
	return command.Binding{Agent: b.Agent, Stream: b.Stream, To: b.To, Level: b.Level, Prefix: b.Prefix, From: b.From}
}

// Spawn is the operator surface's spawn, on this node.
func (c chatCommands) Spawn(ctx context.Context, recipe, name, channel string, takeOver bool, seed string) (string, error) {
	// A chat command is the operator's: the agent is the node owner's (ADR-0078),
	// and answers on the channel it was asked for on (ADR-0079).
	return c.temps.Spawn(ctx, local.SpawnRequestJSON{Recipe: recipe, Name: name, Channel: channel, TakeOver: takeOver, Seed: seed})
}

// Kill is the operator surface's kill: on this node, or on the node of the mesh
// that holds the agent. The answer carries the harvest report where this node
// has it: a kill on another node reports only the harvest's id. With noCollect
// it is ended with nothing kept (ADR-0092).
func (c chatCommands) Kill(ctx context.Context, name string, noCollect bool) (command.Killed, error) {
	here := c.temps.dir == nil || c.temps.holds(name)
	k, err := c.temps.Kill(ctx, name, noCollect)
	if err != nil {
		return command.Killed{}, err
	}
	out := command.Killed{Harvest: k.Harvest.ID, WorkdirKept: k.WorkdirKept, NotCollected: k.NotCollected}
	if here && !k.NotCollected {
		out.Report = k.Harvest.Summary()
	}
	return out, nil
}

// File reads a file from an agent's working directory for the caller, who may
// have it if they may address the agent (ADR-0052 point 2). An agent out of
// reach, an agent of another node and a path that may not be read all get the
// one refusal, so neither who exists nor what is on disk shows (ADR-0012 point
// 4, ADR-0052 point 3).
func (c chatCommands) File(_ context.Context, by command.By, agent, path string) (command.File, error) {
	refused := fmt.Errorf("no file %q for agent %q that you may have", path, agent)
	p, _, ok := c.profiles(agent)
	if !ok || (!by.Operator && by.Person == "") || !access.Allowed(c.auth, subjectOf(by), access.Route, access.AgentResource(p.Name, p.Tags)) {
		return command.File{}, refused
	}
	f, err := workfile.Read(p.Workdir, path, keptDirs, maxFile)
	switch {
	case errors.Is(err, workfile.ErrTooLarge):
		return command.File{}, fmt.Errorf("%s in agent %q's working directory is larger than %d MB", path, agent, maxFile>>20)
	case err != nil:
		return command.File{}, refused
	}
	return command.File{Name: f.Name, Data: f.Data}, nil
}
