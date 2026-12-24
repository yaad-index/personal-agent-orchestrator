// Package daemon wires pao's node together: the registry, the control plane
// over tmux, the router, the message store, the communication layer, the local
// channel, and a mirror that follows each running agent's transcript and sends
// what the agent says to the human (ADR-0001, ADR-0007, ADR-0008, ADR-0009).
package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	ossignal "os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agenthandle"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agenttoken"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	backends "github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/budget"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/compact"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/defaultagent"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/hostexec"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mesh"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mesh/directory"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mesh/transport"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
	"github.com/yaad-index/personal-agent-orchestrator/internal/msgstore"
	"github.com/yaad-index/personal-agent-orchestrator/internal/notice"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/recipe"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/rejected"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
	"github.com/yaad-index/personal-agent-orchestrator/internal/runsecret"
	"github.com/yaad-index/personal-agent-orchestrator/internal/speech"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
	"github.com/yaad-index/personal-agent-orchestrator/internal/webui"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

// readers maps a profile's transcript format to its reader: each backend
// adapter's own (ADR-0011, ADR-0077).
var readers = backends.Table().TranscriptReaders()

// A running node uses the same adapter table for adoption, live output
// and replay. Standalone components default to the compiled readers.
type transcriptReaders map[string]core.TranscriptReader

func (r transcriptReaders) lookup(format string) (core.TranscriptReader, bool) {
	if r == nil {
		r = readers
	}
	rd, ok := r[format]
	return rd, ok
}

// keptDirs are the directories a backend keeps for itself inside a working
// directory, never read out to a person (ADR-0052).
var keptDirs = backends.Table().KeptDirs()

// Options tune a Run; the zero value is the production configuration.
type Options struct {
	// Listener, when set, replaces listening on the configured address.
	Listener net.Listener
	// MirrorPoll is how often transcripts are checked for growth.
	MirrorPoll time.Duration
	// NoticeProbe is the least time between two looks for the conditions
	// listing the notices finds by looking; zero is probeEvery, and a
	// negative one looks at every listing.
	NoticeProbe time.Duration
	// PollInterval is how often startup checks for readiness.
	PollInterval time.Duration
	// PromptSettle is how long a start-up question must be shown before it is
	// answered; zero is control.DefaultSettle.
	PromptSettle time.Duration
	// MenuWatch is how often a running agent's pane is looked at for a menu,
	// and MenuStall how long the agent must have been quiet first (ADR-0067
	// point 4). Zero means DefaultMenuWatch and DefaultMenuStall.
	MenuWatch, MenuStall time.Duration
	// CompactEvery is how often an agent with a compact policy has its usage
	// looked at, CompactQuiet how long it must have been quiet to be idle, and
	// CompactPrep and CompactWait how long its prep turn and its compaction
	// are waited for (ADR-0069). Zero means compact.DefaultEvery,
	// DefaultCompactQuiet, compact.DefaultPrepTimeout and
	// compact.DefaultCompactTimeout.
	CompactEvery, CompactQuiet, CompactPrep, CompactWait time.Duration
	// SkillsEvery is how often the running agents' skills are delivered
	// again, so a change to a source reaches them (ADR-0070 point 6). Zero
	// means DefaultSkillsEvery.
	SkillsEvery time.Duration
	// DispatchEvery is how often open tasks are dispatched; zero is every 5s.
	DispatchEvery time.Duration
	// TriggerEvery is how often the triggers' schedules are checked; zero is
	// once a minute (ADR-0060 point 2).
	TriggerEvery time.Duration
	// Home is the node user's home, where its agents' backends keep their own
	// files: an account login's agents may hold no other credential there
	// (ADR-0111). Empty is this user's.
	Home string
	// BudgetReader builds a metered account's reader; nil builds the reader the
	// account's config names.
	BudgetReader func(config.Account) (budget.Reader, error)
	// MeshListener, when set, replaces listening on the configured mesh address.
	MeshListener net.Listener
	// Authorizer is the access seam every surface asks. Nil means the access
	// matrix read from the grants in the state directory.
	Authorizer access.Authorizer
	// Adapters is the table of channel adapters to build configured channels from.
	// Nil means the adapters compiled into this build.
	Adapters adapter.Table
	// Self is the pao binary an agent's pane runs to sandbox it behind the
	// egress plane (ADR-0049). Empty means the node cannot sandbox: it starts
	// only a configured agent whose own file sets unconfined.
	Self string
	// Unsandboxed runs every agent outside the sandbox. It is for pao's own
	// tests, which have no pao binary to sandbox with; pao never sets it.
	Unsandboxed bool
	// ConfigPath is the orchestrator config the node was loaded from. Set, the
	// management UI may change the channels of the file pao manages beside it
	// (ADR-0055); empty, it shows and changes none.
	ConfigPath string
	// StartEnv looks a variable up in the environment pao was started with,
	// which a restart starts with again. It tells the UI whether a channel's
	// credential would resolve (ADR-0057 point 4). Nil reads the current one.
	StartEnv func(string) (string, bool)
	// ExecSSH is the ssh binary the exec tool's runs use (ADR-0064). Empty
	// means ssh on PATH.
	ExecSSH string
}

// Run serves the node until ctx is done. token is the local channel's bearer
// token.
func Run(ctx context.Context, cfg *config.Config, token string, opts Options) error {
	return run(ctx, cfg, token, opts, backends.Table())
}

