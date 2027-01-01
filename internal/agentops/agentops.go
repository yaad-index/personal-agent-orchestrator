// Package agentops is what a caller does with the agents of this node (#1142):
// list them, spawn and kill them, read a file from one's working directory,
// get a link to its browser, read and set its permission mode, and read its
// harvests. Named callers list their own agents and the node admin lists
// every agent. Other agent operations check access separately. Chat also
// verifies the permission channel before forwarding an answer.
package agentops

import (
	"context"
	"errors"
	"fmt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workfile"
)

// MaxFile is the largest file read from a working directory. A channel may
// carry less, and says so when it can't send one.
const MaxFile = 50 << 20

// Moder reads and sets an agent's permission mode (ADR-0094 point 6).
type Moder interface {
	AgentMode(ctx context.Context, name string) (apitypes.AgentModeJSON, error)
	SetAgentMode(ctx context.Context, name, mode string) (apitypes.AgentModeJSON, error)
}

// ViewLinker gives a fresh link to an agent's browser view (ADR-0101).
type ViewLinker interface {
	// Handle is the agent's handle on the per-agent servers, if it has one.
	Handle(agent string) (string, bool)
	// ViewLink asks for a link to the browser of the agent holding handle.
	ViewLink(ctx context.Context, handle string) (upstream.ViewLink, error)
}

// Service is the agent feature.
type Service struct {
	// Owners identifies the channels a person can launch on.
	Owners reach.Owners
	// Agents decides who reaches which agent.
	Reach reach.Agents
	// Temps starts and ends agents; Registry holds them.
	Temps    *temp.Manager
	Registry *registry.Registry
	// Store holds what ended agents left.
	Store *harvest.Store
	// Listed is a snapshot of every agent of this node: each entry's owner,
	// tags and state are of the one registration it names.
	Listed func() []registry.AgentView
	// Mode is an agent's permission mode in effect; nil shows none.
	Mode func(agent string) core.Mode
	// Modes reads and sets an agent's own mode; nil sets none.
	Modes Moder
	// Views gives links to an agent's browser view; nil gives none.
	Views ViewLinker
	// KeptDirs are the working-directory folders no file is read from.
	KeptDirs []string
}

// Agent is one agent as the chat list shows it.
type Agent struct {
	Name  string
	Tags  []string
	State string
	// Mode is the agent's permission mode where it is not the default ask.
	Mode string
}

// List is the agents c may see: their own for any named caller (ADR-0012 point 4).
// Whether an agent shows and what it shows come from one snapshot of its
// registration, so a name registered again meanwhile lends it nothing.
func (s Service) List(_ context.Context, c reach.Caller) []Agent {
	who := c.Subject()
	var out []Agent
	if s.Listed == nil {
		return nil
	}
	for _, a := range s.Listed() {
		p := a.Profile
		if c.Person != "" && c.Person != p.User {
			continue
		}
		if !c.Operator && (!reach.Owns(who, p.User) || !access.Allowed(s.Reach.Auth, who, access.List, access.AgentResource(p.Name, p.Tags))) {
			continue
		}
		tags := access.VisibleTags(s.Reach.Auth, who, p.Tags)
		if tags == nil {
			tags = []string{}
		}
		la := Agent{Name: p.Name, Tags: tags, State: a.State.String()}
		if s.Mode != nil {
			// The mode is read by name: it is of the agent listed only while
			// that registration still holds the name once it has been read.
			m := s.Mode(p.Name)
			if !s.Reach.Still(p.Name, a.Instance) {
				continue
			}
			if m != core.ModeAsk {
				la.Mode = string(m)
			}
		}
		out = append(out, la)
	}
	return out
}

// Agents is the agents this node launched that c may see, as the API shows them.
func (s Service) Agents(c reach.Caller) []apitypes.AgentJSON {
	who := c.Subject()
	var out []apitypes.AgentJSON
	for _, st := range s.Temps.List() {
		if !reach.Owns(who, st.User) || (!c.Operator && !access.Allowed(s.Reach.Auth, who, access.List, access.AgentResource(st.Name, st.Tags))) {
			continue
		}
		out = append(out, apitypes.AgentJSON{
			Name: st.Name, Profile: st.Profile, Channel: st.Channel, State: st.State.String(),
			Flag: string(st.Flag), Created: st.Created, LastActivity: st.LastActivity, Stale: st.Stale,
		})
	}
	return out
}

// LaunchChannels is the channels c may launch an agent onto, by name: for a
// person the channels they own, the same check Spawn makes; none for a caller
// who is no person.
func (s Service) LaunchChannels(c reach.Caller) []string {
	out := []string{}
	if c.Person == "" {
		return out
	}
	if s.Owners.Node == c.Person {
		out = append(out, "local")
	}
	for _, ch := range s.Owners.Channels {
		if owner, ok := s.Owners.Channel(ch.Name); ok && owner == c.Person {
			out = append(out, ch.Name)
		}
	}
	return out
}

