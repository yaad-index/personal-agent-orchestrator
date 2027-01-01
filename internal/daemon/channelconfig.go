package daemon

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// channelConfigAPI is the operator's view and change of the configuration's
// channels (adminapi.ChannelConfigAPI). It reads the configuration from disk each
// time, since that is what pao starts with next, and changes only the file pao
// manages (ADR-0055); pao.yaml is never written.
type channelConfigAPI struct {
	nb nodeBackends
	// path is the orchestrator config pao was started with.
	path string
	// running are the channels the node runs, as it started with them.
	running []config.Channel
	// startEnv looks a variable up in the environment pao was started with,
	// which a restart from the UI starts with again.
	startEnv func(string) (string, bool)
	adapters adapter.Table
	// mu keeps one change at a time: each reads the file, changes it and
	// writes it whole.
	mu sync.Mutex
	// claims are the claim tokens issued and not yet posted (ADR-0083).
	claims *claimTokens
	// providers are the providers the node runs, by name, set once they are
	// built and before the API is served.
	providers map[string]adapter.Adapter
	// senders lists the sender ids bound to subject on provider.
	senders func(provider, subject string) ([]string, error)
	// isAgent reports whether a subject is an agent, which never claims a
	// channel left open; nil knows of none.
	isAgent func(subject string) bool
	// ownerChanged clears what was bound to a channel, as it was, once a
	// claim gave it owner (ADR-0128 point 3); nil clears nothing.
	ownerChanged func(was config.Channel, owner string) error
	// pending records each change of a channel's owner until what its former
	// owner bound to it is cleared; nil records none.
	pending *ownerChanges
}

// openClaimant stands for the owner of a channel left open while its
// definition is checked: a group's or a topic's definition does not depend on
// who will own it.
const openClaimant = "unclaimed"

func (a *channelConfigAPI) List(context.Context) (apitypes.ChannelConfigListJSON, error) {
	cfg, err := a.nb.Load(a.path)
	if err != nil {
		return apitypes.ChannelConfigListJSON{}, err
	}
	o := cfg.Orchestrator
	out := apitypes.ChannelConfigListJSON{
		Owner:       o.Owner,
		ManagedFile: o.ManagedPath(),
		Channels:    []apitypes.ChannelConfigEntryJSON{},
		Providers:   []apitypes.ProviderJSON{},
	}
	carries := map[string][]string{}
	for _, c := range o.Channels {
		carries[c.Provider] = append(carries[c.Provider], c.Name)
		i := slices.IndexFunc(a.running, func(r config.Channel) bool { return r.Name == c.Name })
		applied := i >= 0 && reflect.DeepEqual(a.running[i], c)
		out.RestartNeeded = out.RestartNeeded || !applied
		out.Channels = append(out.Channels, apitypes.ChannelConfigEntryJSON{
			ChannelConfigJSON: channelToJSON(c),
			Managed:           o.ManagedChannel(c.Name),
			Applied:           applied,
		})
	}
	for _, r := range a.running {
		if !slices.ContainsFunc(o.Channels, func(c config.Channel) bool { return c.Name == r.Name }) {
			out.RestartNeeded = true // removed from disk, still running
		}
	}
	for _, p := range o.Providers {
		out.Providers = append(out.Providers, apitypes.ProviderJSON{Name: p.Name, Kind: p.Kind, Credential: a.credentialStatus(o, p), Channels: carries[p.Name]})
	}
	return out, nil
}