func run(ctx context.Context, cfg *config.Config, token string, opts Options, drivers backend.Table) error {
	// A restart asked from the management UI stops the node as a signal does:
	// everything the node runs is under this context.
	ctx, stopRun := context.WithCancel(ctx)
	defer stopRun()
	// The configuration in effect, which a reload replaces (ADR-0120).
	live := config.NewLive(cfg)
	orch := orchestrator(live.Orchestrator)
	// defaultTools are the node's default tools in effect, which a launch and
	// the UI apply where a profile gives none of its own.
	defaultTools := func() core.Tools { return orch().ProfileDefaults.Tools }
	// level is the node's default output level in effect, and notifyLabel
	// what marks pao's own notices to an agent.
	level := func() int { return orch().Level }
	notifyLabel := func() string { return cmp.Or(orch().NotifyLabel, config.DefaultNotifyLabel) }
	// Agents run under a tmux server this process starts, and a session inherits
	// the server's environment. The operator's token must not be in it: an agent
	// could otherwise read it from its own environment and speak as the operator.
	// This keeps it out of what agents inherit; it does not make it unreadable
	// to another process of the same user.
	if name := cfg.Orchestrator.TokenEnv; name != "" {
		_ = os.Unsetenv(name)
	}
	// A secret held in a variable is read once and taken out of the environment
	// for the same reason, so no agent inherits it; only the run that names it is
	// given it, as a file (ADR-0036 point 3), or the server or channel it is
	// bound to.
	secretValues := map[string]string{}
	for _, sec := range cfg.Orchestrator.Secrets {
		if sec.Env != "" {
			secretValues[sec.Name] = os.Getenv(sec.Env)
		}
	}
	for _, sec := range cfg.Orchestrator.Secrets {
		if sec.Env != "" {
			_ = os.Unsetenv(sec.Env)
		}
	}
	// A channel's credential likewise: read once, from its variable or through
	// the secret it names (ADR-0057 point 2), and taken out of the environment.
	creds := providerCredentials(cfg.Orchestrator, secretValues)
	// An upstream MCP server's credential likewise: pao presents it, no agent
	// ever holds it (ADR-0024 point 2). A server's secret is read each time pao
	// connects to it (ADR-0053 point 2).
	var upstreams []*upstream.Server
	for _, u := range cfg.Orchestrator.MCPUpstreams {
		upstreams = append(upstreams, upstreamServer(u, cfg.Orchestrator, secretValues))
	}
	for _, u := range cfg.Orchestrator.MCPUpstreams {
		if u.CredentialEnv != "" {
			_ = os.Unsetenv(u.CredentialEnv)
		}
	}
	proxy := upstream.NewCatalog(upstreams...)
	defer func() { _ = proxy.Close() }()
	// A per-agent upstream is told each agent by a handle kept in pao's state,
	// never reused (ADR-0100 point 4); what it keeps for an agent that is gone
	// is dropped at pao's asking (point 5).
	handles, err := agenthandle.Load(filepath.Join(cfg.Orchestrator.StateDir, "agent-handles.json"))
	if err != nil {
		return err
	}
	proxy.Handles = handles.Handle
	formats := drivers.TranscriptReaders()
	retirer := &agenthandle.Retirer{Ledger: handles, Upstreams: proxy}
	if err := checkTranscripts(cfg, formats); err != nil {
		return err
	}

	reg := registry.New()
	configured := configuredIn(reg)
	for _, p := range cfg.Profiles {
		if err := reg.Add(p); err != nil {
			return err
		}
	}

	if err := os.MkdirAll(cfg.Orchestrator.StateDir, 0o700); err != nil {
		return err
	}
	if err := conferralGate(cfg); err != nil {
		return err
	}
	// A node that kept messages has run before; it is what an upgrade starts from.
	ranBefore := exists(filepath.Join(cfg.Orchestrator.StateDir, "messages.db"))
	store, err := msgstore.Open(filepath.Join(cfg.Orchestrator.StateDir, "messages.db"), cfg.Orchestrator.MessageWindow)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()

	rejects, err := rejected.Open(filepath.Join(cfg.Orchestrator.StateDir, "rejected.db"), rejected.Options{})
	if err != nil {
		return err
	}
	defer func() { _ = rejects.Close() }()
	ids, err := identity.Open(filepath.Join(cfg.Orchestrator.StateDir, "identity.db"))
	if err != nil {
		return err
	}
	defer func() { _ = ids.Close() }()
	if err := rekeyIdentity(ids, cfg.Orchestrator); err != nil {
		return err
	}
	if err := ensureOwner(ids, cfg.Orchestrator.Owner); err != nil {
		return err
	}
	warnUnknownOwners(ids, cfg.Orchestrator.Channels)
	if err := checkOwnerTags(ids, cfg.Profiles); err != nil {
		return err
	}
	warnSkillProblems(ids, cfg.Orchestrator, cfg.Profiles)
	defaults, err := defaultagent.Open(filepath.Join(cfg.Orchestrator.StateDir, defaultsFile))
	if err != nil {
		return err
	}
	grantStore, err := grants.Open(filepath.Join(cfg.Orchestrator.StateDir, grantsFile))
	if err != nil {
		return err
	}
	if err := seedOperator(grantStore, ranBefore, cfg.Profiles, cfg.Orchestrator.RecipesDir); err != nil {
		return err
	}
	// runOf finds the task a one-off works, once the tasks exist.
	var runOf atomic.Pointer[func(agent string) (task.Task, bool)]
	carried := carriedTags(reg, func(agent string) (task.Task, bool) {
		if f := runOf.Load(); f != nil {
			return (*f)(agent)
		}
		return task.Task{}, false
	})
	auth := opts.Authorizer
	if auth == nil {
		auth = access.Matrix{Grants: grantStore, Carries: carried, Launched: launchedBy(reg)}
	}

	// notices are the conditions the operator must know of, shown in the
	// management UI until dismissed.
	notices := notice.New(nil)

	// prompts holds the menu questions put to the operator; it is made with
	// the gate's notifier once the channel layer exists.
	var prompts *prompt.Pending
	var ctlOpts []control.Option
	if opts.PromptSettle > 0 {
		ctlOpts = append(ctlOpts, control.WithSettle(opts.PromptSettle))
	}
	if opts.PollInterval > 0 {
		ctlOpts = append(ctlOpts, control.WithPollInterval(opts.PollInterval))
	}
	// pao's sockets are in a directory of their own, which a confined agent
	// keeps in sight whole: a socket made again when pao restarts is then
	// still the one it reaches, where a socket kept alone would stay the old
	// one. Their former places are links to them, for an agent from before.
	sockDir := filepath.Join(cfg.Orchestrator.StateDir, socketsDir)
	gateSock := filepath.Join(sockDir, "gate.sock")
	// An agent calls pao as itself with a token minted when its session starts
	// and revoked when the session ends; the MCP address is filled in once the
	// node is listening.
	tokens := agenttoken.New()
	// The token reaches the session through a file only the node user can read,
	// never a command line, which any local user can read. A session that
	// outlived the last run of pao still holds its token (ADR-0051 point 3).
	tokenFiles := agentTokenFiles{dir: filepath.Join(cfg.Orchestrator.StateDir, "agent-tokens")}
	if err := tokenFiles.prepare(); err != nil {
		return fmt.Errorf("agent tokens: %w", err)
	}
	var mcpURL atomic.Pointer[string]
	exe, home, err := launchPlaces()
	if err != nil {
		return err
	}
	launch := launchFor(live, exe, home)
	// The MCP server is made after the control plane, which it asks whether an
	// agent is alive. What it keeps for an agent is let go when the agent's
	// session ends.
	var mcpServers atomic.Pointer[mcpsrv.Server]
	forgetMCP := func(agent string) {
		if s := mcpServers.Load(); s != nil {
			s.Forget(access.Agent(agent))
		}
	}
	// A secret that names no hosts is given as a file to each agent that
	// carries one of its tags, while it does (ADR-0109 point 1); at start no
	// session is under way, so whatever is left is swept.
	secrets := &runsecret.Store{Dir: filepath.Join(cfg.Orchestrator.StateDir, "run-secrets"), Resolve: resolveSecret(cfg.Orchestrator, secretValues)}
	if err := secrets.Sweep(); err != nil {
		return fmt.Errorf("sweep run secrets: %w", err)
	}
	fileSecrets := fileSecretsOf(cfg.Orchestrator)
	// Every task-agent runs behind the egress plane where the node can confine
	// it (ADR-0049); pao's MCP is also served on a socket, so a confined agent
	// reaches it through its own network's forward.
	mcpSock := filepath.Join(sockDir, "mcp.sock")
	egressPl := newEgressPlane(cfg.Orchestrator, opts.Self, secretValues, sockDir, mcpSock, drivers.Pass)
	logins := accountLogins{o: cfg.Orchestrator, home: opts.Home}
	if logins.home == "" {
		logins.home, _ = os.UserHomeDir()
	}
	egressPl.login, egressPl.direct = logins.rule, logins.directHosts
	// An account login delivered directly reaches its agent as the session's
	// agent token does: through a file only the node user reads, read into the
	// agent's environment before it starts (ADR-0111 point 3).
	loginFiles := agentTokenFiles{dir: filepath.Join(cfg.Orchestrator.StateDir, "agent-logins")}
	if err := loginFiles.prepare(); err != nil {
		return fmt.Errorf("agent logins: %w", err)
	}
	loginValue := egressSecret(cfg.Orchestrator, secretValues)
	// An agent in auto or skip mode runs confined too, with none of pao's home but
	// what is bound back (ADR-0097).
	// A secret with tags is put into an agent's calls only while the agent
	// carries one of them, read at each request (ADR-0109).
	egressPl.drv.Carries = carried
	egressPl.drv.SSHHosts = sshHostsIn(orch, carried)
	egressPl.home, _ = os.UserHomeDir()
	egressPl.binds = func(p core.Profile) (rw, ro []string) { return drivers.HomeBinds(p, egressPl.home) }
	egressPl.kept = keptDirs
	egressPl.mode = modeOf(reg, orch)
	egressPl.ssh = sshOf(orch, opts.Self)
	egressPl.mounts = newTagMounts(orch)
	egressPl.hides = func(p core.Profile) []string { return drivers.HomeHides(p, egressPl.home) }
	egressPl.unconfined = drivers.CheckUnconfined
	egressPl.off = opts.Unsandboxed
	egressPl.noteUnconfined = func(agent string, unconfined bool) {
		if !unconfined {
			notices.Clear(noticeUnconfined + agent)
			return
		}
		notices.Raise(noticeUnconfined+agent, fmt.Sprintf("Agent %s runs outside the sandbox, as its file sets unconfined: true: it sees pao's home and the node's whole network.", agent))
	}
	if err := egressPl.sweep(); err != nil {
		return fmt.Errorf("sweep egress state: %w", err)
	}
	switch {
	case egressPl.off:
		slog.Warn("every agent runs outside the sandbox")
		notices.Raise(noticeEgress, "Every agent of this node runs outside the sandbox: each sees pao's home and the node's whole network, and an agent in auto or skip mode is asked as in ask mode.")
	case egressPl.why != nil:
		slog.Warn("this node cannot sandbox, so only a configured agent whose file sets unconfined is started", "reason", egressPl.why)
		notices.Raise(noticeEgress, fmt.Sprintf("This node cannot sandbox (%v), so it starts only a configured agent whose own file sets unconfined: true, and no other agent, temporary agent or task one-off. Run pao where it can sandbox, which needs unprivileged user namespaces, to start them.", egressPl.why))
	}
	// Launch, adoption and delivery must check the same effective exclusions.
	backendReady := func(p core.Profile) bool {
		if checkAssignedHome(p, false) != nil {
			return false
		}
		l := launch().For(p)
		ms, memory, known := egressPl.heldMounts(p.Name)
		if !known {
			o := orch()
			var err error
			memory, err = o.MemoryFolder(p.Tags)
			if err != nil {
				return false
			}
			ms = o.Mounts(p.Tags)
		}
		if memoryLaunch(&l, p, ms, memory) != nil {
			return false
		}
		if p.Provisioned {
			l.PolicyMounted = egressPl.policyCheck(p.Name)
		}
		return drivers.Ready(p.WithToolDefaults(defaultTools()), l)
	}
	ctlOpts = append(ctlOpts,
		control.WithEnv(func(agent string) []string {
			if err := tokenFiles.write(agent, tokens.Mint(agent)); err != nil {
				slog.Error("could not hand an agent its token; its calls to pao will be refused", "agent", agent, "error", err)
				notices.Raise(noticeAgentToken+agent, fmt.Sprintf("Agent %q could not be handed its token as it started, so its calls to pao are refused until it starts again: %v", agent, err))
			} else {
				notices.Clear(noticeAgentToken + agent)
			}
			env := []string{"PAO_AGENT=" + agent, "PAO_GATE_SOCKET=" + gateSock}
			if u := mcpURL.Load(); u != nil {
				env = append(env, backend.EnvMCPURL+"="+*u)
			}
			// Where each file-held secret is, there or not: whether it is
			// follows the agent's tags, with no relaunch (ADR-0109).
			return append(env, secrets.Env(agent, fileSecrets.names())...)
		}),
		control.WithCommand(func(p core.Profile) (string, []string, error) {
			// The node's profile defaults apply to every agent, a temporary one's
			// included, where its profile does not give its own (#179).
			p = p.WithToolDefaults(defaultTools())
			l := launch().For(p)
			if u := mcpURL.Load(); u != nil {
				l.MCPURL = *u
			}
			// Its tags give it one memory folder at most, or it does not start
			// (ADR-0116 points 2 and 4).
			o := orch()
			memory, err := o.MemoryFolder(p.Tags)
			if err != nil {
				return "", nil, err
			}
			if err := memoryLaunch(&l, p, o.Mounts(p.Tags), memory); err != nil {
				return "", nil, err
			}
			// An agent given its account's login at the proxy holds no other
			// credential, or it does not start (ADR-0111).
			login, err := logins.check(p)
			if err != nil {
				return "", nil, err
			}
			l.Login = login
			s, err := drivers.Command(p, l)
			if err != nil {
				return "", nil, err
			}
			// Its secrets' directory is made before its confinement keeps it,
			// and filled for the tags it carries now.
			if err := secrets.Open(p.Name); err != nil {
				return "", nil, fmt.Errorf("run secrets: %w", err)
			}
			if err := secrets.Sync(p.Name, fileSecrets.granted(carried(p.Name))); err != nil {
				slog.Warn("an agent's file-held secrets could not all be put in place", "agent", p.Name, "error", err)
			}
			command, env, err := egressPl.wrapStart(p, s)
			if err != nil {
				return "", nil, err
			}
			if secret, envName, _, ok := logins.direct(p); ok {
				v, err := loginValue(secret)
				if err != nil {
					return "", nil, fmt.Errorf("account %q's login: %w", p.Account, err)
				}
				if err := loginFiles.write(p.Name, strings.TrimSpace(string(v))); err != nil {
					return "", nil, fmt.Errorf("account %q's login could not be handed to agent %q: %w", p.Account, p.Name, err)
				}
				command = loginFiles.loadAs(envName, p.Name, command)
			}
			return tokenFiles.load(p.Name, command), append(env, "PAO_SESSION_LABEL="+sessionLabel(p)), nil
		}),
		// A backend's start-up question, such as whether to trust the working
		// directory, is answered for an agent the operator configured,
		// whose workdir is the operator's own, and for a temporary agent, whose
		// workdir's settings its adapter shuts out (ADR-0033). Any other agent's
		// question is left for a person.
		// A menu no prompt answers is put to the operator (ADR-0067 point 3),
		// through the registry made with the gate's notifier below.
		control.WithReady(backendReady),
		control.WithAsk(func(ctx context.Context, q prompt.Question) error { return prompts.Ask(ctx, q) }),
		control.WithPrompts(func(p core.Profile) []control.Prompt {
			if !configured(p.Name) && !p.Provisioned {
				return nil
			}
			var out []control.Prompt
			for _, q := range drivers.Prompts(p) {
				out = append(out, control.Prompt{About: q.About, Pattern: q.Pattern, Keys: q.Keys, Tries: q.Tries})
			}
			// then what the template knows of its backend's menus (ADR-0065
			// point 15), each checked when the configuration was loaded
			for _, q := range p.Prompts {
				re, err := regexp.Compile(q.Match)
				if err != nil {
					slog.Warn("a template's start-up prompt does not compile, so it is not answered", "agent", p.Name, "prompt", q.About, "error", err)
					continue
				}
				out = append(out, control.Prompt{About: q.About, Pattern: re, Keys: q.Keys, Tries: q.Tries})
			}
			return out
		}),
		control.WithOnStop(func(agent string) {
			tokens.Revoke(agent)
			if err := tokenFiles.remove(agent); err != nil {
				slog.Warn("could not remove an agent's token", "agent", agent, "error", err)
			}
			if err := loginFiles.remove(agent); err != nil {
				slog.Warn("could not remove an agent's login", "agent", agent, "error", err)
			}
			forgetMCP(agent)
			retirer.Stopped(agent)
			if err := secrets.Wipe(agent); err != nil {
				slog.Warn("could not wipe an agent's run secrets", "agent", agent, "error", err)
			}
			if err := egressPl.stop(agent); err != nil {
				slog.Warn("could not close an agent's egress", "agent", agent, "error", err)
			}
		}))
	term := tmux.New(tmux.WithSocket(cfg.Orchestrator.TmuxSocket))
	plane := control.New(term, append(ctlOpts, control.WithMessagePrefix(cfg.Orchestrator.MessagePrefix))...)

	reuse := func(ctx context.Context, p core.Profile) error {
		label, err := term.SessionLabel(ctx, p.Name)
		if err != nil {
			return fmt.Errorf("check session for %q: %w", p.Name, err)
		}
		if label != "" && label != sessionLabel(p) {
			return fmt.Errorf("agent %q has a session from a different profile, stop it before starting this one", p.Name)
		}
		return nil
	}
	node := &nodeRuntime{Plane: plane, sessions: term.Sessions, reuse: func(ctx context.Context, p core.Profile) error {
		exists, err := term.HasSession(ctx, p.Name)
		if err != nil || !exists {
			return err
		}
		if err := checkAssignedHome(p, false); err != nil {
			return fmt.Errorf("check session home for %q: %w", p.Name, err)
		}
		return reuse(ctx, p)
	}}
	var rt core.AgentRuntime = node
	router := route.New(reg, rt, rt)
	layer := comm.New(store, router)
	// made before any agent is launched, so the plane's ask always finds it
	prompts = prompt.NewPending(gateNotifier{layer: layer})
	prompts.OnSettled(answeredAt(reg, time.Now))
	// The agents' log channels, as their profiles name them now.
	logChannels := logChannelsOf(reg, cfg.Orchestrator.Channels)
	layer.SetLogChannels(logChannels)
	// The layer routes by the defaults that belong to their channel's owner.
	defaultsCtl := newDefaultsAPI(defaults, cfg.Orchestrator.Channels, router.Resolve)
	defaultsCtl.logs = logChannels
	defaultsCtl.by, defaultsCtl.auth = ownersOf(cfg).operatorSurface(), auth
	layer.SetDefaults(defaultsCtl)
	layer.SetOperatorAccess(func(p core.Profile) bool {
		return access.Allowed(auth, access.Operator, access.Route, access.AgentResource(p.Name, p.Tags))
	})
	// A channel's owner who is not the operator reaches what they are granted
	// (ADR-0128 point 2, ADR-0012 point 1), and the node's own channel is its
	// owner's (ADR-0078).
	layer.SetPersonAccess(func(person string, p core.Profile) bool {
		return access.Allowed(auth, access.Person(person), access.Route, access.AgentResource(p.Name, p.Tags))
	})
	layer.SetLocalPerson(cfg.Orchestrator.Owner)
	node.layer = layer
	// A host that refuses a secret pao put in is told to the operator, an
	// account's expired login among them (ADR-0111 point 6).
	tellOperators := func(text string) {
		if _, err := layer.NotifyOperators(ctx, core.Message{Sender: "pao", Text: text}); err != nil {
			slog.Warn("could not tell the operator", "error", err)
		}
	}
	egressPl.drv.Answered = (&refusals{o: cfg.Orchestrator, tell: tellOperators}).answered
	// An agent's skills are delivered as it starts and kept current while it
	// runs (ADR-0070 points 4 to 7).
	skillsRef := newSkillRefresher(skillDeliverer{o: orch, ids: ids, held: egressPl.heldMounts}, reg, cmp.Or(opts.SkillsEvery, DefaultSkillsEvery),
		func(ctx context.Context, text string) {
			if _, err := layer.NotifyOperators(ctx, core.Message{Sender: "pao", Text: text}); err != nil {
				slog.Warn("could not tell the operator of an agent's skills", "error", err, "text", text)
			}
		},
		func(ctx context.Context, agent, text string) error {
			p, state, ok := reg.Lookup(agent)
			if !ok || state != core.Running {
				return fmt.Errorf("agent %q is not running", agent)
			}
			for _, r := range router.Deliver(ctx, []core.Profile{p}, core.Message{Sender: "pao", Text: notifyLabel() + " " + text}) {
				if r.Err != nil {
					return r.Err
				}
			}
			return nil
		})
	skillsRef.notices = notices
	node.skills = skillsRef.atStart
	output := &followers{
		formats: formats,
		ctx:     ctx,
		layer:   layer,
		reg:     reg,
		level:   level,
		poll:    opts.MirrorPoll,
		seen:    make(map[string]context.CancelFunc),
		views:   newViews(),
		gauge:   &compact.Gauge{},
		// A stopped or killed agent's skills state goes, so one-offs do not
		// pile up; its next start delivers afresh.
		forget: skillsRef.forget,
	}
	defer output.shutdown()
	node.output = output
	// The node's profiles, read and written from the management UI (ADR-0047
	// point 2); a profile saved while its agent runs is applied when it stops.
	var profiles *profileFiles
	if cfg.Orchestrator.ProfilesDir != "" {
		profiles = newProfileFiles(cfg.Orchestrator.AgentsDir, cfg.Orchestrator.ProfilesDir, cfg.Orchestrator, reg, savedProfileCheck(reg, cfg.Orchestrator, ids))
	}
	life := lifecycle{router: router, plane: rt, reg: reg, follow: rt.Output(), profiles: profiles}
	// A running agent that has gone quiet is watched for a menu (ADR-0067
	// point 4), for as long as it is followed.
	menuWatch, menuStall := opts.MenuWatch, opts.MenuStall
	if menuWatch <= 0 {
		menuWatch = DefaultMenuWatch
	}
	if menuStall <= 0 {
		menuStall = DefaultMenuStall
	}
	output.watch = func(ctx context.Context, p core.Profile) {
		stalled := func() bool {
			if _, state, ok := reg.Lookup(p.Name); !ok || state != core.Running {
				return false
			}
			at, ok := reg.LastActive(p.Name)
			return ok && time.Since(at) >= menuStall
		}
		rt.WatchMenus(ctx, p, menuWatch, stalled, func(ctx context.Context) error { return life.stop(ctx, p) })
	}
	saved, err := loadSavedStreams(filepath.Join(cfg.Orchestrator.StateDir, "streams.json"))
	if err != nil {
		return err
	}
	streams := &streamControl{
		formats: formats,
		layer:   layer, reg: reg, views: output.views, level: cfg.Orchestrator.Level, saved: saved,
		owners: func() *owners { o := ownersOf(cfg); return &o }(),
		send: func(ctx context.Context, agent string, m core.Message) error {
			_, err := layer.Send(ctx, agent, m)
			return err
		},
	}

	// The exec tool (ADR-0074) is pao's own, offered by tag as an upstream
	// server's tools are.
	offered := offeredTools(cfg.Orchestrator)
	// A tag's danger groups join the node's in the gate below, not its rules
	// here (ADR-0114).
	policy, err := gate.LoadPolicy(filepath.Join(cfg.Orchestrator.StateDir, "policy.json"), mcpsrv.GateRules(mcpsrv.DefaultServerName, offered...)...)
	if err != nil {
		return err
	}
	for _, r := range policy.Dropped {
		// The per-grant exec tools are gone (ADR-0074 point 5): what was
		// remembered for one is asked again, and remembered on its host.
		slog.Warn("dropped a remembered approval for a removed exec tool", "tool", r.Tool, "match", r.Match, "command", r.Command)
	}
	// A run's key and host keys live in a directory of its own for the run
	// alone; at start no run is under way, so whatever is left is swept.
	runner := &hostexec.Runner{
		SSH:  opts.ExecSSH,
		Dir:  filepath.Join(cfg.Orchestrator.StateDir, "exec"),
		Live: execCaps(live),
	}
	if err := runner.Sweep(); err != nil {
		return fmt.Errorf("sweep exec runs: %w", err)
	}
	pending := gate.NewPending(gateNotifier{layer: layer})
	pending.OnSettled(answeredAt(reg, time.Now))
	decider := &gateDecider{pending: pending}
	// An agent with a compact policy is watched beside its menus, and
	// prepared and compacted at its policy's moments (ADR-0069).
	compactor := &compact.Compactor{
		Env: compactEnv{
			gauge: output.gauge, reg: reg, gates: pending, menus: prompts, plane: rt, router: router,
			label: notifyLabel,
			quiet: cmp.Or(opts.CompactQuiet, DefaultCompactQuiet), now: time.Now,
		},
		Log: compactLog(ctx, layer, output.views, level),
		Tell: func(agent, text string) {
			if _, err := layer.NotifyOperators(ctx, core.Message{Sender: "pao", Text: text}); err != nil {
				slog.Warn("could not tell the operator a compaction did not complete", "agent", agent, "error", err)
			}
		},
		Every: opts.CompactEvery, PrepTimeout: opts.CompactPrep, CompactTimeout: opts.CompactWait,
	}
	output.watch = alongside(output.watch, compactor.Watch)
	// The task an agent runs is known once the task service is; the scopes
	// read it only when a call is made.
	var taskTags func(agent string) ([]string, bool)
	link := &standingLink{}
	versions := perConfig(live, versionParts{reg: reg, auth: auth, inEffect: egressPl.modeInEffect, standing: link, secrets: secretValues,
		taskTags: func(agent string) ([]string, bool) {
			if taskTags == nil {
				return nil, false
			}
			return taskTags(agent)
		}}.of)
	// An agent's own files, in its working directory and its inbox, are its
	// own (ADR-0085, ADR-0086).
	owned := ownedFiles{roots: agentRoots(reg, filepath.Join(cfg.Orchestrator.StateDir, inboxDir)), kept: keptDirs, fences: paoPlaces(cfg.Orchestrator, opts.ConfigPath, ids),
		workdir: func(agent string) string { p, _, _ := reg.Lookup(agent); return p.Workdir }}
	gt := &gate.Gate{Policy: policy, Asker: pending, Live: func() gate.Settings { return versions().gate },
		Owned: owned,
		Mode:  egressPl.modeInEffect(modeOf(reg, orch)), Rejudged: rejudged(mcpsrv.DefaultServerName)}
	// An upstream's confirmation forms are put to the operator as the gate's
	// questions, for this once alone (ADR-0103).
	for _, u := range upstreams {
		u.WithForms(formConfirmer{gate: gt})
	}
	gateLn, err := gate.Listen(gateSock)
	if err != nil {
		return err
	}
	if err := linkSocket(gateSock, filepath.Join(cfg.Orchestrator.StateDir, "gate.sock")); err != nil {
		return err
	}
	// The gate socket also takes the limits agents' status lines report
	// (ADR-0110), registered once the budget book exists, before it serves.
	gateMux := http.NewServeMux()
	gateMux.Handle("/", (&gate.Server{Gate: gt}).Handler())
	gateSrv := &http.Server{Handler: gateMux, ReadHeaderTimeout: 10 * time.Second}

	harvests := harvest.New(filepath.Join(cfg.Orchestrator.StateDir, "harvest"), auth)
	check := tempProfileCheck(orch)
	mgr := &temp.Manager{
		Loosens:  loosens(orch),
		Registry: reg, Plane: rt, Starter: router, Channels: bindings{layer, output.views, saved},
		Workdirs: &workdir.Provisioner{Root: filepath.Join(cfg.Orchestrator.StateDir, "temp")},
		Sessions: rt.Sessions,
		Harvests: harvests, Auth: auth, Carries: carried,
		Recipes: func() (*recipe.Set, error) {
			o := orch()
			set, err := loadRecipes(o)
			noteRecipes(notices, o.RecipesDir, set, err)
			return set, err
		},
		Locate: locate, Check: check, Gate: gt, Follow: rt.Output(),
		NodeOwner: func() string { return cfg.Orchestrator.Owner }, Person: isPerson(ids),
		Answer:  defaultsCtl,
		Surface: surface(layer, router),
		// A one-off's exec runs end before its workdir is harvested, each
		// keeping its output there (ADR-0064 point 7).
		EndRuns: func(ctx context.Context, agent string) {
			if s := mcpServers.Load(); s != nil {
				ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				defer cancel()
				s.EndRuns(ctx, access.Agent(agent))
			}
		},
		Thresholds: tempThresholds(orch),
		Gone:       retirer.Gone,
	}
	// Each temporary agent is kept on record while it exists, so a restart
	// takes it back as it does a configured agent (ADR-0093).
	if mgr.Book, err = temp.LoadBook(filepath.Join(cfg.Orchestrator.StateDir, "temps.json")); err != nil {
		return err
	}

	tempOps := &tempAPI{auth: auth, reg: reg, mgr: mgr, store: harvests}
	watch := newWatcher(reg, opts.MirrorPoll)
	watch.auth = auth
	watch.formats = formats
	streamOps := &streamAPI{auth: auth, streams: streams, watcher: watch, owners: ownersOf(cfg)}
	standing, err := loadBindingSet(filepath.Join(cfg.Orchestrator.StateDir, "bindings.json"), cfg, layer, subjectExists(ids), configured, userIn(reg))
	if err != nil {
		return err
	}
	standingOps := &standingAPI{auth: auth, reg: reg, set: standing, owners: ownersOf(cfg)}
	socket := cfg.Orchestrator.TmuxSocket
	if socket == "" {
		socket = config.DefaultTmuxSocket
	}
	lifeOps := &lifecycleAPI{auth: auth, life: life, socket: socket}
	ops := &mcpOps{reg: reg, thresholds: mgr.Thresholds, recipes: mgr.Recipes, mgr: mgr, store: harvests, layer: layer, auth: auth, resolve: router.Resolve}
	resolver := mcpsrv.Chain{
		mcpsrv.NewOperatorResolver(token),
		mcpsrv.AgentResolver{Tokens: tokens, Alive: func(agent string) bool {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			return rt.Alive(ctx, agent)
		}},
	}
	tasks := &task.Service{Store: &task.Store{Root: filepath.Join(cfg.Orchestrator.StateDir, "tasks")}, Auth: auth, Carries: carried, Gate: gt,
		HasSecret: taskHasSecret(orch), SecretTags: taskSecretTags(orch), TaskAdmin: taskAdminIn(orch),
		Priorities: taskPriorities(orch)}
	output.tasks = tasks
	for _, n := range cfg.Orchestrator.Priorities.Notes() {
		slog.Warn(n)
	}
	taskTags = func(agent string) ([]string, bool) {
		t, ok := tasks.RunOf(agent)
		return t.Tags, ok
	}
	execs := &execer{version: func() execVersion { return versions().exec }, runner: runner, node: config.ThisNode, lookup: lookupIP, log: slog.Default(),
		workdir: func(agent string) (string, bool) {
			p, _, ok := reg.Lookup(agent)
			return p.Workdir, ok
		},
		taskOf: func(agent string) string {
			if t, ok := tasks.RunOf(agent); ok {
				return t.ID
			}
			return ""
		}}
	// Its Warn and Tell are set below, before any surface serves.
	triggers := &trigger.Engine{Store: &trigger.Store{Dir: filepath.Join(cfg.Orchestrator.StateDir, "triggers")}, Tasks: tasks, Gate: gt}
	mcpServer := mcpsrv.New(ops, resolver, mcpsrv.WithAuthorizer(auth), mcpsrv.WithGate(gt), mcpsrv.WithProxy(proxy),
		mcpsrv.WithTasks(tasks), mcpsrv.WithReportTurn(func(agent string, meta map[string]any) string {
			p, _, ok := reg.Lookup(agent)
			if !ok {
				return ""
			}
			return backends.Table().ReportTurn(p, meta)
		}), mcpsrv.WithTriggers(triggers), mcpsrv.WithExec(execs),
		mcpsrv.WithFiles(ownFiles{owned}), mcpsrv.WithFileSender(fileSender{owned: owned, layer: layer}), mcpsrv.WithAnswered(func(agent string) {
			if reg.ClearStale(agent) {
				slog.Info("an agent taken back after the restart reached pao on a new link, so it is no longer marked stale", "agent", agent)
			}
		}))
	mcpServers.Store(mcpServer)
	mcpHandler := mcpServer.Handler()

	var meshNode *transport.Node
	var dir *directory.Directory
	var localOpts []local.Option
	if cfg.Mesh != nil {
		id, err := mesh.Load(cfg.Orchestrator.MeshKey, cfg.Orchestrator.Node)
		if err != nil {
			return fmt.Errorf("mesh: this node's key: %w (create it with `pao mesh keygen`)", err)
		}
		meshNode, err = transport.New(transport.Config{
			Self: id, Doc: cfg.Mesh, StateDir: cfg.Orchestrator.StateDir,
			Listen: cfg.Orchestrator.MeshListen, Listener: opts.MeshListener,
		})
		if err != nil {
			return fmt.Errorf("mesh: %w", err)
		}
		dir = directory.New(func(name string) bool {
			_, _, ok := reg.Lookup(name)
			return ok
		})
		meshNode.SetSink(dir)
		layer.SetNode(id.NodeID, meshNode.Knows)
		pending.SetNode(id.NodeID)
		prompts.SetNode(id.NodeID)
		meshNode.SetNodeServer(meshNodeServer{
			layer: layer, life: life, mgr: mgr, harvest: harvests, streams: streams,
			watcher: watch, pending: pending, owners: ownersOf(cfg),
		})
		router.SetRemote(meshRemote{dir: dir, node: meshNode})
		ops.dir = dir
		tempOps.dir = dir
		streamOps.dir = dir
		standingOps.dir = dir
		lifeOps.dir = dir
		cmds := &meshCommands{self: id.NodeID, node: meshNode, dir: dir, holds: func(name string) bool {
			_, _, ok := reg.Lookup(name)
			return ok
		}}
		tempOps.cmds, streamOps.cmds, lifeOps.cmds, decider.cmds = cmds, cmds, cmds, cmds
		// A temporary agent may not take a name an agent on another node holds.
		mgr.Check = func(p core.Profile) error {
			if err := check(p); err != nil {
				return err
			}
			if dir.Has(p.Name) {
				return fmt.Errorf("the name %q is held by an agent on another node", p.Name)
			}
			return nil
		}
		localOpts = append(localOpts, local.WithMesh(meshStatusWith(meshNode, dir, cfg.Mesh)))
	}

	layer.SetCommands(chatCommands{prompts: prompts, streams: streamOps, standing: standingOps, temps: tempOps, decider: decider, agents: ops, auth: auth, profiles: reg.Lookup, logs: layer, mode: gt.Mode, modes: agentModer{reg: reg, profiles: profiles, remode: mgr.Remode, view: modeView(reg, orch, egressPl.confinedNow)}, views: browserViews{handles: handles, upstreams: proxy}, owners: ownersOf(cfg)})

	budgetCtx, stopBudget := context.WithCancel(ctx)
	defer stopBudget()
	go watchLoginExpiries(budgetCtx, cfg.Orchestrator, tellOperators, time.Now)
	book := newBudget(budgetCtx, cfg, layer, opts.BudgetReader)
	output.budgetReader = workspaceReader(cfg.Orchestrator, book)
	gateMux.Handle("POST "+budget.ReportPath, budget.ReportHandler(book, agentAccount(reg)))
	// Set before any surface serves, so no create can race the hook.
	fleet := taskFleet{reg: reg, turns: layer}
	dispatcher := task.NewDispatcher(tasks, fleet, book)
	// A one-off spawn or removal under way when the node stops is ended with
	// the dispatch context and waited for, so none writes a task after Run
	// returns.
	defer func() {
		stopBudget()
		dispatcher.Wait()
	}()
	// A task's standing authorization (ADR-0062), set before any surface
	// serves, so no call is decided without it.
	link.runs, link.pause = tasks, dispatcher.PauseRun
	runOfTasks := tasks.RunOf
	runOf.Store(&runOfTasks)
	warnOperators := func(text string) {
		if _, err := layer.NotifyOperators(budgetCtx, core.Message{Sender: "pao", Text: text}); err != nil {
			slog.Warn("could not warn the operator", "error", err)
		}
	}
	dispatcher.OneOffs = taskOneOffs{mgr: mgr, egress: egressPl, orch: cfg.Orchestrator, warn: warnOperators}
	dispatcher.UserOf = func(agent string) string {
		p, _, _ := reg.Lookup(agent)
		return p.User
	}
	dispatcher.SecretPath = secrets.Path
	triggers.Warn, triggers.Tell = warnOperators, remindOwner(layer, notifyLabel)
	localOpts = append(localOpts, local.WithTriggers(triggersAPI{triggers}))
	dispatcher.Injected = func(secret string) (string, []string, bool) {
		r := injectRule(cfg.Orchestrator, secret)
		if r == nil {
			return "", nil, false
		}
		return r.Env, r.Hosts, true
	}
	dispatcher.Warn = warnOperators
	taskToolReach := newTaskTools(auth, cfg.Orchestrator.MCPUpstreams)
	dispatcher.Tools = taskToolReach
	dispatcher.Liveness = taskLiveness{reg: reg, thresholds: mgr.Thresholds}
	dispatcher.Responsive = taskResponsiveness{asking: askingAgents(pending, prompts), reg: reg, after: cmp.Or(cfg.Orchestrator.Tasks.UnresponsiveAfter, config.DefaultUnresponsiveAfter), now: time.Now}
	dispatcher.FolderClash = cfg.Orchestrator.FolderClash
	dispatcher.Gone = rt.Gone
	tasks.Changed, tasks.Tell = dispatcher.Kick, fleet.Tell
	tasks.Notify = notifyOwner(fleet, layer, notifyLabel)
	tasks.Deliver = func(ctx context.Context, agent, owner, text string) error {
		return fleet.Deliver(ctx, agent, owner, notifyLabel()+" "+text)
	}
	localOpts = append(localOpts, local.WithBudget(budgetJSON(book)), local.WithBudgetOverrides(budgetOverrides{book: book, def: cfg.Orchestrator.Budget.OverrideFor, now: time.Now}))
	ownerChangesAt := &ownerChanges{path: filepath.Join(cfg.Orchestrator.StateDir, ownerChangesFile)}
	var channelConfig *channelConfigAPI
	if opts.ConfigPath != "" {
		startEnv := opts.StartEnv
		if startEnv == nil {
			startEnv = os.LookupEnv
		}
		adapters := opts.Adapters
		if adapters == nil {
			adapters = builtin.Table()
		}
		channelConfig = &channelConfigAPI{
			path: opts.ConfigPath, running: slices.Clone(cfg.Orchestrator.Channels), startEnv: startEnv, adapters: adapters,
			claims: newClaimTokens(time.Now), senders: sendersOn(ids),
			isAgent:      func(name string) bool { _, _, ok := reg.Lookup(name); return ok },
			ownerChanged: clearFormerOwners(standing, streams, defaults),
			pending:      ownerChangesAt,
		}
		layer.SetClaimer(channelConfig)
		localOpts = append(localOpts, local.WithChannelConfig(channelConfig), local.WithRestartCheck(channelConfig.RestartCheck))
	}
	var restartCheck func() error
	if channelConfig != nil {
		restartCheck = channelConfig.RestartCheck
	}
	localOpts = append(localOpts, local.WithNotices(noticesAPI{store: notices, probe: atMostEvery(noticeProbeEvery(opts.NoticeProbe), time.Now, noticeProbe(notices, orch, mgr.Recipes, restartCheck))}))
	uiSessions := webui.NewSessions()
	localOpts = append(localOpts, local.WithQuestions(questionsOf(pending)), local.WithPrompts(promptsAPI{pending: prompts}), local.WithRecipes(recipesOf(mgr, defaultTools)), local.WithRecipeFailures(recipeFailuresOf(cfg.Orchestrator.RecipesDir, mgr)), local.WithTags(tagsOf(reg, mgr, grantStore)), local.WithBundles(bundlesOf(orch, reg, mgr, grantStore, ids, func(ctx context.Context) ([]task.Entry, error) { return tasks.List(ctx, access.Operator) })), local.WithChannels(channelsOf(cfg.Orchestrator.Providers, cfg.Orchestrator.Channels)))
	restartCh := make(chan struct{}, 1)
	localOpts = append(localOpts, local.WithRestart(func() {
		select {
		case restartCh <- struct{}{}:
		default: // a restart is already on its way
		}
	}))
	if profiles != nil {
		localOpts = append(localOpts, local.WithProfiles(profiles))
	}
	localOpts = append(localOpts, local.WithSkills(skillsView(orch, reg, ids, skillsRef)))
	var files templateLister // a nil *profileFiles would be a non-nil one
	if profiles != nil {
		files = profiles
	}
	localOpts = append(localOpts, local.WithBackends(backendsOf(reg, files, mgr)), local.WithRecipe(recipeOf(orch, reg, mgr)))
	modes := modeView(reg, orch, egressPl.confinedNow)
	localOpts = append(localOpts, local.WithCaveats(caveatSource{reg: reg, settings: gt.Live, cannotConfine: egressPl.why, confined: egressPl.confinedNow, mode: gt.Mode}.caveats))
	localOpts = append(localOpts, local.WithAgentMode(agentModer{reg: reg, profiles: profiles, remode: mgr.Remode, view: modes}))
	localOpts = append(localOpts, local.WithAgentTags(agentTagger{reg: reg, profiles: profiles, retag: mgr.Retag, pause: dispatcher.PauseRunsOn, changed: mcpServer.Refresh, skills: skillsRef.refresh,
		unmount: func(ctx context.Context, agent string, tags []string) {
			// A folder it no longer carries a tag for is taken back at once; if
			// it cannot be, the agent does not keep it running (ADR-0112 point 6).
			err := egressPl.retag(agent, tags)
			if err == nil {
				return
			}
			slog.Error("tag mounts: a folder could not be taken back from an agent that lost its tag; it is stopped", "agent", agent, "error", err)
			if p, _, ok := reg.Lookup(agent); ok {
				if kerr := rt.Kill(ctx, p); kerr != nil {
					slog.Error("tag mounts: the agent could not be stopped", "agent", agent, "error", kerr)
				} else {
					_ = reg.SetState(agent, core.Stopped)
				}
			}
			tellOperators(fmt.Sprintf("Agent %q lost a tag that mounted a folder into it, and the folder could not be taken back while it ran (%v), so it was stopped.", agent, err))
		},
		memory:   memoryIn(orch),
		remember: memoryLoss{reg: reg, pause: dispatcher.PauseRunOf, restart: life.restartSession, tell: tellOperators}.lost}))
	// A reload puts a new configuration in effect whole or not at all
	// (ADR-0120). What reads the configuration at each use sees it at once;
	// what is made from it once is made again here, and the operator is told
	// what changed (point 6).
	reloader := &Reloader{
		Path:  opts.ConfigPath,
		Live:  live,
		Check: func(next *config.Config) error { return checkOwnerTags(ids, next.Profiles) },
		// The channel layer, its scopes and its provider mappings are made
		// once, at start.
		Unapplied: []string{"channels"},
		Applied: func(next *config.Config) {
			if err := policy.SetBuiltin(mcpsrv.GateRules(mcpsrv.DefaultServerName, offeredTools(next.Orchestrator)...)...); err != nil {
				slog.Error("reload: the gate's rules for pao's own tools were left as they were", "error", err)
			}
			mcpServer.Refresh(ctx)
			for _, a := range reg.All() {
				skillsRef.refresh(ctx, a.Profile.Name)
			}
		},
	}
	reload := func() (Reloaded, error) {
		got, err := reloader.Reload()
		if err != nil {
			slog.Warn("reload refused", "error", err)
			return got, err
		}
		slog.Info("reloaded", "applied", got.Applied)
		if len(got.Applied) > 0 {
			tellOperators(reloadReport(got))
		}
		return got, nil
	}
	if opts.ConfigPath != "" {
		localOpts = append(localOpts, local.WithReload(reloadAPI(reload)))
		hup := make(chan os.Signal, 1)
		ossignal.Notify(hup, syscall.SIGHUP)
		defer ossignal.Stop(hup)
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-hup:
					if _, err := reload(); err != nil {
						tellOperators(err.Error())
					}
				}
			}
		}()
	}
	srv, err := local.New(layer, token, append([]local.Option{local.WithDecider(decider), local.WithTemp(tempOps), local.WithStream(streamOps), local.WithStanding(standingOps), local.WithWatch(streamOps), local.WithLifecycle(lifeOps), local.WithRejected(rejectedAPI{rejects}), local.WithTasks(taskAPI{tasks}), local.WithIdentity(identityAPI{s: ids, providers: providerNames(cfg.Orchestrator.Providers), owners: channelOwners(cfg.Orchestrator.Channels), logs: logChannels, tagged: taggedBy(reg, mgr), reaches: layer.Reaches}),
		local.WithDefaults(defaultsCtl), local.WithLogs(layer), local.WithGrants(grantsAPI{store: grantStore, changed: mcpServer.Refresh}), local.WithRemembered(policy), local.WithFences(policy),
		local.WithMount("/mcp", mcpHandler),
		// The management UI (ADR-0047), on this same listener: its session is the
		// operator's, opened with the operator token.
		local.WithSessions(uiSessions), local.WithMount(webui.Prefix, webui.Handler(uiSessions, token)),
		local.WithNode(nodeInfo(cfg.Orchestrator.Node, reg, modes, defaultTools))}, localOpts...)...)
	if err != nil {
		return err
	}
	layer.AddChannel(srv)

	table := opts.Adapters
	if table == nil {
		table = builtin.Table()
	}
	shared := sharedLogins{term: term, life: life, tasks: tasks, tell: tellOperators}
	if err := shared.load(ctx, cfg.Orchestrator.StateDir, cfg.Profiles); err != nil {
		return fmt.Errorf("apply shared login choices: %w", err)
	}
	if profiles != nil {
		profiles.loginChange = func(p core.Profile, apply func() error) error { return shared.change(ctx, p, apply) }
	}
	// Agents still running from before this start are taken back before any
	// channel can route to them (ADR-0051 point 2), and the tokens of agents not
	// taken back are let go.
	found, err := adopter{
		sessions: rt.Sessions,
		ready:    func(p core.Profile) bool { return reuse(ctx, p) == nil && backendReady(p) },
		temps:    mgr,
		tokens:   tokens,
		files:    tokenFiles,
		follow:   rt.Output(),
		running:  func(agent string) error { return reg.SetState(agent, core.Running) },
		egress:   egressPl,
	}.adopt(ctx, cfg.Profiles)
	if err != nil {
		return fmt.Errorf("take back running agents: %w", err)
	}
	for _, agent := range found.stale {
		reg.MarkStale(agent)
	}
	if err := egressPl.prune(func(agent string) bool { return slices.Contains(found.adopted, agent) }); err != nil {
		return fmt.Errorf("sweep egress state: %w", err)
	}
	found.log()
	if err := tokenFiles.prune(found.keep()); err != nil {
		return fmt.Errorf("agent tokens: %w", err)
	}
	if err := loginFiles.prune(found.keep()); err != nil {
		return fmt.Errorf("agent logins: %w", err)
	}
	// An agent the operator launched whose session is gone is taken back
	// stopped, its workdir kept (ADR-0121 point 7). Then the workdirs of the
	// task one-offs the restart ended, and whose sessions are gone, are
	// harvested and removed (ADR-0084).
	if stopped := mgr.RestoreStopped(ctx); len(stopped) > 0 {
		slog.Info("taken back stopped, as no session of theirs outlived the restart", "agents", stopped)
	}
	mgr.ReclaimOrphans(ctx)
	// An agent with a handle that the node no longer has, configured or kept
	// on record, was removed while pao was not running: its per-agent state is
	// dropped too. Then waiting handles are tried, now and from time to time.
	retirer.Sweep(func(agent string) bool {
		_, _, registered := reg.Lookup(agent)
		return registered || configured(agent) || mgr.Recorded(agent)
	})
	go retirer.Run(ctx)
	go keepSecretsInStep(ctx, secrets, fileSecrets, carried)
	adapters, err := wireChannels(cfg, creds, table, layer, ids, rejects)
	if err != nil {
		return err
	}
	if channelConfig != nil {
		channelConfig.providers = adapters
	}
	// Every channel is known now: the temporary agents taken back are bound to
	// their channels again. Then each channel a launched agent took is given
	// back if that agent is gone, and only then, so one taken back keeps the
	// channel it answers on (ADR-0093).
	mgr.Rebind()
	defaultsCtl.releaseGone()
	// Media an admitted person sends is fetched through the adapter that got it
	// and kept for its agent (ADR-0045 point 5).
	box := newInbox(cfg.Orchestrator.StateDir, adapters, reg, inboxMax(cfg.Orchestrator))
	if sp := cfg.Orchestrator.Speech; sp != nil {
		// voice goes only where the operator said, and only when they did
		// (ADR-0066 point 4)
		c := speech.Client{URL: sp.URL, Language: sp.Language}
		if sp.Secret != "" {
			read, name := readSecret(cfg.Orchestrator, secretValues), sp.Secret
			c.Token = func() (string, error) {
				b, err := read(name)
				return strings.TrimSpace(string(b)), err
			}
		}
		box.speech, box.maxSeconds = c, sp.MaxSeconds
	}
	layer.SetMedia(box)
	// Kept media lasts inbox_days, swept now and then daily (ADR-0066 point 2).
	days := cfg.Orchestrator.InboxDays
	if days <= 0 {
		days = config.DefaultInboxDays
	}
	go box.sweepEvery(ctx, time.Duration(days)*24*time.Hour, 24*time.Hour)
	// Every channel is known now: the bindings kept from before can be applied,
	// and a change of a channel's owner a claim did not finish clearing for is
	// finished (ADR-0128 point 3).
	streams.restore()
	ownerChangesAt.finish(cfg.Orchestrator.Channels, clearFormerOwners(standing, streams, defaults))
	adaptersCtx, stopAdapters := context.WithCancel(ctx)
	defer stopAdapters()
	var adaptersWG sync.WaitGroup
	for _, a := range adapters {
		adaptersWG.Add(1)
		go func() {
			defer adaptersWG.Done()
			if err := a.Run(adaptersCtx); err != nil && adaptersCtx.Err() == nil {
				slog.Error("provider stopped", "error", err)
			}
		}()
	}
	if text := found.notice(cfg.Orchestrator.TmuxSocket); text != "" {
		if _, err := layer.NotifyOperators(ctx, core.Message{Sender: "pao", Kind: core.MessageSystemEvent, Text: text}); err != nil {
			slog.Warn("could not tell the operator what was found running", "error", err)
		}
	}

	ln := opts.Listener
	if ln == nil {
		if ln, err = net.Listen("tcp", cfg.Orchestrator.Listen); err != nil {
			return err
		}
	}
	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	url := "http://" + ln.Addr().String() + "/mcp"
	mcpURL.Store(&url)
	egressPl.setListen(ln.Addr().String())
	mcpLn, err := gate.Listen(mcpSock)
	if err != nil {
		return fmt.Errorf("mcp socket: %w", err)
	}
	if err := linkSocket(mcpSock, filepath.Join(cfg.Orchestrator.StateDir, "mcp.sock")); err != nil {
		return err
	}
	mcpMux := http.NewServeMux()
	mcpMux.Handle("/mcp", mcpHandler)
	mcpSrv := &http.Server{Handler: mcpMux, ReadHeaderTimeout: 10 * time.Second}

	serveErr := make(chan error, 4)
	go func() { serveErr <- httpSrv.Serve(ln) }()
	go func() { serveErr <- mcpSrv.Serve(mcpLn) }()
	go func() { serveErr <- gateSrv.Serve(gateLn) }()
	meshCtx, stopMesh := context.WithCancel(ctx)
	defer stopMesh()
	meshDone := make(chan struct{})
	if meshNode != nil {
		var meshWG sync.WaitGroup
		meshWG.Add(2)
		go func() {
			defer meshWG.Done()
			if err := meshNode.Serve(meshCtx); err != nil {
				serveErr <- fmt.Errorf("mesh: %w", err)
			}
		}()
		go func() {
			defer meshWG.Done()
			meshNode.RunReporter(meshCtx, registrySource{reg: reg, thresholds: mgr.Thresholds, layer: layer, views: output.views}, time.Second)
		}()
		go func() { meshWG.Wait(); close(meshDone) }()
	} else {
		close(meshDone)
	}
	go book.Run(budgetCtx, cfg.Orchestrator.Budget.Poll)
	dispatcher.Start(budgetCtx, opts.DispatchEvery)
	triggerEvery := opts.TriggerEvery
	if triggerEvery <= 0 {
		triggerEvery = time.Minute
	}
	go triggers.Run(budgetCtx, triggerEvery)
	go skillsRef.run(budgetCtx)
	slog.Info("pao serving", "node", cfg.Orchestrator.Node, "listen", ln.Addr().String(), "agents", len(cfg.Profiles))

	restarting := false
	select {
	case err := <-serveErr:
		_ = gateSrv.Close()
		_ = mcpSrv.Close()
		_ = httpSrv.Close()
		stopMesh()
		<-meshDone
		stopAdapters()
		adaptersWG.Wait()
		return err
	case <-ctx.Done():
	case <-restartCh:
		// Asked to restart from the management UI: stop as for a signal, and
		// let the caller start the node again. Agents keep running (ADR-0051).
		restarting = true
		slog.Info("pao restarting")
		stopRun()
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Close rather than Shutdown for the gate: its requests wait on the
	// operator, and a question nobody will answer now must not hold the node up.
	_ = gateSrv.Close()
	_ = mcpSrv.Close()
	err = httpSrv.Shutdown(shutdown)
	if errors.Is(err, context.DeadlineExceeded) {
		// A client still holds a stream open; that is not a failure to stop.
		_ = httpSrv.Close()
		err = nil
	}
	stopMesh()
	<-meshDone
	stopAdapters()
	adaptersWG.Wait()
	if restarting && err == nil {
		return ErrRestart
	}
	return err
}

