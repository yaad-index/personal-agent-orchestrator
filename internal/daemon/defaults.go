package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"sort"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/defaultagent"
)

// defaultsFile is the stored document of the channels' default agents, in the
// state directory.
const defaultsFile = "channel-defaults.json"

// defaultsAPI is the operator's control of the channels' default agents
// (local.DefaultsAPI). A default can be set only on a configured channel that
// receives chat, or on an admitted group or named topic as group:<name>, and only
// to an agent the node can route to by name. The default is the channel's agent,
// so it must belong to the channel's owner (ADR-0058 point 9); the store moves
// an agent off any channel it was the default of, so it has one (point 8).
type defaultsAPI struct {
	store    *defaultagent.Store
	channels map[string]bool
	// owners holds each place a default can be set to the owner of its channel,
	// and chanOf to the channel's name.
	owners, chanOf map[string]string
	resolve        func(core.Target) ([]core.Profile, error)
	// logs returns the agents' log channels, by channel name; nil for none.
	logs func() map[string]string
	// by is who sets a default here: the operator surface's caller, the node's
	// owner. Only a channel's owner sets its default, the operator included
	// (ADR-0128 point 3), and only to an agent they reach (point 2).
	by   command.By
	auth access.Authorizer
}

func newDefaultsAPI(store *defaultagent.Store, chs []config.Channel, resolve func(core.Target) ([]core.Profile, error)) defaultsAPI {
	a := defaultsAPI{store: store, channels: map[string]bool{}, owners: map[string]string{}, chanOf: map[string]string{}, resolve: resolve}
	for _, c := range chs {
		keys := []string{c.Name}
		// An admitted group and a named topic may have a default of their own,
		// under their destination name (ADR-0038 point 5).
		for _, g := range c.Groups {
			for _, n := range g.Names() {
				keys = append(keys, comm.DefaultKey(n))
			}
		}
		for _, k := range keys {
			a.channels[k], a.owners[k], a.chanOf[k] = true, c.Owner, c.Name
		}
	}
	for ch, agent := range store.Document().Defaults {
		switch {
		case !a.channels[ch]:
			slog.Warn("a stored default agent names a channel that is not configured; it is kept and has no effect", "channel", ch, "agent", agent)
		case !a.has(agent):
			// cleared as the node starts (releaseGone)
		case a.notOwners(ch, agent) != nil:
			slog.Warn("a stored default agent does not belong to its channel's owner; it is kept and has no effect", "channel", ch, "agent", agent, "reason", a.notOwners(ch, agent))
		}
	}
	return a
}

// logChannel says why the channel at key has no agent if it is an agent's log
// channel, or nil.
func (a defaultsAPI) logChannel(key string) error {
	if a.logs != nil {
		if of, ok := a.logs()[a.chanOf[key]]; ok {
			return translated{local.ErrBadRequest, fmt.Errorf("channel %q is agent %q's log channel, which takes no input, so it has no agent", a.chanOf[key], of)}
		}
	}
	return nil
}

// notOwners says why agent may not be the agent of the channel at key, or nil
// if it may: it must belong to the channel's owner.
func (a defaultsAPI) notOwners(key, agent string) error {
	if err := a.logChannel(key); err != nil {
		return err
	}
	ps, err := a.resolve(core.Target{Kind: core.ByName, Value: agent})
	if err != nil || len(ps) != 1 || ps[0].Name != agent {
		return translated{local.ErrNotFound, fmt.Errorf("no agent %q", agent)}
	}
	switch user := ps[0].User; {
	case user == "":
		return translated{local.ErrBadRequest, fmt.Errorf("agent %q belongs to no user: name one with user in its profile", agent)}
	case user != a.owners[key]:
		return translated{local.ErrBadRequest, fmt.Errorf("channel %q is %s's and agent %q is %s's: a channel's agent belongs to its owner", a.chanOf[key], a.owners[key], agent, user)}
	}
	return nil
}

// Get is the channel's default agent as the layer routes by it: one that does
// not belong to the channel's owner has no effect.
func (a defaultsAPI) Get(key string) (string, bool) {
	agent, ok := a.store.Get(key)
	if !ok || a.notOwners(key, agent) != nil {
		return "", false
	}
	return agent, true
}