// credentialStatus says whether p's credential reference resolves where pao
// would read it at its next start, never what it resolves to (ADR-0057 point
// 4). A variable is looked for in the environment pao was started with: a
// restart from the UI starts with that one again, so a variable set anywhere
// else is not seen until the service itself is started again.
func (a *channelConfigAPI) credentialStatus(o config.Orchestrator, p config.Provider) apitypes.CredentialStatusJSON {
	inEnv := func(name string) apitypes.CredentialStatusJSON {
		if v, ok := a.startEnv(name); ok && v != "" {
			return apitypes.CredentialStatusJSON{Resolves: true}
		}
		return apitypes.CredentialStatusJSON{Problem: fmt.Sprintf("variable %s is not set in the environment pao was started with; set it where pao's service is configured, then start the service again", name)}
	}
	if p.CredentialEnv != "" {
		return inEnv(p.CredentialEnv)
	}
	s, ok := o.Secret(p.CredentialSecret)
	switch {
	case !ok:
		return apitypes.CredentialStatusJSON{Problem: fmt.Sprintf("no secret named %q is configured", p.CredentialSecret)}
	case s.Env != "":
		return inEnv(s.Env)
	}
	b, err := s.ReadFile()
	switch {
	case err != nil:
		return apitypes.CredentialStatusJSON{Problem: fmt.Sprintf("secret %q: file %s cannot be read", p.CredentialSecret, s.File)}
	case strings.TrimSpace(string(b)) == "":
		return apitypes.CredentialStatusJSON{Problem: fmt.Sprintf("secret %q: file %s is empty", p.CredentialSecret, s.File)}
	}
	return apitypes.CredentialStatusJSON{Resolves: true}
}

// Put redefines a channel in the managed file. A new channel, or one put on
// another target, owner or provider, is refused: only its owner's claim, posted
// in its conversation, defines it there (ADR-0083). For a person, the channel
// must be theirs in the file as it is written.
func (a *channelConfigAPI) Put(_ context.Context, in apitypes.ChannelConfigJSON, forPerson string) error {
	return a.change(func(o config.Orchestrator, m *config.Managed) error {
		if err := ownedBy(o, in.Name, forPerson); err != nil {
			return err
		}
		c, moved, err := a.put(o, m, in, forPerson)
		if err == nil && moved {
			err = translated{apitypes.ErrConflict, fmt.Errorf("channel %q is new, or on another conversation, owner or provider: get a claim token for it, and have %s post /claim with it in that conversation", c.Name, c.Owner)}
		}
		return err
	})
}

// IssueClaim gives a token for the channel in would define, once the
// definition would be written. Its owner posts it in the channel's
// conversation as "/claim <token>", and the channel is then defined (Claim).
//
// A definition with no owner opens the conversation for a claim (ADR-0128
// point 4): any known person posting the token there becomes its owner. It is
// given only for a group or a topic that is no channel, under a name no
// channel has.
//
// A person's claim (forPerson set) is recorded as theirs: it is redeemed only
// while the channel is new or still theirs, and it never replaces a token
// issued to someone else for the same name or conversation.
func (a *channelConfigAPI) IssueClaim(_ context.Context, in apitypes.ChannelConfigJSON, forPerson string) (apitypes.ClaimTokenJSON, error) {
	open := in.Owner == ""
	if open {
		if in.Target == config.TargetPrivate {
			return apitypes.ClaimTokenJSON{}, translated{apitypes.ErrBadRequest, fmt.Errorf("a private conversation is one person's: name its owner")}
		}
		o, _, err := a.managed()
		if err != nil {
			return apitypes.ClaimTokenJSON{}, err
		}
		if slices.ContainsFunc(o.Channels, func(x config.Channel) bool { return x.Name == in.Name }) {
			return apitypes.ClaimTokenJSON{}, translated{apitypes.ErrConflict, fmt.Errorf("channel %q exists: a claim left open is only for a new channel; name its new owner to change it", in.Name)}
		}
		in.Owner = openClaimant
	}
	c, err := a.check(in, forPerson)
	if err != nil {
		return apitypes.ClaimTokenJSON{}, err
	}
	if _, ok := a.providers[c.Provider]; !ok {
		return apitypes.ClaimTokenJSON{}, translated{apitypes.ErrConflict, fmt.Errorf("provider %q is not running, as pao was started without its credential or before it was defined; start pao again with it", c.Provider)}
	}
	// An id check assigned is provisional: put assigns it again when the
	// token is redeemed, under the lock, so two tokens issued before either
	// is posted do not both hold the same new id.
	if open {
		c.Owner = ""
		def := channelToJSON(c)
		def.ID = in.ID
		token, exp, err := a.claims.issue(def, whereOf(c), forPerson)
		if err != nil {
			return apitypes.ClaimTokenJSON{}, err
		}
		return apitypes.ClaimTokenJSON{Token: token, Expires: exp}, nil
	}
	to, err := a.senders(c.Provider, c.Owner)
	if err != nil {
		return apitypes.ClaimTokenJSON{}, err
	}
	if len(to) == 0 {
		return apitypes.ClaimTokenJSON{}, translated{apitypes.ErrConflict, fmt.Errorf("%s is not registered on provider %q, so pao cannot tell their claim: invite them, and have them send /register with the invitation to the bot privately", c.Owner, c.Provider)}
	}
	def := channelToJSON(c)
	def.ID = in.ID
	token, exp, err := a.claims.issue(def, whereOf(c), forPerson)
	if err != nil {
		return apitypes.ClaimTokenJSON{}, err
	}
	return apitypes.ClaimTokenJSON{Token: token, Expires: exp}, nil
}