// ErrRestart is what Run returns when it stopped because the operator asked
// pao to restart: the caller starts it again.
var ErrRestart = errors.New("pao was asked to restart")

// surface reports what a kill harvested to whoever asked for it: to each
// operator privately, never to a group, or to an agent as a message from pao.
func surface(layer *comm.Layer, router *route.Router) temp.Surface {
	return func(ctx context.Context, who access.Subject, text string) {
		switch who.Kind {
		case access.KindOperator:
			if _, err := layer.NotifyOperators(ctx, core.Message{Sender: "pao", Text: text}); err != nil {
				slog.Warn("could not report a harvest to the operator", "error", err)
			}
		case access.KindAgent:
			if _, err := router.Route(ctx, core.Target{Kind: core.ByName, Value: who.Name}, core.Message{Sender: "pao", Kind: core.MessageSystemEvent, Text: text}); err != nil {
				slog.Warn("could not report a harvest to the requesting agent", "agent", who.Name, "error", err)
			}
		}
	}
}

// followers runs one mirror per agent, started the first time the agent is
// up, and sends what the agent says to the human.
type followers struct {
	formats      transcriptReaders
	tasks        *task.Service
	budgetReader func(core.Profile) core.TranscriptReader
	ctx          context.Context
	layer        *comm.Layer
	reg          *registry.Registry
	// level gives the node's default level, as configured now; nil is 0.
	level func() int
	poll  time.Duration
	// views holds how each agent's output is shown: its level, and a pause.
	views *views

	// watch, when set, runs beside each follower for as long as it lives.
	watch func(ctx context.Context, p core.Profile)
	// gauge, when set, takes the context usage of each agent whose template
	// says how to read it, as its transcript is followed (ADR-0069 point 3).
	gauge *compact.Gauge
	// forget, when set, drops what is kept of an agent as it stops: the
	// skills last delivered to it and the problems told of them (ADR-0070).
	forget func(name string)

	mu   sync.Mutex
	seen map[string]context.CancelFunc
	wg   sync.WaitGroup
}