func (a defaultsAPI) Defaults(context.Context) (local.DefaultsJSON, error) {
	d := a.store.Document()
	out := local.DefaultsJSON{Version: d.Version, Defaults: make([]local.DefaultJSON, 0, len(d.Defaults))}
	for ch, agent := range d.Defaults {
		out.Defaults = append(out.Defaults, local.DefaultJSON{Channel: ch, Agent: agent, Mirror: d.Mirrors[ch] == agent})
	}
	sort.Slice(out.Defaults, func(i, j int) bool { return out.Defaults[i].Channel < out.Defaults[j].Channel })
	return out, nil
}

func (a defaultsAPI) SetDefault(ctx context.Context, channel, agent string) (local.DefaultChangeJSON, error) {
	return a.Assign(ctx, channel, agent, false)
}

// Mirror resolves a paired assignment by name on every turn, including
// after a restart or a temporary takeover.
func (a defaultsAPI) Mirror(agent string) (string, bool) {
	key, ok := a.store.Mirror(agent)
	if !ok || !a.channels[key] || a.notOwners(key, agent) != nil {
		return "", false
	}
	return a.chanOf[key], true
}

func (a defaultsAPI) Assign(_ context.Context, channel, agent string, mirror bool) (local.DefaultChangeJSON, error) {
	if err := a.chatChannel(channel); err != nil {
		return local.DefaultChangeJSON{}, err
	}
	if err := a.steers(channel); err != nil {
		return local.DefaultChangeJSON{}, err
	}
	ps, err := a.resolve(core.Target{Kind: core.ByName, Value: agent})
	if err != nil || len(ps) != 1 || !access.Allowed(a.auth, subjectOf(a.by), access.Route, access.AgentResource(ps[0].Name, ps[0].Tags)) {
		return local.DefaultChangeJSON{}, translated{local.ErrNotFound, fmt.Errorf("no agent %q", agent)}
	}
	if err := a.notOwners(channel, agent); err != nil {
		return local.DefaultChangeJSON{}, err
	}
	if mirror && !access.Allowed(a.auth, subjectOf(a.by), access.Watch, access.AgentResource(agent, ps[0].Tags)) {
		return local.DefaultChangeJSON{}, translated{local.ErrNotFound, fmt.Errorf("no agent %q", agent)}
	}
	c, err := a.store.Assign(channel, agent, mirror)
	if err != nil {
		return local.DefaultChangeJSON{}, err
	}
	return local.DefaultChangeJSON{Channel: channel, Agent: agent, Previous: c.Previous, Left: c.Left}, nil
}

func (a defaultsAPI) ClearDefault(_ context.Context, channel string) (local.DefaultChangeJSON, error) {
	if err := a.chatChannel(channel); err != nil {
		return local.DefaultChangeJSON{}, err
	}
	if err := a.steers(channel); err != nil {
		return local.DefaultChangeJSON{}, err
	}
	c, err := a.store.Clear(channel)
	if err != nil {
		return local.DefaultChangeJSON{}, err
	}
	return local.DefaultChangeJSON{Channel: channel, Previous: c.Previous}, nil
}

// steers checks that the caller owns the channel the default at key is set on;
// one they do not own is answered as one that does not exist.
func (a defaultsAPI) steers(key string) error {
	return steers(a.by, a.owners[key], a.channels[key], noChatChannel(key))
}

func (a defaultsAPI) chatChannel(channel string) error {
	if !a.channels[channel] {
		return noChatChannel(channel)
	}
	return nil
}

func noChatChannel(channel string) error {
	return translated{local.ErrNotFound, fmt.Errorf("no chat channel or group %q: a default agent is set on a configured channel, or on an admitted group or named topic as group:<name>", channel)}
}

// MayAnswer reports whether an agent of user the operator launches onto channel
// answers there (ADR-0079): a channel that takes chat does, if the agent may be
// its agent. The local channel has no default agent: an agent is addressed
// there by name.
func (a defaultsAPI) MayAnswer(channel, user string, takeOver bool) (bool, error) {
	if !a.channels[channel] {
		return false, nil
	}
	if err := a.logChannel(channel); err != nil {
		return false, err
	}
	if owner := a.owners[channel]; user != owner {
		return false, fmt.Errorf("channel %q is %s's, so the agent launched onto it answers there only if it is %s's too, and this one would be %s's: launch it as %s's, or onto a channel of %s's", channel, owner, owner, user, owner, user)
	}
	if err := a.taken(channel, takeOver); err != nil {
		return false, err
	}
	return true, nil
}