// Spawn starts an agent for c and returns its name; on ErrNotReady it still
// returns the name. People need their own channel and a visible profile,
// without seed, takeover or user. A named chat operator launches as
// themselves. The node admin can supply a user.
func (s Service) Spawn(ctx context.Context, c reach.Caller, sr apitypes.SpawnRequestJSON) (string, error) {
	if !c.Operator {
		owner, ok := s.Owners.Channel(sr.Channel)
		if !ok || owner != c.Person || sr.Seed != "" || sr.TakeOver || sr.User != "" || !access.Allowed(s.Reach.Auth, c.Subject(), access.ListLaunchProfiles, access.AgentResource(sr.Profile, nil)) {
			return "", apitypes.ErrNotFound
		}
	} else if !c.Node && c.Person != "" {
		sr.User = c.Person
	}
	p, err := s.Temps.Spawn(ctx, temp.SpawnRequest{Profile: sr.Profile, Name: sr.Name, Channel: sr.Channel, Tags: sr.Tags, User: sr.User, TakeOver: sr.TakeOver, Seed: sr.Seed, Mode: core.Mode(sr.Mode), Checkout: sr.Checkout, Requester: c.Subject()})
	return p.Name, Translate(err)
}

// Kill ends an agent c reaches, harvesting it first unless noCollect.
func (s Service) Kill(ctx context.Context, c reach.Caller, name string, noCollect bool) (apitypes.KillJSON, error) {
	who := c.Subject()
	if who.Kind == access.KindPerson {
		p, _, ok := s.Registry.Lookup(name)
		if !ok || !reach.Owns(who, p.User) {
			// The same answer as for an agent that does not exist.
			return apitypes.KillJSON{}, apitypes.Wrap(apitypes.ErrNotFound, fmt.Errorf("no agent %q", name))
		}
	}
	res, err := s.Temps.Kill(ctx, temp.KillRequest{Name: name, Requester: who, NoCollect: noCollect})
	if err != nil {
		return apitypes.KillJSON{}, Translate(err)
	}
	return apitypes.KillJSON{Harvest: res.Harvest, WorkdirKept: res.WorkdirKept, NotCollected: res.NotCollected}, nil
}

// Collect harvests a stopped agent without removing
// it (ADR-0121 point 3 and ADR-0160).
func (s Service) Collect(ctx context.Context, c reach.Caller, name string) (harvest.Manifest, error) {
	m, err := s.Temps.Collect(ctx, name, c.Subject())
	if err != nil {
		return harvest.Manifest{}, Translate(err)
	}
	return m, nil
}

// Left lists the agents a restart left behind on this node: the admin's alone.
func (s Service) Left(ctx context.Context, c reach.Caller) ([]apitypes.LeftJSON, error) {
	if !c.Operator {
		return nil, apitypes.ErrForbidden
	}
	left, err := s.Temps.Left(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]apitypes.LeftJSON, 0, len(left))
	for _, l := range left {
		out = append(out, apitypes.LeftJSON{Name: l.Name, Running: l.Running, Reason: l.Reason})
	}
	return out, nil
}

// Named chat callers read their personal archive even with an admin flag.
func harvestSubject(c reach.Caller) access.Subject {
	if c.Person != "" {
		return access.Person(c.Person)
	}
	return c.Subject()
}

// Harvests lists the harvests c may read, newest first.
func (s Service) Harvests(_ context.Context, c reach.Caller) ([]harvest.Manifest, error) {
	ms, err := s.Store.List(harvestSubject(c))
	return ms, Translate(err)
}

// Lineage lists the harvests c may read of the agents started from profile,
// newest first.
func (s Service) Lineage(_ context.Context, c reach.Caller, profile string) ([]harvest.Manifest, error) {
	ms, err := s.Store.Lineage(harvestSubject(c), profile)
	return ms, Translate(err)
}

// Harvest is the harvest id, if c may read it.
func (s Service) Harvest(_ context.Context, c reach.Caller, id string) (harvest.Manifest, error) {
	m, err := s.Store.Get(harvestSubject(c), id)
	return m, Translate(err)
}

// HarvestFile reads the file at path in the harvest id, if c may read it.
func (s Service) HarvestFile(_ context.Context, c reach.Caller, id, path string) ([]byte, error) {
	b, err := s.Store.Read(harvestSubject(c), id, path)
	return b, Translate(err)
}

// DeleteHarvest deletes the harvest id, if c may.
func (s Service) DeleteHarvest(_ context.Context, c reach.Caller, id string) error {
	return Translate(s.Store.Delete(c.Subject(), id))
}