// The defaults for Options.MenuWatch and Options.MenuStall.
const (
	DefaultMenuWatch = 5 * time.Second
	DefaultMenuStall = 30 * time.Second
)

// Stop ends the follower of the named agent, so a name that is spawned again
// later is followed afresh. Stopping one that is not followed does nothing.
// defaultLevel is the node's default level in effect.
func (f *followers) defaultLevel() int {
	if f.level == nil {
		return 0
	}
	return f.level()
}

func (f *followers) Stop(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if cancel, ok := f.seen[name]; ok {
		cancel()
		delete(f.seen, name)
	}
	if f.gauge != nil {
		f.gauge.Forget(name)
	}
	if f.forget != nil {
		f.forget(name)
	}
}

func (f *followers) Follow(p core.Profile) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.seen[p.Name]; f.seen == nil || ok {
		return
	}
	ctx, cancel := context.WithCancel(f.ctx)
	f.seen[p.Name] = cancel

	levels := p.EffectiveLevels()
	path := expandPath(p.Transcript.Path)
	var backlog func(core.Entry)
	live := f.reader(p, path)
	plain, _ := f.formats.lookup(p.Transcript.Format)
	m := &mirror.Mirror{
		Reader:        live,
		BacklogReader: plain,
		History: func(file string) func(core.Entry) {
			if plain == nil {
				return nil
			}
			return f.reportHistory(p, live, file, backlog)
		},
		Poll:    f.poll,
		OnError: func(err error) { slog.Warn("transcript read error", "agent", p.Name, "error", err) },
	}
	if _, temp := f.tempOf(p.Name); temp {
		// A temporary agent taken back after a restart may be mid-call: what
		// its transcript already holds says which calls still run and when it
		// last wrote, before it can be judged silent (ADR-0126 point 5).
		var open []string
		backlog = func(e core.Entry) { open = openCalls(open, e) }
		m.CaughtUp = func(written time.Time) { f.reg.Recovered(p.Name, open, written) }
	}

	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		err := m.FollowFile(ctx, path, mirror.FromEnd, func(file string, e core.Entry) {
			// Any line the agent writes is activity, shown to the human or not.
			f.reg.Touch(p.Name, time.Now(), false)
			noteCall(f.reg, p.Name, e)
			if e.Kind == core.KindOther && e.IsError && !e.Sidechain {
				if f.tasks != nil {
					key := backends.Table().FailedTurn(p, m.Reader, file, e)
					if err := f.tasks.NoteInterruption(p.Name, key); err != nil {
						slog.Warn("could not record interrupted task", "agent", p.Name, "error", err)
					}
				}
				// A failed turn is a notice for this agent's stderr, never
				// a reply from the agent or a reason to resend the task.
				text := fmt.Sprintf("Agent %q: %s", p.Name, e.Text)
				if _, err := f.layer.NotifyAgent(ctx, p.Name, core.Message{Sender: "pao", Text: text}); err != nil {
					slog.Warn("could not report a failed turn", "agent", p.Name, "error", err)
				}
				return
			}
			at := func(level int) (core.Message, bool) { return entryMessage(p, e, levels, level) }
			hold := func(m core.Message) bool { return f.views.hold(p.Name, m) }
			if err := f.layer.SendEntry(ctx, p.Name, f.views.level(p.Name, f.defaultLevel()), at, hold); err != nil {
				slog.Warn("could not send agent output", "agent", p.Name, "error", err)
			}
		})
		if err != nil {
			slog.Error("transcript follower stopped", "agent", p.Name, "error", err)
		}
	}()
	if f.watch != nil {
		f.wg.Add(1)
		go func() {
			defer f.wg.Done()
			f.watch(ctx, p)
		}()
	}
}