// taken refuses a launch onto a channel that has an agent, unless it takes the
// channel over.
func (a defaultsAPI) taken(channel string, takeOver bool) error {
	if cur, ok := a.Get(channel); ok && !takeOver {
		return fmt.Errorf("channel %q already has agent %q: launch with take over (pao spawn --take-over, /pao spawn <profile> [name] --take-over in chat, or Take over in the form) to have the new agent answer there until it ends, when %q gets the channel back", channel, cur, cur)
	}
	return nil
}

// Answer makes agent the channel's agent while it lives. A channel with an
// agent is taken only with takeOver, and its agent is kept to put back at
// Release.
func (a defaultsAPI) Answer(channel, agent string, takeOver bool) (string, error) {
	if err := a.taken(channel, takeOver); err != nil {
		return "", err
	}
	_, has := a.Get(channel)
	c, err := a.store.Take(channel, agent, has)
	if err != nil {
		return "", err
	}
	if c.Previous != "" && c.Previous != agent {
		slog.Info("a launched agent took a channel from its agent until it ends", "channel", channel, "agent", agent, "from", c.Previous)
	}
	return c.Previous, nil
}

// Release ends agent's hold of the channel and puts back the agent it took it
// from. A failure is logged: the agent is gone either way, and a default that
// names a gone agent routes to no one until the operator sets one.
func (a defaultsAPI) Release(channel, agent string) {
	back, err := a.store.Release(channel, agent)
	switch {
	case err != nil:
		slog.Warn("a launched agent ended, but its channel could not be given back", "channel", channel, "agent", agent, "error", err)
	case back != "":
		slog.Info("a launched agent ended and its channel went back to its agent", "channel", channel, "agent", agent, "to", back)
	}
}

// releaseGone gives back each channel a launched agent took and that agent is
// gone: a temporary agent does not outlive a restart, so its kill never ran.
// Then it clears every default left naming no agent of the node.
func (a defaultsAPI) releaseGone() {
	d := a.store.Document()
	for ch := range d.Displaced {
		agent, ok := d.Defaults[ch]
		if !ok || a.has(agent) {
			continue
		}
		a.Release(ch, agent)
	}
	// What is left naming no agent of the node is cleared too: a default with
	// no record of the launch that set it, or one whose agent's file is gone.
	// It routes to no one, and kept it would pass the channel to any agent
	// later given that name (ADR-0079 point 3).
	for ch, agent := range a.store.Document().Defaults {
		if a.has(agent) {
			continue
		}
		if _, err := a.store.Clear(ch); err != nil {
			slog.Warn("a default naming no agent of the node could not be cleared", "channel", ch, "agent", agent, "error", err)
			continue
		}
		slog.Info("a default naming no agent of the node was cleared", "channel", ch, "agent", agent)
	}
}

// has reports whether the node has an agent of that name.
func (a defaultsAPI) has(agent string) bool {
	ps, err := a.resolve(core.Target{Kind: core.ByName, Value: agent})
	return err == nil && len(ps) == 1 && ps[0].Name == agent
}

// clearChannelDefaults removes the default agent of a channel and of each of its
// admitted groups and named topics, as the channel was, that is not of owner's
// user, its new owner (ADR-0128 point 3). userOf gives an agent's user. Only
// the former owner's are removed, so one the new owner set since, before a
// clearing tried again at a later start, is kept.
func clearChannelDefaults(store *defaultagent.Store, was config.Channel, owner string, userOf func(string) string) error {
	keys := []string{was.Name}
	for _, g := range was.Groups {
		for _, n := range g.Names() {
			keys = append(keys, comm.DefaultKey(n))
		}
	}
	for _, k := range keys {
		if agent, ok := store.Get(k); !ok || userOf(agent) == owner {
			continue
		}
		if _, err := store.Clear(k); err != nil {
			return fmt.Errorf("clear the default agent of %s: %w", k, err)
		}
	}
	return nil
}