// File reads a file from the working directory of an agent c may address
// (ADR-0052 point 2): a person's own agent only. An agent out of reach and a
// path that may not be read get the one refusal, so neither who exists nor
// what is on disk shows (ADR-0012 point 4, ADR-0052 point 3).
//
// The working directory is found by the agent's name, so what was read, or its
// size, is given only if the agent decided for still holds the name once it is
// read: the file of another agent registered under the name since, at the same
// path, is never handed over.
func (s Service) File(_ context.Context, c reach.Caller, agent, path string) (workfile.File, error) {
	refused := fmt.Errorf("no file %q for agent %q that you may have", path, agent)
	p, instance, ok := s.Reach.Registration(c.Subject(), access.Route, agent)
	if !ok {
		return workfile.File{}, refused
	}
	f, err := workfile.Read(p.Workdir, path, s.KeptDirs, MaxFile)
	if !s.Reach.Still(agent, instance) {
		return workfile.File{}, refused
	}
	switch {
	case errors.Is(err, workfile.ErrTooLarge):
		return workfile.File{}, fmt.Errorf("%s in agent %q's working directory is larger than %d MB", path, agent, MaxFile>>20)
	case err != nil:
		return workfile.File{}, refused
	}
	return f, nil
}

// BrowserLink is a fresh link to the browser view of an agent c may address:
// a person's own agent only. Where there is none to give, the refusal does not
// say whether the agent exists; a server that failed says so.
//
// The handle is read by the agent's name, so it is passed on only if the agent
// decided for still holds the name once it is read: a link is never issued for
// the handle of another agent registered under the name since.
func (s Service) BrowserLink(ctx context.Context, c reach.Caller, agent string) (upstream.ViewLink, error) {
	refused := fmt.Errorf("no browser of agent %q to show you: it has not used one, or you may not address it", agent)
	_, instance, ok := s.Reach.Registration(c.Subject(), access.Route, agent)
	if !ok || s.Views == nil {
		return upstream.ViewLink{}, refused
	}
	h, ok := s.Views.Handle(agent)
	if !ok || !s.Reach.Still(agent, instance) {
		return upstream.ViewLink{}, refused
	}
	l, err := s.Views.ViewLink(ctx, h)
	switch {
	case errors.Is(err, upstream.ErrNoView):
		return upstream.ViewLink{}, refused
	case err != nil:
		return upstream.ViewLink{}, err
	}
	return l, nil
}

// errNoModes is a node that sets no modes.
var errNoModes = errors.New("this node does not set modes")

// AgentMode reads an agent's permission mode. The admin or an eligible owner may read it.
func (s Service) AgentMode(ctx context.Context, c reach.Caller, agent string) (apitypes.AgentModeJSON, error) {
	if !c.Operator && s.Reach.Agent(c.Subject(), access.Lifecycle, agent) != nil {
		return apitypes.AgentModeJSON{}, apitypes.ErrForbidden
	}
	if s.Modes == nil {
		return apitypes.AgentModeJSON{}, errNoModes
	}
	return s.Modes.AgentMode(ctx, agent)
}

// SetAgentMode sets an agent's permission mode: for the admin or an eligible owner.
func (s Service) SetAgentMode(ctx context.Context, c reach.Caller, agent, mode string) (apitypes.AgentModeJSON, error) {
	if !c.Operator && s.Reach.Agent(c.Subject(), access.Lifecycle, agent) != nil {
		return apitypes.AgentModeJSON{}, apitypes.ErrForbidden
	}
	if s.Modes == nil {
		return apitypes.AgentModeJSON{}, errNoModes
	}
	return s.Modes.SetAgentMode(ctx, agent, mode)
}

// Translate carries a domain error of starting, ending and harvesting agents
// under the sentinel an API maps to a status, keeping its own words.
func Translate(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, temp.ErrNotFound), errors.Is(err, temp.ErrNoProfile), errors.Is(err, harvest.ErrNotFound):
		return apitypes.Wrap(apitypes.ErrNotFound, err)
	case errors.Is(err, temp.ErrBadRequest), errors.Is(err, workdir.ErrBadSource):
		return apitypes.Wrap(apitypes.ErrBadRequest, err)
	case errors.Is(err, registry.ErrDuplicate), errors.Is(err, workdir.ErrExists), errors.Is(err, temp.ErrSessionLives):
		return apitypes.Wrap(apitypes.ErrConflict, err)
	case errors.Is(err, temp.ErrDenied):
		return apitypes.Wrap(apitypes.ErrForbidden, err)
	}
	if _, notReady := control.AsReadinessError(err); notReady {
		return apitypes.Wrap(apitypes.ErrNotReady, err)
	}
	return err
}