// Recover calls and reconcile the task log. Replaying a historical entry through the
// live reader would also update budgets, activity and channel output.
func (f *followers) reportHistory(p core.Profile, live core.TranscriptReader, file string, backlog func(core.Entry)) func(core.Entry) {
	turns, ok := backends.Table()[p.Backend].(backend.TaskTurns)

	locator, bound := live.(core.TranscriptLocator)
	var keys map[string]bool
	if ok && bound && f.tasks != nil {
		var err error
		keys, err = f.tasks.ReportedTurns(p.Name)
		if err != nil {
			slog.Warn("could not load reported turns", "agent", p.Name, "error", err)
		}
	}
	if len(keys) == 0 && backlog == nil {
		return nil
	}
	return func(e core.Entry) {
		if backlog != nil {
			backlog(e)
		}
		if !e.IsError || len(keys) == 0 {
			return
		}
		key := turns.FailedTurn(p, locator, file, e)
		if !keys[key] {
			return
		}
		if err := f.tasks.NoteInterruption(p.Name, key); err != nil {
			slog.Warn("could not record interrupted task", "agent", p.Name, "error", err)
		}
		delete(keys, key)
	}
}

// noteCall records the tool call e starts or ends for agent, so a call
// still running is known.
func noteCall(reg *registry.Registry, agent string, e core.Entry) {
	switch e.Kind {
	case core.KindToolCall:
		reg.CallStarted(agent, e.ToolID)
	case core.KindToolResult:
		reg.CallEnded(agent, e.ToolID)
	}
}