// check reads the configuration and reports the channel in would define,
// refusing what Put would refuse, without writing anything.
func (a *channelConfigAPI) check(in apitypes.ChannelConfigJSON, forPerson string) (config.Channel, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	o, m, err := a.managed()
	if err != nil {
		return config.Channel{}, err
	}
	c, _, err := a.put(o, &m, in, forPerson)
	if err != nil {
		return config.Channel{}, err
	}
	if err := a.nb.CheckManaged(a.path, m, func(cfg *config.Config) error { return a.startable(cfg.Orchestrator, false) }); err != nil {
		var t translated
		if errors.As(err, &t) {
			return config.Channel{}, err
		}
		return config.Channel{}, translated{apitypes.ErrBadRequest, wouldNotLoad{err}}
	}
	return c, nil
}

// put changes m to hold the channel in defines and returns it, and whether it
// needs its owner's claim: it is new, or on another target, owner or provider
// than before.
func (a *channelConfigAPI) put(o config.Orchestrator, m *config.Managed, in apitypes.ChannelConfigJSON, forPerson string) (config.Channel, bool, error) {
	c := channelFromJSON(in)
	if forPerson != "" {
		// a person's change: checked here, under the managed file's lock,
		// also when a token issued earlier is redeemed after another change
		if err := claimableBy(o, c.Name, forPerson); err != nil {
			return config.Channel{}, false, err
		}
		c.AddedBy = forPerson
	}
	if i := slices.IndexFunc(o.Channels, func(x config.Channel) bool { return x.Name == c.Name }); i >= 0 && !o.ManagedChannel(c.Name) {
		return config.Channel{}, false, translated{apitypes.ErrConflict, fmt.Errorf("channel %q is defined in the configuration file, not the one pao manages; change it there", c.Name)}
	}
	if c.ID == 0 {
		// A new channel is given its id: the one a channel of this name was
		// served under, or one never used (ADR-0021 point 2).
		l, err := ledgerOf(o)
		if err != nil {
			return config.Channel{}, false, err
		}
		if id, ok := l.IDOf(c.Name); ok {
			c.ID = id
		} else {
			c.ID = l.MaxID()
			for _, x := range o.Channels {
				c.ID = max(c.ID, x.ID)
			}
			c.ID++
		}
	}
	i := slices.IndexFunc(m.Channels, func(x config.Channel) bool { return x.Name == c.Name })
	if i < 0 {
		m.Channels = append(m.Channels, c)
		return c, true, nil
	}
	// Topics the form does not show are kept: a group named again by the
	// same platform id keeps the topics it had.
	for gi, g := range c.Groups {
		if g.Topics != nil {
			continue
		}
		if old := slices.IndexFunc(m.Channels[i].Groups, func(x config.Group) bool { return x.ID == g.ID }); old >= 0 {
			c.Groups[gi].Topics = m.Channels[i].Groups[old].Topics
		}
	}
	c.AddedBy = m.Channels[i].AddedBy
	moved := whereOf(m.Channels[i]) != whereOf(c)
	m.Channels[i] = c
	return c, moved, nil
}

