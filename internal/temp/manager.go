// Package temp runs the lifecycle of agents (ADR-0006): spawning one
// from a profile into an isolated workdir on a named channel, and killing one,
// which always harvests its outputs before anything is destroyed. An agent is
// otherwise an ordinary registered agent, so everything else (routing,
// the mirror, the message model) reaches it unchanged.
//
// The operator may do anything here. An agent asking is a different subject:
// it passes the access seam and then the approval gate, and anything that goes
// wrong is a refusal.
package temp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

var (
	// ErrNotFound is returned for an agent that is unknown, or that the
	// requester may not act on. They are indistinguishable.
	ErrNotFound = errors.New("no agent you may reach")
	// ErrDenied is returned when the approval gate refused an agent's request.
	ErrDenied = errors.New("request denied")
	// ErrBadRequest is returned for a request that is malformed: a bad name, or
	// a channel that is missing or unknown.
	ErrBadRequest = errors.New("bad request")
	// ErrNoProfile is returned for a profile that is not installed.
	ErrNoProfile = errors.New("no such profile")
)

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Plane is the control plane's side of a kill (ADR-0007).
type Plane interface {
	Kill(ctx context.Context, p core.Profile) error
}

// Starter brings an agent up through the control plane and the router's launch
// lock, and reports whether it launched it.
type Starter interface {
	Ensure(ctx context.Context, p core.Profile) (bool, error)
}

// Channels is the communication layer's binding of an agent to a channel.
type Channels interface {
	HasChannel(name string) bool
	Channels() []string
	Bind(agent, channel string) error
	Unbind(agent string)
}

// Answerer makes an agent the operator launches onto a channel the agent that
// answers there (ADR-0079).
type Answerer interface {
	// MayAnswer reports whether an agent of user launched onto channel answers
	// there: false for a channel that takes no chat by default agent, and an
	// error saying why for one whose agent it may not be, or one that has an
	// agent and takeOver is false.
	MayAnswer(channel, user string, takeOver bool) (bool, error)
	// Answer makes agent the channel's agent while it lives. A channel that
	// has an agent is refused unless takeOver; taken over, its agent is kept
	// to be put back, and returned.
	Answer(channel, agent string, takeOver bool) (displaced string, err error)
	// Release ends agent's answering on channel, putting back the agent it
	// took the channel from.
	Release(channel, agent string)
}

// Gate is the approval gate.
type Gate interface {
	Decide(ctx context.Context, req gate.Request) gate.Decision
	// Denied reports whether a deny rule refuses the action, and why.
	Denied(tool string, input json.RawMessage) (string, bool)
}

// Follower stops following an agent's transcript.
type Follower interface {
	Stop(name string)
}

// Surface reports text to whoever asked for an action: the operator or an
// agent.
type Surface func(ctx context.Context, who access.Subject, text string)

// Manager spawns and kills agents. All fields but Auth, Follow,
// Surface, Locate and Now are required.
type Manager struct {
	TagPolicy access.TagPolicy
	MaxAgents func(string) uint
	admission sync.Mutex
	Registry  *registry.Registry
	// Loosens names a tag among tags that carries auto or skip mode, which
	// only the operator confers (ADR-0094 point 5); nil names none.
	Loosens func(tags []string) (string, bool)
	// Undefined names a tag among tags that the node configuration's tags
	// registry does not define (ADR-0136). Nil defines every tag.
	Undefined func(tags []string) (string, bool)
	// Defined lists the tags the node configuration's tags registry defines:
	// the tags an admin person could name on a launch. Nil, with Undefined
	// set, lists none.
	Defined func() []string
	// Launch says what the tags of a launch add to its profile: built-in
	// tools, and a sandbox mode of the backend (#914). Nil adds nothing.
	Launch   func(backend string, tags []string) launch.Extra
	Plane    Plane
	Starter  Starter
	Channels Channels
	Workdirs *workdir.Provisioner
	Harvests *harvest.Store
	// LaunchProfiles returns the installed profiles. It is called on every spawn, so a
	// set pulled while the node runs is available at once.
	LaunchProfiles func() (*launch.Set, error)
	// Locate says where a backend writes the transcripts of sessions in a
	// workdir; profiles that leave transcript.path empty use it.
	Locate launch.Locator
	// ResolveLogin validates the live account before provisioning or adoption.
	ResolveLogin func(*core.Profile) error
	ReleaseLogin func(core.Profile) error
	// Auth is the access seam; nil means operator-only.
	Auth access.Authorizer
	// Carries are the tags an agent carries, read afresh: an agent launches an
	// agent only with tags it carries and is granted (ADR-0068 point 3). Nil
	// carries nothing, so no agent holds a tag.
	Carries func(agent string) []string
	// NodeOwner is the person who owns the node: the user the operator acts
	// for, so the user of every agent the operator spawns unless the spawn
	// names another (ADR-0078). Nil, or empty, is no owner set.
	NodeOwner func() string
	// CheckOutput verifies output at launch for tasks and direct person launches.
	// Only tasks repeat the check when rebinding after a restart.
	CheckOutput func(user, channel string) error
	// Person reports whether name is a person on the node, one an agent may
	// belong to. Nil knows no one.
	Person func(name string) bool
	// Answer makes the operator's launch the agent of the channel it is
	// launched onto (ADR-0079). Nil leaves every launch output only.
	Answer Answerer
	// Gate decides an agent's request after access allows it. A nil Gate denies
	// every agent request.
	Gate Gate
	// Check refuses an instantiated profile the node cannot run (for example a
	// transcript format it has no reader for). It runs before provisioning
	// and again before registration. It must not depend on files being present.
	Check func(core.Profile) error
	// Transcript resolves the transcript path a kill is given to the one file
	// of the session it holds, as the backend lays it out: a directory of
	// sessions is searched with the backend's own locator. Nil takes the path
	// as the file.
	Transcript func(p core.Profile, path string) (string, error)
	// Follow stops transcript followers; Surface reports a kill to its
	// requester. Both may be nil.
	Follow  Follower
	Surface Surface
	// EndRuns, when set, ends what pao runs on an agent's behalf, its exec
	// runs, and waits for them, each keeping what it produced in the agent's
	// workdir: called after the agent is stopped and before its workdir is
	// harvested, so the harvest takes it (ADR-0064 point 7).
	EndRuns func(ctx context.Context, agent string)
	// Gone is told each agent whose record is dropped, the agent gone
	// for good; nil tells no one.
	Gone func(agent string)
	// Sessions lists the agents that have a session on the node's multiplexer,
	// so a workdir a session from before a restart still works in is never
	// reclaimed (ADR-0084). Nil lists none.
	Sessions func(ctx context.Context) ([]string, error)
	// Book keeps a record of each agent while it exists, so a
	// restart takes it back (ADR-0093). Nil keeps none.
	Book *Book
	// Thresholds gives what flags idle and unused agents, read at each use
	// (ADR-0120 point 4); DefaultThresholds if nil or zero.
	Thresholds func() registry.Thresholds
	// Now is the clock; time.Now if nil.
	Now func() time.Time

	mu    sync.Mutex
	locks map[string]*sync.Mutex
	// unadopted are the sessions found running at start that pao could not take
	// back (see Leave). Guarded by mu.
	unadopted   map[string]string
	unsavedKept map[string]string // guarded by mu, when the workdir root is unwritable
}