// tempOf is the registry's TempOf, with no registry holding no temporary
// agent.
func (f *followers) tempOf(name string) (registry.TempView, bool) {
	if f.reg == nil {
		return registry.TempView{}, false
	}
	return f.reg.TempOf(name)
}

// answeredAt records activity on an agent whose question has settled, so
// the time it waited on the operator is not counted as its silence
// (ADR-0126 point 5).
func answeredAt(reg *registry.Registry, now func() time.Time) func(agent string) {
	return func(agent string) { reg.Touch(agent, now(), false) }
}

// openCalls is open, the ids of the tool calls whose results have not come
// back, after entry e.
func openCalls(open []string, e core.Entry) []string {
	switch {
	case e.ToolID == "":
	case e.Kind == core.KindToolCall:
		if !slices.Contains(open, e.ToolID) {
			open = append(open, e.ToolID)
		}
	case e.Kind == core.KindToolResult:
		open = slices.DeleteFunc(open, func(id string) bool { return id == e.ToolID })
	}
	return open
}

// Close registration under the same lock that protects both Add calls.
// A launch still unwinding during shutdown must not start a new follower
// after we begin waiting for the last one.
func (f *followers) shutdown() {
	f.mu.Lock()
	for _, cancel := range f.seen {
		cancel()
	}
	f.seen = nil
	f.mu.Unlock()
	f.wg.Wait()
}