// Delete removes a channel from the managed file. For a person, the channel
// must be theirs in the file as it is written.
func (a *channelConfigAPI) Delete(_ context.Context, name, forPerson string) error {
	return a.change(func(o config.Orchestrator, m *config.Managed) error {
		if err := ownedBy(o, name, forPerson); err != nil {
			return err
		}
		i := slices.IndexFunc(m.Channels, func(x config.Channel) bool { return x.Name == name })
		if i < 0 {
			if slices.ContainsFunc(o.Channels, func(x config.Channel) bool { return x.Name == name }) {
				return translated{apitypes.ErrConflict, fmt.Errorf("channel %q is defined in the configuration file, not the one pao manages; change it there", name)}
			}
			return translated{apitypes.ErrNotFound, fmt.Errorf("no channel %q", name)}
		}
		m.Channels = slices.Delete(m.Channels, i, i+1)
		return nil
	})
}

// ownedBy checks, for a change made for a person, that the channel named name
// is theirs in o; one of someone else's is refused as one that does not
// exist. It is called inside each edit, so a retry after a sync checks the
// owner again. An empty person is the admin's change, which checks nothing.
func ownedBy(o config.Orchestrator, name, person string) error {
	if person == "" {
		return nil
	}
	if i := slices.IndexFunc(o.Channels, func(x config.Channel) bool { return x.Name == name }); i >= 0 && personal(o.Channels[i], person) {
		return nil
	}
	return translated{apitypes.ErrNotFound, fmt.Errorf("no channel %q of yours", name)}
}

// personal reports whether c is person's to see, change and remove: they
// added it and still own it (ADR-0160). A channel the admin gave them is
// theirs to use, not to redefine.
func personal(c config.Channel, person string) bool {
	return person != "" && c.Owner == person && c.AddedBy == person
}

// claimableBy checks that person may claim the channel named name: one of
// their own, or a name never used on the node. A name the ledger still holds
// from a removed channel keeps that channel's id, so it is taken too.
func claimableBy(o config.Orchestrator, name, person string) error {
	if i := slices.IndexFunc(o.Channels, func(x config.Channel) bool { return x.Name == name }); i >= 0 {
		return ownedBy(o, name, person)
	}
	l, err := ledgerOf(o)
	if err != nil {
		return err
	}
	if _, used := l.IDOf(name); used {
		return translated{apitypes.ErrConflict, fmt.Errorf("the name %q is taken: choose another", name)}
	}
	return nil
}

// managed reads the configuration and the channels of the file pao manages.
func (a *channelConfigAPI) managed() (config.Orchestrator, config.Managed, error) {
	cfg, err := a.nb.Load(a.path)
	if err != nil {
		return config.Orchestrator{}, config.Managed{}, err
	}
	o := cfg.Orchestrator
	if o.ManagedPath() == "" {
		return config.Orchestrator{}, config.Managed{}, translated{apitypes.ErrConflict, config.ErrNotManaged}
	}
	var m config.Managed
	for _, c := range o.Channels {
		if o.ManagedChannel(c.Name) {
			m.Channels = append(m.Channels, c)
		}
	}
	return o, m, nil
}

// change reads the managed file's channels, lets edit change them, and writes
// the file whole, only if the configuration then loads, every channel's adapter
// accepts it (ADR-0055 point 4), and then each of last passes. edit is made to
// the channels the file holds when it is written: when a sync changed the file
// since it was read, the configuration is read again and edit made again to
// the new channels, so a channel the sync added or changed is kept.
func (a *channelConfigAPI) change(edit func(config.Orchestrator, *config.Managed) error, last ...func() error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	o, m, err := a.managed()
	if err != nil {
		return err
	}
	// Refuse what the file as read refuses before touching it.
	if err := edit(o, &m); err != nil {
		return err
	}
	file := o.ManagedPath()
	redo := func(current *config.Managed) error {
		o, _, err := a.managed()
		if err != nil {
			return err
		}
		if o.ManagedPath() != file {
			return errors.New("managed configuration changed, restart before editing")
		}
		return edit(o, current)
	}
	checks := []func(*config.Config) error{func(cfg *config.Config) error { return a.startable(cfg.Orchestrator, false) }}
	for _, f := range last {
		checks = append(checks, func(*config.Config) error { return f() })
	}
	if err := a.nb.EditManaged(a.path, file, redo, checks...); err != nil {
		var t translated
		if errors.As(err, &t) {
			return err
		}
		// what would not load is the request's to fix
		return translated{apitypes.ErrBadRequest, wouldNotLoad{err}}
	}
	return nil
}

