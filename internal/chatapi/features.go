package chatapi

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agentops"
	"github.com/yaad-index/personal-agent-orchestrator/internal/answers"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/binds"
	"github.com/yaad-index/personal-agent-orchestrator/internal/catalog"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chanconf"
	"github.com/yaad-index/personal-agent-orchestrator/internal/streams"
)

// Features is what the chat commands run: the same feature code the admin API
// calls, for whoever sends the command (ADR-0026 point 2). It only translates
// between the commands and the features: each feature decides what the caller
// reaches (#1142, #1143), so a command can do nothing from chat that the
// caller could not do at any other surface.
type Features struct {
	StreamFeature  streams.Service
	BindFeature    binds.Service
	AgentFeature   agentops.Service
	AnswerFeature  answers.Service
	CatalogFeature catalog.Service
	ChannelFeature chanconf.Service
	// LifeFeature starts, stops and restarts an agent for a caller who
	// controls it; nil where the node offers none.
	LifeFeature Lifecycle
}

// Lifecycle is an authorized caller's start, stop and restart of an agent:
// the admin API's, deciding what the caller controls (ADR-0160).
type Lifecycle interface {
	Start(ctx context.Context, who access.Subject, name string) error
	Stop(ctx context.Context, who access.Subject, name string) error
	Restart(ctx context.Context, who access.Subject, name string) error
}

var _ Ops = Features{}

func (c Features) SetStream(ctx context.Context, by By, agent, channel string, level int) error {
	return c.StreamFeature.SetStream(ctx, by, agent, channel, level)
}

func (c Features) View(ctx context.Context, by By, agent, action string) error {
	return c.StreamFeature.View(ctx, by, agent, action, 0, 0)
}

func (c Features) Decide(ctx context.Context, by By, id, decision, reason string) error {
	return c.AnswerFeature.Decide(ctx, by, id, decision, reason)
}

// Choose answers a menu an agent waits on.
func (c Features) Choose(ctx context.Context, by By, id, choice string) error {
	return c.AnswerFeature.Choose(ctx, by, id, choice)
}

// Agents lists the agents the caller may see.
func (c Features) Agents(ctx context.Context, by By) ([]Agent, error) {
	var out []Agent
	for _, a := range c.AgentFeature.List(ctx, by) {
		out = append(out, Agent{Name: a.Name, Tags: a.Tags, State: a.State, Mode: a.Mode})
	}
	return out, nil
}

func (c Features) Bind(ctx context.Context, by By, b Binding) (Binding, error) {
	set, err := c.BindFeature.Bind(ctx, by, apitypes.StandingJSON{Agent: b.Agent, Stream: b.Stream, To: b.To, Level: b.Level, Prefix: b.Prefix})
	return commandBinding(set), err
}

func (c Features) Unbind(ctx context.Context, by By, b Binding) (Binding, error) {
	gone, err := c.BindFeature.Unbind(ctx, by, apitypes.StandingJSON{Agent: b.Agent, Stream: b.Stream, To: b.To})
	return commandBinding(gone), err
}

func (c Features) Bindings(ctx context.Context, by By, agent string) ([]Binding, error) {
	list, err := c.BindFeature.Bindings(ctx, by, agent)
	if err != nil {
		return nil, err
	}
	out := make([]Binding, 0, len(list.Bindings))
	for _, b := range list.Bindings {
		out = append(out, commandBinding(b))
	}
	return out, nil
}

func commandBinding(b apitypes.StandingJSON) Binding {
	return Binding{Agent: b.Agent, Stream: b.Stream, To: b.To, Level: b.Level, Prefix: b.Prefix, From: b.From}
}

// Spawn requests an agent on this node for the caller.
func (c Features) Spawn(ctx context.Context, by By, profile, name, channel string, takeOver bool, seed string, tags ...string) (string, error) {
	return c.AgentFeature.Spawn(ctx, by, apitypes.SpawnRequestJSON{Profile: profile, Name: name, Channel: channel, TakeOver: takeOver, Seed: seed, Tags: tags})
}

func (c Features) Kill(ctx context.Context, by By, name string, noCollect bool) (Killed, error) {
	k, err := c.AgentFeature.Kill(ctx, by, name, noCollect)
	if err != nil {
		return Killed{}, err
	}
	out := Killed{Harvest: k.Harvest.ID, WorkdirKept: k.WorkdirKept, NotCollected: k.NotCollected}
	if !k.NotCollected {
		out.Report = k.Harvest.Summary()
	}
	return out, nil
}

// File reads a file from an agent's working directory for the caller.
func (c Features) File(ctx context.Context, by By, agent, path string) (File, error) {
	f, err := c.AgentFeature.File(ctx, by, agent, path)
	if err != nil {
		return File{}, err
	}
	return File{Name: f.Name, Data: f.Data}, nil
}

// BrowserLink is a fresh link to the browser view of an agent for the caller.
func (c Features) BrowserLink(ctx context.Context, by By, agent string) (BrowserLink, error) {
	l, err := c.AgentFeature.BrowserLink(ctx, by, agent)
	if err != nil {
		return BrowserLink{}, err
	}
	return BrowserLink{URL: l.URL, Expires: l.Expires}, nil
}