// SpawnRequest asks for an agent.
type SpawnRequest struct {
	// Profile names the profile to spawn from.
	Profile string
	// Name names the agent. Empty generates one from the profile.
	Name string
	// Channel names the channel its stream is bound to. Empty means the only
	// registered channel, and is an error when there are several.
	Channel string
	// Tags are the complete requested set. The launcher must hold each tag.
	Tags []string
	// User names the person the agent belongs to. Only the operator names
	// one; empty is found from who launches it: the node's owner for the
	// operator, the caller for a person, its own user for an agent (ADR-0078).
	User string
	// TakeOver lets the operator's launch take a channel that has an agent:
	// the launched agent answers there until it ends, and the channel's agent
	// is then put back (ADR-0079). Without it such a launch is refused.
	TakeOver bool
	// Seed names the harvest the agent's workdir is made from, in place of
	// its profile's source (ADR-0089): a harvest's id, or SeedLatest. Empty
	// starts it fresh.
	Seed string
	// Checkout is a ref its workdir checks out in place of its profile's: a
	// pull request's head (pull/<n>/head), a branch, a tag or a commit of the
	// profile's repository. Empty keeps the profile's. It needs a profile with a
	// git source and a git dir, and can't go with a seed, which replaces the
	// source.
	Checkout string
	// Mode is the agent's own permission mode (ADR-0094); empty sets none.
	// Only the operator gives auto, the one that loosens (point 5).
	Mode      core.Mode
	Requester access.Subject
	// OneOff says the task dispatcher spawns the agent for a task.
	OneOff bool
}

// KillRequest asks for an agent to be torn down.
type KillRequest struct {
	Name      string
	Requester access.Subject
	// NoReport leaves the report of what was harvested to the caller, which has the
	// result: the task dispatcher supplies its own report.
	NoReport bool
	// NoCollect ends the agent without harvesting it: its working directory is
	// removed and nothing of it is kept (ADR-0092). The operator or an authorized
	// owner can request this (ADR-0160).
	NoCollect bool
	// Transcript is the path of the backend's transcript of the run. When set,
	// it is copied into the harvest for audit, before the workdir and any
	// private home go; a copy that fails is logged and does not stop the kill.
	Transcript string
}

// KillResult is what a kill produced.
type KillResult struct {
	Harvest harvest.Manifest
	// WorkdirKept is true when the workdir was not destroyed because the harvest
	// was incomplete or the removal failed. Nothing is lost: it is still there.
	WorkdirKept bool
	// NotCollected is true when the agent was ended without a harvest, as
	// asked: Harvest is then empty.
	NotCollected bool
	// TranscriptErr is why the transcript asked to be kept was not; nil when it
	// was kept or none was asked for.
	TranscriptErr error
}

// Status is one agent as the operator sees it.
type Status struct {
	Name string
	// User and Tags are whose the agent is and what it carries, of the same
	// registration as the rest.
	User    string
	Tags    []string
	Profile string
	Channel string
	// Answers names the channel the agent answers in, empty if none.
	Answers      string
	State        core.State
	Flag         registry.Flag
	Created      time.Time
	LastActivity time.Time
	// Stale is the agent's stale mark, of the same registration as the rest.
	Stale bool
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) lockFor(name string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.locks == nil {
		m.locks = make(map[string]*sync.Mutex)
	}
	l, ok := m.locks[name]
	if !ok {
		l = &sync.Mutex{}
		m.locks[name] = l
	}
	return l
}

// authorize decides whether who may do action on res. Spawn checks personal
// launches separately. People, operators and agents
// need the access matrix to allow it; an agent then needs the approval gate
// to approve it, while the operator's act is not asked of anyone, only
// refused by a deny rule (ADR-0062 point 5). A refusal by the matrix reads as an
// agent that does not exist; anything else, including a missing gate for an
// agent, is a refusal.
func (m *Manager) authorize(ctx context.Context, who access.Subject, action access.Action, res access.Resource, detail map[string]string) error {
	if who.Kind == access.KindOperator || who.Kind == access.KindPerson {
		if !access.Allowed(m.Auth, who, action, res) {
			return ErrNotFound
		}
		return m.denied("pao."+string(action), detail)
	}
	if who.Kind != access.KindAgent || !access.Allowed(m.Auth, who, action, res) {
		return ErrNotFound
	}
	if m.Gate == nil {
		return fmt.Errorf("%w: no approval gate is configured", ErrDenied)
	}
	input, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDenied, err)
	}
	d := m.Gate.Decide(ctx, gate.Request{Agent: who.Name, Tool: "pao." + string(action), Input: input})
	if !d.Allow {
		return fmt.Errorf("%w: %s", ErrDenied, d.Reason)
	}
	return nil
}