func channelToJSON(c config.Channel) apitypes.ChannelConfigJSON {
	out := apitypes.ChannelConfigJSON{ID: c.ID, Name: c.Name, Provider: c.Provider, Owner: c.Owner, Target: c.Target, AddedBy: c.AddedBy}
	for _, g := range c.Groups {
		gj := apitypes.GroupConfigJSON{ID: g.ID, Name: g.Name, Members: g.Members}
		if g.Topics != nil {
			gj.Topics = make([]apitypes.TopicConfigJSON, 0, len(g.Topics))
		}
		for _, t := range g.Topics {
			gj.Topics = append(gj.Topics, apitypes.TopicConfigJSON{ID: t.ID, Name: t.Name})
		}
		out.Groups = append(out.Groups, gj)
	}
	return out
}

func channelFromJSON(in apitypes.ChannelConfigJSON) config.Channel {
	c := config.Channel{ID: in.ID, Name: in.Name, Provider: in.Provider, Owner: in.Owner, Target: in.Target}
	for _, g := range in.Groups {
		cg := config.Group{ID: g.ID, Name: g.Name, Members: g.Members}
		if cg.Members == "" {
			cg.Members = config.MembersOperators
		}
		if g.Topics != nil {
			// topics given as none stay none: put keeps a group's topics
			// only when they are left out
			cg.Topics = make([]config.Topic, 0, len(g.Topics))
		}
		for _, t := range g.Topics {
			cg.Topics = append(cg.Topics, config.Topic{ID: t.ID, Name: t.Name})
		}
		c.Groups = append(c.Groups, cg)
	}
	return c
}

// ledgerOf opens the node's record of the channel ids it has served.
func ledgerOf(o config.Orchestrator) (*adapter.Ledger, error) {
	return adapter.OpenLedger(filepath.Join(o.StateDir, "channels.json"))
}

// startable checks what starting the node would check of its channels: each
// provider's adapter accepts its kind and options, and no channel id is reused
// or name given another id (ADR-0021 point 2). With credentials, each provider
// that carries a channel must also have its credential there to read, as
// starting needs: a write may put a channel on one not provisioned yet, but a
// restart with it would stop the node.
func (a *channelConfigAPI) startable(o config.Orchestrator, credentials bool) error {
	if err := a.adapters.CheckConfig(a.path, o); err != nil {
		return err
	}
	l, err := ledgerOf(o)
	if err != nil {
		return err
	}
	specs := make([]adapter.Spec, 0, len(o.Channels))
	for _, c := range o.Channels {
		specs = append(specs, adapter.Spec{ID: c.ID, Name: c.Name})
	}
	if err := l.Check(specs); err != nil {
		return err
	}
	if credentials {
		// A provider that carries no channel is started only if its
		// credential is there, so it does not need one yet.
		for _, p := range o.Providers {
			if !slices.ContainsFunc(o.Channels, func(c config.Channel) bool { return c.Provider == p.Name }) {
				continue
			}
			if st := a.credentialStatus(o, p); !st.Resolves {
				return fmt.Errorf("provider %q: %s", p.Name, st.Problem)
			}
		}
	}
	return nil
}

// RestartCheck is what a restart from the UI must pass first: the
// configuration on disk loads, and its channels would start. Otherwise pao
// would stop and not come back, so the restart is refused and pao keeps
// running as it is.
func (a *channelConfigAPI) RestartCheck() error {
	cfg, err := a.nb.Load(a.path)
	if err != nil {
		return fmt.Errorf("pao would not start: %w", err)
	}
	if err := a.startable(cfg.Orchestrator, true); err != nil {
		return fmt.Errorf("pao would not start: %w", err)
	}
	if v, ok := a.startEnv(cfg.Orchestrator.TokenEnv); !ok || v == "" {
		return fmt.Errorf("pao would not start: variable %s (token_env) is not set in the environment pao was started with", cfg.Orchestrator.TokenEnv)
	}
	return nil
}