// Mode reads, and with mode not empty sets, an agent's permission mode.
func (c Features) Mode(ctx context.Context, by By, agent, mode string) (AgentMode, error) {
	var (
		m   apitypes.AgentModeJSON
		err error
	)
	if mode == "" {
		m, err = c.AgentFeature.AgentMode(ctx, by, agent)
	} else {
		m, err = c.AgentFeature.SetAgentMode(ctx, by, agent, mode)
	}
	if err != nil {
		return AgentMode{}, err
	}
	return AgentMode{Set: m.Set, Mode: m.Mode, From: m.From, Unconfined: m.Unconfined}, nil
}

// Tags lists the tags the caller holds.
func (c Features) Tags(ctx context.Context, by By) ([]Tag, error) {
	tags, err := c.CatalogFeature.HeldTags(ctx, by)
	if err != nil {
		return nil, unreadable("tags", err)
	}
	out := make([]Tag, 0, len(tags))
	for _, t := range tags {
		out = append(out, Tag{Name: t.Name, Registered: t.Registered, Carried: t.Carried})
	}
	return out, nil
}

// Profiles lists the profiles the caller may launch an agent from.
func (c Features) Profiles(ctx context.Context, by By) ([]Profile, error) {
	ps, err := c.CatalogFeature.LaunchProfiles(ctx, by)
	if err != nil {
		return nil, unreadable("profiles", err)
	}
	out := make([]Profile, 0, len(ps))
	for _, p := range ps {
		out = append(out, Profile{Name: p.Name, Description: p.Description, Backend: p.Backend, Model: p.Model})
	}
	return out, nil
}

// Channels lists the channels the caller manages.
func (c Features) Channels(ctx context.Context, by By) ([]Channel, error) {
	l, err := c.ChannelFeature.List(ctx, by)
	if err != nil {
		return nil, err
	}
	out := make([]Channel, 0, len(l.Channels))
	for _, ch := range l.Channels {
		out = append(out, Channel{Name: ch.Name, Provider: ch.Provider, Owner: ch.Owner, Target: ch.Target, Applied: ch.Applied})
	}
	return out, nil
}

// ClaimChannel gives a token that defines ch once its owner posts it.
func (c Features) ClaimChannel(ctx context.Context, by By, ch Channel) (Claim, error) {
	t, err := c.ChannelFeature.Claim(ctx, by, apitypes.ChannelConfigJSON{Name: ch.Name, Provider: ch.Provider, Owner: ch.Owner, Target: ch.Target})
	if err != nil {
		return Claim{}, err
	}
	return Claim{Token: t.Token, Expires: t.Expires}, nil
}

// RemoveChannel removes a channel the caller manages.
func (c Features) RemoveChannel(ctx context.Context, by By, name string) error {
	return c.ChannelFeature.Delete(ctx, by, name)
}

// unreadableError is a list that could not be read, as a chat is told it: in
// fixed words, while what it is (errors.Is) is still the error's.
type unreadableError struct {
	what string
	err  error
}

func (e unreadableError) Error() string {
	return "the " + e.what + " could not be read; the admin can read why in the node's log"
}
func (e unreadableError) Unwrap() error { return e.err }

// unreadable is err, met reading the list of what, in words a chat may be
// given. A refusal (the caller is not known, or may not list it) keeps its
// own words. Any other error, such as a directory that cannot be read, names
// files on the node by their absolute paths: it is logged on the node for the
// admin, and the chat is told only that the list could not be read.
func unreadable(what string, err error) error {
	if errors.Is(err, apitypes.ErrForbidden) || errors.Is(err, apitypes.ErrNotFound) {
		return err
	}
	slog.Warn("a list asked for in chat could not be read", "list", what, "error", err)
	return unreadableError{what, err}
}

// errNoLifecycle is a node that offers no start, stop or restart from chat.
// It is a refusal of pao's own, so chat answers it in its own words.
var errNoLifecycle = apitypes.Wrap(apitypes.ErrConflict, errors.New("agent control is not available on this node"))

// Control starts, stops, restarts or collects an agent for the caller, or
// reads one of their harvests. Each feature decides what the caller controls:
// a person their own agents while they hold a tag the agent carries, and
// their own harvests (ADR-0160).
func (c Features) Control(ctx context.Context, by By, action, name, path string) (Result, error) {
	life := func(do func(context.Context, access.Subject, string) error, done string) (Result, error) {
		if err := do(ctx, by.Subject(), name); err != nil {
			return Result{}, err
		}
		return Result{Reply: done + " " + name}, nil
	}
	if c.LifeFeature == nil && (action == "start" || action == "stop" || action == "restart") {
		return Result{}, errNoLifecycle
	}
	switch action {
	case "start":
		return life(c.LifeFeature.Start, "started")
	case "stop":
		return life(c.LifeFeature.Stop, "stopped")
	case "restart":
		return life(c.LifeFeature.Restart, "restarted")
	case "collect":
		m, err := c.AgentFeature.Collect(ctx, by, name)
		if err != nil {
			return Result{}, err
		}
		// The summary lists the agent's files, so it is the caller's alone.
		return Result{Reply: m.Summary(), Private: true}, nil
	case "harvest":
		if path == "" {
			m, err := c.AgentFeature.Harvest(ctx, by, name)
			if err != nil {
				return Result{}, err
			}
			return Result{Reply: m.Summary(), Private: true}, nil
		}
		data, err := c.AgentFeature.HarvestFile(ctx, by, name, path)
		if err != nil {
			return Result{}, err
		}
		return Result{Reply: path, File: &File{Name: filepath.Base(path), Data: data}}, nil
	}
	return Result{}, apitypes.ErrNotFound
}