// launchDetail is what a deny rule reads of a launch from profile of the
// agent named name carrying the tags the caller asked for. Spawn adds the
// seed and checkout; Launchable decides on this much.
func launchDetail(profile, name string, carried []string) map[string]string {
	detail := map[string]string{"profile": profile, "agent": name}
	if len(carried) > 0 {
		detail["tags"] = strings.Join(carried, ",")
	}
	return detail
}

// deniedLaunch is the deny check a human launch passes after the tag checks.
func (m *Manager) deniedLaunch(detail map[string]string) error {
	return m.denied("pao."+string(access.Spawn), detail)
}

// denied refuses the operator's own act only where a deny rule refuses it
// (ADR-0062 point 5): the operator is not asked.
func (m *Manager) denied(tool string, detail map[string]string) error {
	if m.Gate == nil {
		return nil
	}
	input, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDenied, err)
	}
	if reason, denied := m.Gate.Denied(tool, input); denied {
		return fmt.Errorf("%w: %s", ErrDenied, reason)
	}
	return nil
}

// Spawn creates an agent from a profile and brings it up. It returns
// the agent's profile.
//
// If the agent does not become ready, it stays registered with its session left
// running for the operator to inspect, as for any agent (ADR-0007 point 2), and
// the error says so: killing it is the explicit way to remove it. Any other
// failure undoes everything the call did.
func (m *Manager) Spawn(ctx context.Context, req SpawnRequest) (core.Profile, error) {
	set, err := m.LaunchProfiles()
	if err != nil {
		return core.Profile{}, fmt.Errorf("load profiles: %w", err)
	}
	rec, ok := set.Get(req.Profile)
	if !ok {
		if req.Requester.Kind != access.KindOperator {
			// Which profiles exist is not for a caller to probe: to anyone but
			// the operator an unknown profile is the same refusal as one they
			// may not use.
			return core.Profile{}, ErrNotFound
		}
		if left := set.Err(); left != nil {
			// it may be one of the files left out: say which were, and why
			return core.Profile{}, fmt.Errorf("%w: %q (left out: %v)", ErrNoProfile, req.Profile, left)
		}
		return core.Profile{}, fmt.Errorf("%w: %q", ErrNoProfile, req.Profile)
	}

	name := req.Name
	if name == "" {
		if name, err = generateName(rec.Name); err != nil {
			return core.Profile{}, err
		}
	}
	if !namePattern.MatchString(name) {
		return core.Profile{}, fmt.Errorf("%w: agent name %q must be lowercase letters, digits, '-' or '_'", ErrBadRequest, name)
	}
	if slices.Contains(core.ReservedNames, name) || slices.Contains(core.CommandWords, name) {
		return core.Profile{}, fmt.Errorf("%w: agent name %q is reserved", ErrBadRequest, name)
	}
	carried, err := requestedTags(req.Tags)
	if err != nil {
		return core.Profile{}, err
	}
	if m.Undefined != nil {
		if tag, ok := m.Undefined(req.Tags); ok {
			return core.Profile{}, fmt.Errorf("%w: undefined tag %q in node configuration", ErrBadRequest, tag)
		}
	}
	if err := core.CheckMode(req.Mode); err != nil {
		return core.Profile{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	if req.Mode.Confined() && req.Requester.Kind != access.KindOperator {
		return core.Profile{}, fmt.Errorf("%w: only the operator launches an agent in %s mode", ErrBadRequest, req.Mode)
	}
	if req.Requester.Kind != access.KindOperator && m.Loosens != nil {
		if t, ok := m.Loosens(carried); ok {
			return core.Profile{}, fmt.Errorf("%w: tag %q carries auto or skip mode, which only the operator gives an agent", ErrBadRequest, t)
		}
	}
	if req.Checkout != "" {
		switch {
		case req.Seed != "":
			return core.Profile{}, fmt.Errorf("%w: a seed and a checkout can't go together: a seed is the working directory in place of the profile's source", ErrBadRequest)
		case rec.Fresh.Git == nil:
			return core.Profile{}, fmt.Errorf("%w: profile %q has no git source to check %s out of", ErrBadRequest, rec.Name, req.Checkout)
		case rec.Fresh.Git.Dir == "":
			return core.Profile{}, fmt.Errorf("%w: profile %q sets no git dir, so a checkout would land over the working directory's own files", ErrBadRequest, rec.Name)
		}
		if err := workdir.CheckRef(req.Checkout); err != nil {
			return core.Profile{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
		}
	}
	if rec.ShareLogin && (req.Seed != "" || req.Requester.Kind != access.KindOperator || m.ResolveLogin == nil || m.Book == nil || m.ReleaseLogin == nil) {
		return core.Profile{}, fmt.Errorf("%w: shared login requires an operator launch with a fresh workdir and durable account tracking", ErrBadRequest)
	}
	seed, seeded, err := m.seedFor(req, rec)
	if err != nil {
		return core.Profile{}, err
	}
	authz := m.launchTags(rec.Name, carried)
	// Check access before revealing owner details, then recheck at the gate.
	if !m.mayLaunch(req.Requester, name, authz) {
		return core.Profile{}, ErrNotFound
	}
	user, err := m.userFor(req)
	if err != nil {
		return core.Profile{}, err
	}
	if tag, blocked := m.TagPolicy.Restricted(user, withProfileTag(carried, rec.Name)); blocked {
		return core.Profile{}, fmt.Errorf("%w: tag %q requires an admin owner", ErrBadRequest, tag)
	}
	detail := launchDetail(rec.Name, name, carried)
	if seeded {
		detail["seed"] = seed.ID
	}
	if req.Checkout != "" {
		detail["checkout"] = req.Checkout
	}
	if req.Requester.Kind == access.KindOperator || req.Requester.Kind == access.KindPerson {
		// Human launches still obey deny rules after the tag checks above.
		if err := m.deniedLaunch(detail); err != nil {
			return core.Profile{}, err
		}
	} else if err := m.authorize(ctx, req.Requester, access.Spawn, access.AgentResource(name, authz), detail); err != nil {
		return core.Profile{}, err
	}

	channel, err := m.pickChannel(req.Channel)
	if err != nil {
		return core.Profile{}, err
	}
	if (req.OneOff || req.Requester.Kind == access.KindPerson) && channel != "local" && m.CheckOutput != nil {
		if err := m.CheckOutput(user, channel); err != nil {
			return core.Profile{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
		}
	}
	answers, err := m.answers(req, channel, user)
	if err != nil {
		return core.Profile{}, err
	}

	lock := m.lockFor(name)
	lock.Lock()
	defer lock.Unlock()

	// Reject the resolved account, owner or tags before touching a previous
	// worker's files, cloning a repository or restoring a seed. Provision
	// and Seed both use Workdirs.Dir for this name.
	// The profile names the launch model, and the agent carries a tag of the
	// same name, so a task can select that model by tag (#914).
	carried = withProfileTag(carried, rec.Name)
	var extra launch.Extra
	if m.Launch != nil {
		extra = m.Launch(rec.Backend, carried)
	}
	prof, err := rec.InstantiateWith(name, m.Workdirs.Dir(name), m.Locate, extra)
	if err != nil {
		return core.Profile{}, err
	}
	prof.Tags = carried
	if req.Mode != "" {
		prof.Mode = req.Mode
	}
	prof.User = user
	if prof.ProvisionedLogin {
		if err := m.ResolveLogin(&prof); err != nil {
			return core.Profile{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
		}
	}
	if m.Check != nil {
		if err := m.Check(prof); err != nil {
			return core.Profile{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
		}
	}

	// A workdir a restart left behind for this name is harvested and removed
	// first, so the name can be spawned again (ADR-0084).
	if _, err := m.reclaim(ctx, name); err != nil {
		return core.Profile{}, fmt.Errorf("provision workdir: %w", err)
	}
	if prior, ok := m.Book.get(name); ok && prior.Cleanup {
		if !m.spent(ctx, name) {
			return core.Profile{}, fmt.Errorf("cleanup pending for %q", name)
		}
		m.forget(name)
		if m.Recorded(name) {
			return core.Profile{}, fmt.Errorf("cleanup pending for %q", name)
		}
	}
	if prof.ProvisionedLogin {
		if _, err := os.Lstat(prof.Transcript.Path); !errors.Is(err, os.ErrNotExist) {
			return core.Profile{}, fmt.Errorf("private state for %q already exists or is inaccessible", name)
		}
	}
	var dir string
	if seeded {
		// The harvest is the workdir, as the run it was taken from left it,
		// in place of the profile's source (ADR-0089).
		dir, err = m.Workdirs.Seed(name, func(d string) error {
			seed, err = m.Harvests.Restore(req.Requester, seed.ID, d)
			return err
		})
	} else {
		src := rec.Source()
		if req.Checkout != "" {
			src.Git.Checkout = req.Checkout
		}
		dir, err = m.Workdirs.Provision(ctx, name, src)
	}
	if err != nil {
		return core.Profile{}, fmt.Errorf("provision workdir: %w", err)
	}
	m.recordKept(name, "") // the previous workdir may have been moved away
	undo := func() { _ = m.Workdirs.Remove(name) }
	// Its temp folder, beside the workdir, takes what its harness and tools
	// write to their temp folder, so none of it is left on the host (#1153).
	if tmp, ok := m.Workdirs.TempDir(name); ok {
		if _, err := os.Lstat(tmp); err == nil {
			live, err := m.sessionLives(ctx, name)
			if err != nil {
				undo()
				return core.Profile{}, fmt.Errorf("provision temp folder: check for a live session before emptying %s: %w", tmp, err)
			}
			if live {
				undo()
				return core.Profile{}, fmt.Errorf("provision temp folder: %w in its temp folder %s", ErrSessionLives, tmp)
			}
		}
	}
	tmp, err := m.Workdirs.MakeTemp(name)
	if err != nil {
		undo()
		return core.Profile{}, fmt.Errorf("provision temp folder: %w", err)
	}
	prof.TempDir = tmp
	undo = func() {
		_ = m.Workdirs.Remove(name)
		_ = m.Workdirs.RemoveTemp(name)
	}

	if seeded {
		if _, err := skills.WriteBlock(dir, prof.Instructions, seedBlock, seedNote(seed, rec.Name)); err != nil {
			undo()
			return core.Profile{}, fmt.Errorf("tell the agent what its working directory continues, in %s: %w", prof.Instructions, err)
		}
	}
	// A checkout can take long enough for the node's view to change.
	if m.Check != nil {
		if err := m.Check(prof); err != nil {
			undo()
			return core.Profile{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
		}
	}
	info := registry.TempInfo{Created: m.now(), Channel: channel, Profile: rec.Name, OneOff: req.OneOff, Launcher: req.Requester.String()}
	if seeded {
		info.Seed = seed.ID
	} else {
		info.Fresh, info.Checkout = true, req.Checkout
	}
	if answers {
		info.Answers = channel
	}
	if err := m.registerLaunch(prof, info); err != nil {
		undo()
		return core.Profile{}, err
	}
	if err := m.Channels.Bind(name, channel); err != nil {
		_ = m.Registry.Remove(name)
		undo()
		return core.Profile{}, err
	}
	if answers {
		if _, err := m.Answer.Answer(channel, name, req.TakeOver); err != nil {
			m.Channels.Unbind(name)
			_ = m.Registry.Remove(name)
			undo()
			return core.Profile{}, fmt.Errorf("make %q the agent of channel %q: %w", name, channel, err)
		}
	}
	// The record is kept before the session starts, so no session runs that
	// a restart would not take back (ADR-0093).
	if err := m.Book.put(Record{Profile: prof, Info: info, WorkspaceID: prof.WorkspaceID, LoginOwner: prof.LoginOwner}); err != nil {
		if answers {
			m.Answer.Release(channel, name)
		}
		m.Channels.Unbind(name)
		_ = m.Registry.Remove(name)
		undo()
		return core.Profile{}, err
	}

	if _, err := m.Starter.Ensure(ctx, prof); err != nil {
		if _, notReady := control.AsReadinessError(err); notReady {
			return prof, fmt.Errorf("agent %q is registered but not ready; its session is left running to inspect, and killing it removes it: %w", name, err)
		}
		// The launch failed outright: take back everything, session included.
		_ = m.Plane.Kill(ctx, prof)
		if m.Follow != nil {
			m.Follow.Stop(name)
		}
		if answers {
			m.Answer.Release(channel, name)
		}
		m.Channels.Unbind(name)
		_ = m.Registry.Remove(name)
		m.forget(name)
		undo()
		return core.Profile{}, err
	}
	return prof, nil
}

// userFor is the user a spawned agent belongs to: every agent belongs to one,
// found up the chain of who launched it (ADR-0078). An agent passes on its own
// user. The operator acts for the node's owner, or for a person on the node a
// spawn names. A person launches only for themselves and names no user.
// A spawn no user can be found for is refused.
func (m *Manager) userFor(req SpawnRequest) (string, error) {
	person := func(name string) bool { return name != "" && m.Person != nil && m.Person(name) }
	switch req.Requester.Kind {
	case access.KindPerson:
		if req.User != "" || !person(req.Requester.Name) {
			return "", fmt.Errorf("%w: a registered person may launch only for themselves without naming a user", ErrBadRequest)
		}
		return req.Requester.Name, nil
	case access.KindAgent:
		if req.User != "" {
			return "", fmt.Errorf("%w: an agent's spawn belongs to the agent's own user, and names none", ErrBadRequest)
		}
		p, _, ok := m.Registry.Lookup(req.Requester.Name)
		if !ok {
			return "", fmt.Errorf("%w: agent %q is not on this node, so the user it would pass on is not known here", ErrBadRequest, req.Requester.Name)
		}
		if p.User == "" {
			return "", fmt.Errorf("%w: agent %q belongs to no user, so it has none to pass on to an agent it spawns", ErrBadRequest, req.Requester.Name)
		}
		return p.User, nil
	case access.KindOperator:
		if req.User != "" {
			if !person(req.User) {
				return "", fmt.Errorf("%w: user %q is no person on this node", ErrBadRequest, req.User)
			}
			return req.User, nil
		}
		return m.nodeOwner()
	}
	return "", fmt.Errorf("%w: no user is known for the spawn's requester", ErrBadRequest)
}

// answers reports whether the spawn becomes the agent of the channel it is
// launched onto, refusing one whose agent it may not be (ADR-0079). Only the
// operator's own launch answers. Agent launches and task one-offs stay output only.
func (m *Manager) answers(req SpawnRequest, channel, user string) (bool, error) {
	if m.Answer == nil || req.Requester.Kind != access.KindOperator || req.OneOff {
		return false, nil
	}
	ok, err := m.Answer.MayAnswer(channel, user, req.TakeOver)
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	return ok, nil
}

// nodeOwner is the node's owner, the user the operator acts for. The owner is
// the operator's own word in the config.
func (m *Manager) nodeOwner() (string, error) {
	owner := ""
	if m.NodeOwner != nil {
		owner = m.NodeOwner()
	}
	if owner == "" {
		return "", fmt.Errorf("%w: every agent belongs to a user, and the node has no owner for the operator's agents to belong to: set owner in the config, or name a user", ErrBadRequest)
	}
	return owner, nil
}

func (m *Manager) pickChannel(want string) (string, error) {
	if want != "" {
		if !m.Channels.HasChannel(want) {
			return "", fmt.Errorf("%w: no channel %q", ErrBadRequest, want)
		}
		return want, nil
	}
	all := m.Channels.Channels()
	switch len(all) {
	case 0:
		return "", fmt.Errorf("%w: no channel is registered to bind the agent to", ErrBadRequest)
	case 1:
		return all[0], nil
	default:
		return "", fmt.Errorf("%w: name a channel, one of %v", ErrBadRequest, all)
	}
}

func generateName(profileName string) (string, error) {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return profileName + "-" + hex.EncodeToString(b[:]), nil
}

// Collect harvests a stopped agent without ending it
// (ADR-0121 point 3): its home is copied as a kill's harvest copies it, and
// the agent, its workdir and its registration stay as they are, so it can be
// started again. The operator or the owner may ask. A task's one-off has no
// separate collect, as it is collected when it ends, and a running agent is
// refused, so nothing writes while its home is copied.
func (m *Manager) Collect(ctx context.Context, name string, requester access.Subject) (harvest.Manifest, error) {
	if requester.Kind != access.KindOperator && requester.Kind != access.KindPerson {
		return harvest.Manifest{}, fmt.Errorf("%w: only the operator or owner may collect an agent without ending it", ErrDenied)
	}
	lock := m.lockFor(name)
	lock.Lock()
	defer lock.Unlock()
	view, ok := m.Registry.TempOf(name)
	if !ok {
		return harvest.Manifest{}, ErrNotFound
	}
	if requester.Kind == access.KindPerson && (requester.Name == "" || requester.Name != view.Profile.User || !access.Allowed(m.Auth, requester, access.ReadHarvest, access.AgentResource(name, view.Profile.Tags))) {
		return harvest.Manifest{}, ErrNotFound
	}
	if view.Info.OneOff {
		return harvest.Manifest{}, fmt.Errorf("%w: %q is a task's one-off, collected when it ends, so it has no separate collect", ErrBadRequest, name)
	}
	if live, err := m.sessionLives(ctx, name); err != nil {
		return harvest.Manifest{}, fmt.Errorf("collect %q: %w", name, err)
	} else if live {
		return harvest.Manifest{}, fmt.Errorf("%w: %q is running: stop it first, so nothing writes while its home is collected", ErrBadRequest, name)
	}
	manifest, err := m.Harvests.Harvest(ctx, name, view.Info.Profile, harvest.Origin{User: view.Profile.User, Seed: view.Info.Seed, Fresh: view.Info.Fresh, Checkout: view.Info.Checkout}, view.Profile.Tags, view.Profile.Workdir, requester)
	if err != nil {
		return harvest.Manifest{}, fmt.Errorf("collect %q (its home is kept as it was): %w", name, err)
	}
	return manifest, nil
}

// Kill tears an agent down. The order is the point:
//
//  1. the agent's session is stopped, so nothing writes while its workdir is
//     copied and the control plane's own record is final;
//  2. its outputs are harvested, which is not optional;
//  3. only then is the workdir destroyed, and only if the harvest was complete;
//  4. the agent is unregistered and its requester told what was harvested.
//
// Whatever fails, nothing is lost: a failed harvest leaves the workdir and the
// registration in place for a retry, and an incomplete one keeps the workdir.
// The one exception is ending without collecting (ADR-0092, ADR-0160), which
// skips step 2 and removes the workdir with nothing kept.
func (m *Manager) Kill(ctx context.Context, req KillRequest) (KillResult, error) {
	lock := m.lockFor(req.Name)
	lock.Lock()
	defer lock.Unlock()

	view, ok := m.Registry.TempOf(req.Name)
	if req.NoCollect && req.Requester.Kind != access.KindOperator && req.Requester.Kind != access.KindPerson {
		return KillResult{}, errNoCollectDenied()
	}
	if !ok {
		// An agent a restart left running is pao's to end, for the
		// operator alone: its tags went with the process that spawned it, so
		// no grant can name it (ADR-0084).
		if req.Requester.Kind != access.KindOperator {
			return KillResult{}, ErrNotFound
		}
		res, err := m.killOrphan(ctx, req.Name, req.NoCollect)
		if err != nil {
			return res, err
		}
		if m.Surface != nil && !req.NoReport {
			m.Surface(ctx, req.Requester, m.report(req.Name, res))
		}
		return res, nil
	}
	if req.Requester.Kind == access.KindPerson && (req.Requester.Name == "" || req.Requester.Name != view.Profile.User) {
		return KillResult{}, ErrNotFound
	}
	if err := m.authorize(ctx, req.Requester, access.Kill, access.AgentResource(view.Profile.Name, view.Profile.Tags),
		map[string]string{"agent": view.Profile.Name}); err != nil {
		return KillResult{}, err
	}

	if err := m.Plane.Kill(ctx, view.Profile); err != nil {
		return KillResult{}, fmt.Errorf("stop %q: %w", req.Name, err)
	}
	if err := m.Registry.SetState(req.Name, core.Stopped); err != nil {
		return KillResult{}, err
	}
	// A stopped agent answers no one: the channel goes back to its agent now,
	// not after the harvest, which may fail and be retried.
	if view.Info.Answers != "" {
		m.Answer.Release(view.Info.Answers, req.Name)
	}
	if m.Follow != nil {
		m.Follow.Stop(req.Name)
	}
	if m.EndRuns != nil {
		m.EndRuns(ctx, req.Name)
	}

	res := KillResult{NotCollected: req.NoCollect}
	if !req.NoCollect {
		manifest, err := m.Harvests.Harvest(ctx, req.Name, view.Info.Profile, harvest.Origin{User: view.Profile.User, Seed: view.Info.Seed, Fresh: view.Info.Fresh, Checkout: view.Info.Checkout}, view.Profile.Tags, view.Profile.Workdir, req.Requester)
		if err != nil {
			return KillResult{}, fmt.Errorf("harvest %q (its workdir and registration are kept, so the kill can be retried): %w", req.Name, err)
		}
		res.Harvest, res.WorkdirKept = manifest, !manifest.Complete
		if req.Transcript != "" {
			src, err := req.Transcript, error(nil)
			if m.Transcript != nil {
				src, err = m.Transcript(view.Profile, req.Transcript)
			}
			if err == nil {
				err = m.Harvests.Retain(manifest.ID, src)
			}
			if err != nil {
				res.TranscriptErr = err
				slog.Warn("the transcript of an ended agent could not be kept with its harvest", "agent", req.Name, "harvest", manifest.ID, "error", err)
			} else if kept, gerr := m.Harvests.Get(access.Operator, manifest.ID); gerr == nil {
				res.Harvest = kept
			}
		}
	}
	if !res.WorkdirKept {
		if err := m.Workdirs.Remove(req.Name); err != nil {
			slog.Warn("the workdir of an ended agent could not be removed", "agent", req.Name, "error", err)
			res.WorkdirKept = true
		}
	}
	// Its temp folder is never harvested: it goes once the harvest is taken,
	// whether or not the workdir is kept.
	m.removeTemp(req.Name)
	m.recordKept(req.Name, res.KeptReason())
	m.Channels.Unbind(req.Name)
	if err := m.Registry.Remove(req.Name); err != nil {
		return res, err
	}
	m.forget(req.Name)

	if m.Surface != nil && !req.NoReport {
		m.Surface(ctx, req.Requester, m.report(req.Name, res))
	}
	return res, nil
}

// errNoCollectDenied refuses callers who must preserve the work.
func errNoCollectDenied() error {
	return fmt.Errorf("%w: ending this agent without collecting its work is not allowed", ErrDenied)
}

// report is what the requester of a kill is told of it.
func (m *Manager) report(name string, res KillResult) string {
	text := res.Summary()
	if res.WorkdirKept {
		text += "\nthe workdir was kept at " + m.Workdirs.Dir(name)
	}
	return text
}

// Summary says what a kill kept: its harvest, or that it kept nothing, as
// asked.
func (r KillResult) Summary() string {
	if r.NotCollected {
		return "ended without collecting: nothing it made was kept"
	}
	return r.Harvest.Summary()
}

// List returns every agent with its status flag, ordered by name.
func (m *Manager) List() []Status {
	th := registry.DefaultThresholds
	if m.Thresholds != nil {
		if t := m.Thresholds(); t != (registry.Thresholds{}) {
			th = t
		}
	}
	now := m.now()
	var out []Status
	for _, v := range m.Registry.Temps() {
		out = append(out, Status{
			Name: v.Profile.Name, User: v.Profile.User, Tags: v.Profile.Tags, Profile: v.Info.Profile, Channel: v.Info.Channel, Answers: v.Info.Answers, State: v.State,
			Flag: v.Flag(now, th), Created: v.Info.Created, LastActivity: v.LastActivity, Stale: v.Stale,
		})
	}
	return out
}

// requestedTags validates and deduplicates the complete requested tag set.
func requestedTags(asked []string) ([]string, error) {
	var out []string
	for _, tag := range asked {
		if tag == "" || strings.IndexFunc(tag, unicode.IsSpace) >= 0 {
			return nil, fmt.Errorf("%w: tag %q is empty or has white space", ErrBadRequest, tag)
		}
		if !slices.Contains(out, tag) {
			out = append(out, tag)
		}
	}
	return out, nil
}

// forget drops name's record once the agent is gone. A record that cannot be
// dropped is only logged: it names an agent with no session, so the next start
// harvests what is left of it, or drops it when nothing is (ADR-0093).
func (m *Manager) forget(name string) {
	if rec, ok := m.Book.get(name); ok && rec.Profile.ProvisionedLogin {
		if !rec.Cleanup {
			rec.Cleanup = true
			if err := m.Book.put(rec); err != nil {
				slog.Warn("could not record pending profile cleanup", "agent", name, "error", err)
				return
			}
		}
		if m.ReleaseLogin == nil {
			return
		}
		p := rec.Profile
		p.WorkspaceID, p.LoginOwner = rec.WorkspaceID, rec.LoginOwner
		if err := m.ReleaseLogin(p); err != nil {
			slog.Warn("private profile cleanup will be retried", "agent", name, "error", err)
			return
		}
	}
	if err := m.Book.drop(name); err != nil {
		slog.Warn("the record of an ended agent could not be dropped", "agent", name, "error", err)
		return
	}
	if m.Gone != nil {
		m.Gone(name)
	}
}

// Recorded reports whether name is an agent pao keeps a record of:
// one that exists, or that a restart can take back.
func (m *Manager) Recorded(name string) bool {
	_, ok := m.Book.get(name)
	return ok
}

// RecordedUser is the user of the agent pao keeps a record of under name,
// empty for a name with no record. It reads the record, so it answers before
// a restart has taken the agent back.
func (m *Manager) RecordedUser(name string) string {
	rec, _ := m.Book.get(name)
	return rec.Profile.User
}

// Retag keeps an agent's changed tags in its record, so a restart
// takes it back with the tags it carries now, never ones taken from it. It is
// called before the change applies: a change that cannot be kept is refused.
// A name with no record is left as it is.
func (m *Manager) Retag(name string, tags []string) error {
	return m.Book.retag(name, tags)
}

// Remode keeps an agent's new permission mode in its record, so a
// restart takes it back with it (ADR-0094 point 6).
func (m *Manager) Remode(name string, mode core.Mode) error {
	return m.Book.remode(name, mode)
}

// withProfileTag returns tags with the tag of the profile's name in it, once.
func withProfileTag(tags []string, profile string) []string {
	if slices.Contains(tags, profile) {
		return tags
	}
	return append(slices.Clone(tags), profile)
}

// launchTags are the tags a launch from profile is decided on: those
// requested, and the profile's own tag where the registry defines one, which
// the agent will carry and which then confers its bundle, so selecting a
// profile grants no authority the caller lacks.
func (m *Manager) launchTags(profile string, carried []string) []string {
	if m.Undefined != nil {
		if _, undefined := m.Undefined([]string{profile}); !undefined {
			return withProfileTag(carried, profile)
		}
	}
	return carried
}

// mayLaunch is whether who may launch an agent named name carrying authz (see
// launchTags). The caller holds every tag of authz; a person needs at least one
// (ADR-0160); an agent needs the access matrix to let it spawn such an agent.
// The gate asks again at the launch itself.
func (m *Manager) mayLaunch(who access.Subject, name string, authz []string) bool {
	if _, missing := (access.Holder{Policy: m.TagPolicy, Auth: m.Auth, Carries: m.Carries}).Unheld(who, access.Spawn, authz); missing {
		return false
	}
	switch who.Kind {
	case access.KindOperator:
		return true
	case access.KindPerson:
		return len(authz) > 0
	}
	return access.Allowed(m.Auth, who, access.Spawn, access.AgentResource(name, authz))
}

// Launchable is the profiles who may launch an agent from for themselves,
// with no name given: the decision Spawn makes on such a launch, so a list of
// the profiles a person may use offers none that Spawn would refuse them. A
// profile whose own tag is registered is decided with no tags added; one with
// none is offered while they hold a tag they could launch it with (ADR-0160).
// It loads the profiles once and decides on that load as LaunchableIn does;
// an error loading them is returned, not read as a refusal.
func (m *Manager) Launchable(who access.Subject) (func(profile string) bool, error) {
	if m.LaunchProfiles == nil {
		return func(string) bool { return false }, nil
	}
	set, err := m.LaunchProfiles()
	if err != nil {
		return nil, fmt.Errorf("load profiles: %w", err)
	}
	return m.LaunchableIn(who, set), nil
}

// LaunchableIn is Launchable decided on set, profiles already loaded: a
// caller that lists the profiles decides on the same load it lists, so the
// profile it shows is the one it authorized. A person's launch is decided on
// the tags they hold, never on a grant naming an agent (ADR-0160), so a
// person holding no tag is offered no profile, nor one a deny rule refuses
// their launch from, as Spawn checks deny rules for a person too. The
// operator is offered every profile in set: a deny rule is not checked for
// the operator here, so one on a profile still refuses the operator's launch
// at Spawn.
func (m *Manager) LaunchableIn(who access.Subject, set *launch.Set) func(profile string) bool {
	none := func(string) bool { return false }
	if set == nil {
		return none
	}
	if who.Kind == access.KindOperator {
		return func(profile string) bool { _, ok := set.Get(profile); return ok }
	}
	if who.Kind != access.KindPerson {
		return none
	}
	user, err := m.userFor(SpawnRequest{Requester: who})
	if err != nil {
		return none
	}
	return func(profile string) bool {
		rec, ok := set.Get(profile)
		if !ok || rec.ShareLogin {
			return false
		}
		name, err := generateName(rec.Name)
		if err != nil {
			return false
		}
		authz := m.launchTags(rec.Name, nil)
		if len(authz) == 0 {
			// a profile with no registered tag of its own needs a tag
			// from the person launching it (ADR-0160): it is offered
			// while they hold one Spawn would take from them for it
			return m.holdsALaunchTag(who, user, rec.Name, name)
		}
		if !m.mayLaunch(who, name, authz) {
			return false
		}
		if _, blocked := m.TagPolicy.Restricted(user, withProfileTag(nil, rec.Name)); blocked {
			return false
		}
		return m.deniedLaunch(launchDetail(rec.Name, name, nil)) == nil
	}
}

// holdsALaunchTag is whether the person who holds a tag they could name on a
// launch from profile of the agent named name, as Spawn decides it: their
// record lists it, it is defined in the node configuration, it gives no auto
// or skip mode, it lets them launch the agent, it is not one only an admin
// owner may carry, and no deny rule refuses the launch carrying it. An admin
// holds every tag, so the candidates are the tags the node defines, each put
// to the same checks: with none defined, or none Spawn would take, an admin
// is offered no profile without a tag of its own either. Where every tag is
// defined (Undefined is nil), an admin can always name one, unless a deny
// rule refuses every launch from profile.
func (m *Manager) holdsALaunchTag(who access.Subject, user, profile, name string) bool {
	if who.Kind != access.KindPerson || m.TagPolicy.Person == nil {
		return false
	}
	admin, tags := m.TagPolicy.Person(who.Name)
	if admin {
		if m.Undefined == nil {
			return m.deniedLaunch(launchDetail(profile, name, nil)) == nil
		}
		tags = nil
		if m.Defined != nil {
			tags = m.Defined()
		}
	}
	return slices.ContainsFunc(tags, func(tag string) bool {
		req := []string{tag}
		if _, err := requestedTags(req); err != nil {
			return false
		}
		if m.Undefined != nil {
			if _, undefined := m.Undefined(req); undefined {
				return false
			}
		}
		if m.Loosens != nil {
			if _, loosens := m.Loosens(req); loosens {
				return false
			}
		}
		if !m.mayLaunch(who, name, m.launchTags(profile, req)) {
			return false
		}
		if _, blocked := m.TagPolicy.Restricted(user, withProfileTag(req, profile)); blocked {
			return false
		}
		return m.deniedLaunch(launchDetail(profile, name, req)) == nil
	})
}

// Serialize the count and registration across launches with different names.
// Recovery restores existing reservations independently of a lowered limit.
func (m *Manager) registerLaunch(p core.Profile, info registry.TempInfo) error {
	m.admission.Lock()
	defer m.admission.Unlock()
	if m.MaxAgents != nil {
		if limit := m.MaxAgents(p.Account); limit > 0 {
			var used uint
			var stopped []string
			for _, v := range m.Registry.All() {
				if v.Profile.Account != p.Account {
					continue
				}
				used++
				if v.State == core.Stopped {
					stopped = append(stopped, v.Profile.Name)
				}
			}
			if used >= limit {
				detail := ""
				if len(stopped) > 0 {
					detail = " (stopped agents: " + strings.Join(stopped, ", ") + ")"
				}
				return fmt.Errorf("%w: account %q is at its agent limit%s", core.ErrUnavailable, p.Account, detail)
			}
		}
	}
	return m.Registry.AddTemp(p, info)
}