// reader is how p's transcript at path is read: by its format's reader, and,
// when p's template says how its context is read and the node keeps a gauge,
// through a tap that takes each reading. The gauge starts from the last
// reading already in the transcript, since following starts at its end.
func (f *followers) reader(p core.Profile, path string) core.TranscriptReader {
	rd, _ := f.formats.lookup(p.Transcript.Format)
	// The adapter selected the launch. Metering changes how we parse
	// new lines, never which conversation we follow (ADR-0122).
	locator, _ := rd.(core.TranscriptLocator)
	if f.budgetReader != nil {
		if live := f.budgetReader(p); live != nil {
			rd = live
			if locator != nil {
				rd = struct {
					core.TranscriptReader
					core.TranscriptLocator
				}{live, locator}
			}
		}
	}
	cr, ok := backends.Table().ContextReaders()[p.Compact.Reader]
	if f.gauge == nil || !ok {
		return rd
	}
	if locator != nil {
		cr = struct {
			core.ContextReader
			core.TranscriptLocator
		}{cr, locator}
	}
	window := p.Compact.Window
	if r, ok, err := compact.Last(path, cr); err != nil {
		slog.Warn("could not read an agent's context usage from its transcript", "agent", p.Name, "error", err)
	} else if ok {
		f.gauge.Record(p.Name, window, r)
	}
	return compact.Tap(rd, cr, func(r core.ContextReading) { f.gauge.Record(p.Name, window, r) })
}

