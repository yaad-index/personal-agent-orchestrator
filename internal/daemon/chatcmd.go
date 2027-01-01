package daemon

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agenthandle"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agentops"
	"github.com/yaad-index/personal-agent-orchestrator/internal/answers"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/binds"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/streams"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// chatCommands is what pao's chat commands run (ADR-0026 point 2): the same
// feature code the admin API calls, for whoever sends the command. It only
// translates between the commands and the features: each feature decides what
// the caller reaches (#1142), so a command can do nothing from chat that the
// caller could not do at any other surface.
type chatCommands struct {
	life           *lifecycleAPI
	channels       *channelConfigAPI
	tagNames       func() []string
	launchProfiles func() ([]mcpsrv.LaunchProfileInfo, error)

	streams  streams.Service
	standing binds.Service
	agents   agentops.Service
	answers  answers.Service
}

var _ command.Ops = chatCommands{}

// browserViews asks the server marked view for a link, by the agent's handle.
// An agent with no handle has used no per-agent server, so it has no browser:
// asking makes no handle for it.
type browserViews struct {
	handles   *agenthandle.Ledger
	upstreams *upstream.Catalog
}

func (b browserViews) Handle(agent string) (string, bool) { return b.handles.Kept(agent) }

func (b browserViews) ViewLink(ctx context.Context, handle string) (upstream.ViewLink, error) {
	return b.upstreams.ViewLink(ctx, handle)
}

func (c chatCommands) SetStream(ctx context.Context, by command.By, agent, channel string, level int) error {
	return c.streams.SetStream(ctx, by, agent, channel, level)
}

func (c chatCommands) View(ctx context.Context, by command.By, agent, action string) error {
	return c.streams.View(ctx, by, agent, action, 0, 0)
}

func (c chatCommands) Decide(ctx context.Context, by command.By, id, decision, reason string) error {
	return c.answers.Decide(ctx, by, id, decision, reason)
}

// Choose answers a menu an agent waits on.
func (c chatCommands) Choose(ctx context.Context, by command.By, id, choice string) error {
	return c.answers.Choose(ctx, by, id, choice)
}

// Agents lists the agents the caller may see.
func (c chatCommands) Agents(ctx context.Context, by command.By) ([]command.Agent, error) {
	var out []command.Agent
	for _, a := range c.agents.List(ctx, by) {
		out = append(out, command.Agent{Name: a.Name, Tags: a.Tags, State: a.State, Mode: a.Mode})
	}
	return out, nil
}

func (c chatCommands) Bind(ctx context.Context, by command.By, b command.Binding) (command.Binding, error) {
	set, err := c.standing.Bind(ctx, by, apitypes.StandingJSON{Agent: b.Agent, Stream: b.Stream, To: b.To, Level: b.Level, Prefix: b.Prefix})
	return commandBinding(set), err
}

func (c chatCommands) Unbind(ctx context.Context, by command.By, b command.Binding) (command.Binding, error) {
	gone, err := c.standing.Unbind(ctx, by, apitypes.StandingJSON{Agent: b.Agent, Stream: b.Stream, To: b.To})
	return commandBinding(gone), err
}

func (c chatCommands) Bindings(ctx context.Context, by command.By, agent string) ([]command.Binding, error) {
	list, err := c.standing.Bindings(ctx, by, agent)
	if err != nil {
		return nil, err
	}
	out := make([]command.Binding, 0, len(list.Bindings))
	for _, b := range list.Bindings {
		out = append(out, commandBinding(b))
	}
	return out, nil
}

func commandBinding(b apitypes.StandingJSON) command.Binding {
	return command.Binding{Agent: b.Agent, Stream: b.Stream, To: b.To, Level: b.Level, Prefix: b.Prefix, From: b.From}
}

// Spawn requests an agent on this node for the caller.
func (c chatCommands) Spawn(ctx context.Context, by command.By, profile, name, channel string, takeOver bool, seed string, tags ...string) (string, error) {
	return c.agents.Spawn(ctx, by, apitypes.SpawnRequestJSON{Profile: profile, Name: name, Channel: channel, TakeOver: takeOver, Seed: seed, Tags: tags})
}

func (c chatCommands) Kill(ctx context.Context, by command.By, name string, noCollect bool) (command.Killed, error) {
	k, err := c.agents.Kill(ctx, by, name, noCollect)
	if err != nil {
		return command.Killed{}, err
	}
	out := command.Killed{Harvest: k.Harvest.ID, WorkdirKept: k.WorkdirKept, NotCollected: k.NotCollected}
	if !k.NotCollected {
		out.Report = k.Harvest.Summary()
	}
	return out, nil
}

// File reads a file from an agent's working directory for the caller.
func (c chatCommands) File(ctx context.Context, by command.By, agent, path string) (command.File, error) {
	f, err := c.agents.File(ctx, by, agent, path)
	if err != nil {
		return command.File{}, err
	}
	return command.File{Name: f.Name, Data: f.Data}, nil
}

// BrowserLink is a fresh link to the browser view of an agent for the caller.
func (c chatCommands) BrowserLink(ctx context.Context, by command.By, agent string) (command.BrowserLink, error) {
	l, err := c.agents.BrowserLink(ctx, by, agent)
	if err != nil {
		return command.BrowserLink{}, err
	}
	return command.BrowserLink{URL: l.URL, Expires: l.Expires}, nil
}