// expandPath resolves a leading ~/ and environment variables in a profile path.
func expandPath(p string) string {
	p = os.ExpandEnv(p)
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return p
}

// hookMargin is how much longer than the gate's ask timeout a backend waits for
// the gate hook, so the gate's own denial arrives before the backend gives up.
const hookMargin = time.Minute

// backendLaunch is what every backend adapter is given to start an agent: this
// program as the gate hook, waited for longer than the gate asks, and pao's MCP
// server under the name the gate's rules for it use.
func backendLaunch(askTimeout time.Duration) (backend.Launch, error) {
	exe, home, err := launchPlaces()
	if err != nil {
		return backend.Launch{}, err
	}
	return launchWith(exe, home, askTimeout), nil
}

// launchPlaces are this program, run as the gate hook, and the home directory.
func launchPlaces() (exe, home string, err error) {
	if exe, err = os.Executable(); err != nil {
		return "", "", fmt.Errorf("finding this program for the gate hook: %w", err)
	}
	if home, err = os.UserHomeDir(); err != nil {
		return "", "", fmt.Errorf("finding the home directory: %w", err)
	}
	return exe, home, nil
}

// launchFor is what an agent starting now is given: its hook waits by the
// ask timeout in effect as it starts (ADR-0120 point 5).
func launchFor(live *config.Live, exe, home string) func() backend.Launch {
	return func() backend.Launch { return launchWith(exe, home, live.Orchestrator().Gate.AskTimeout) }
}

// launchWith is backendLaunch with its places found: an agent's hook waits by
// the ask timeout in effect when the agent starts.
func launchWith(exe, home string, askTimeout time.Duration) backend.Launch {
	return backend.Launch{
		MCPServer: mcpsrv.DefaultServerName,
		// The hook answers, with a denial if need be, well before the backend
		// stops waiting for it: a hook the backend gives up on lets the call
		// through.
		Hook:        backend.ShellQuote(exe) + " hook --within=" + (askTimeout + hookMargin/2).String(),
		HookTimeout: askTimeout + hookMargin,
		StatusLine:  backend.ShellQuote(exe) + " statusline",
		Home:        home,
	}
}