// Mode reads, and with mode not empty sets, an agent's permission mode.
func (c chatCommands) Mode(ctx context.Context, by command.By, agent, mode string) (command.AgentMode, error) {
	var (
		m   apitypes.AgentModeJSON
		err error
	)
	if mode == "" {
		m, err = c.agents.AgentMode(ctx, by, agent)
	} else {
		m, err = c.agents.SetAgentMode(ctx, by, agent, mode)
	}
	if err != nil {
		return command.AgentMode{}, err
	}
	return command.AgentMode{Set: m.Set, Mode: m.Mode, From: m.From, Unconfined: m.Unconfined}, nil
}

func (c chatCommands) Control(ctx context.Context, by command.By, action, name, path string) (command.Result, error) {
	who := by.Subject()
	switch action {
	case "start":
		return command.Result{Reply: "started " + name}, c.life.Start(ctx, who, name)
	case "stop":
		return command.Result{Reply: "stopped " + name}, c.life.Stop(ctx, who, name)
	case "restart":
		return command.Result{Reply: "restarted " + name}, c.life.Restart(ctx, who, name)
	case "collect":
		m, err := c.agents.Collect(ctx, by, name)
		if err != nil {
			return command.Result{}, err
		}
		return command.Result{Reply: m.Summary()}, nil
	case "harvest":
		if path == "" {
			m, err := c.agents.Harvest(ctx, by, name)
			if err != nil {
				return command.Result{}, err
			}
			return command.Result{Reply: m.Summary()}, nil
		}
		data, err := c.agents.HarvestFile(ctx, by, name, path)
		if err != nil {
			return command.Result{}, err
		}
		return command.Result{Reply: path, File: &command.File{Name: filepath.Base(path), Data: data}}, nil
	default:
		return command.Result{}, apitypes.ErrNotFound
	}
}

func (c chatCommands) PersonalProfiles(by command.By) string {
	if by.Person == "" || c.launchProfiles == nil || c.tagNames == nil {
		return "profiles unavailable"
	}
	ps, err := c.launchProfiles()
	if err != nil {
		return "profiles unavailable"
	}
	var names []string
	for _, p := range ps {
		if by.Operator || access.Allowed(c.agents.Reach.Auth, by.Subject(), access.ListLaunchProfiles, access.AgentResource(p.Name, nil)) {
			names = append(names, p.Name)
		}
	}
	tags := access.VisibleTags(c.agents.Reach.Auth, by.Subject(), c.tagNames())
	slices.Sort(tags)
	slices.Sort(names)
	return "profiles: " + strings.Join(names, ", ") + "\ntags: " + strings.Join(tags, ", ")
}

func (c chatCommands) PersonalChannels(ctx context.Context, by command.By, args []string) string {
	const unavailable = "channel unavailable"
	a := c.channels
	if a == nil {
		return "channel management is off on this node"
	}
	if by.Person == "" {
		return unavailable
	}
	o, m, err := a.managed()
	if err != nil {
		return unavailable
	}
	var lines []string
	var id int
	for _, ch := range m.Channels {
		if ch.AddedBy != by.Person || ch.Owner != by.Person {
			continue
		}
		lines = append(lines, ch.Name+" "+ch.Provider+" "+ch.Target)
		if len(args) > 1 && args[1] == ch.Name {
			id = ch.ID
		}
	}
	if len(args) == 0 {
		return "channels:\n" + strings.Join(lines, "\n")
	}
	if len(args) == 2 && args[0] == "remove" {
		if id == 0 {
			return unavailable
		}
		err = a.change(func(_ config.Orchestrator, current *config.Managed) error {
			for i, ch := range current.Channels {
				if ch.Name == args[1] && ch.ID == id && ch.AddedBy == by.Person && ch.Owner == by.Person {
					current.Channels = slices.Delete(current.Channels, i, i+1)
					return nil
				}
			}
			return apitypes.ErrNotFound
		})
		if err != nil {
			return unavailable
		}
		return "channel removed; restart required"
	}
	if len(args) != 4 || (args[0] != "add" && args[0] != "set") {
		return "use channels add|set <name> <provider> <target> or channels remove <name>"
	}
	in := apitypes.ChannelConfigJSON{ID: id, AddedBy: by.Person, Owner: by.Person, UpdateOnly: args[0] == "set", Name: args[1], Provider: args[2], Target: args[3]}
	if personalClaimAllowed(o, &m, in) != nil {
		return unavailable
	}
	if strings.Contains(in.Target, "/") {
		return "use private or a group ID without a topic"
	}
	if _, ok := a.providers[in.Provider]; !ok {
		return "provider is not running"
	}
	senders, err := a.senders(in.Provider, by.Person)
	if err != nil {
		return unavailable
	}
	if len(senders) == 0 {
		return "register on this provider before claiming a channel"
	}
	if in.Target != config.TargetPrivate {
		in.Groups = []apitypes.GroupConfigJSON{{ID: in.Target, Name: in.Name, Members: config.MembersOperators}}
	}
	token, err := a.IssueClaim(ctx, in)
	if err != nil {
		return unavailable
	}
	return "post in the target conversation: /claim " + token.Token
}
