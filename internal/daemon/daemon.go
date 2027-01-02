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
	"maps"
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

	"github.com/yaad-index/personal-agent-orchestrator/docs"
	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agenthandle"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agentops"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agenttoken"
	"github.com/yaad-index/personal-agent-orchestrator/internal/answers"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	backends "github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/budget"
	"github.com/yaad-index/personal-agent-orchestrator/internal/catalog"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chanconf"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/compact"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/docsite"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/hostexec"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	launchcfg "github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
	"github.com/yaad-index/personal-agent-orchestrator/internal/msgstore"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/notice"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/rejected"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
	"github.com/yaad-index/personal-agent-orchestrator/internal/runsecret"
	"github.com/yaad-index/personal-agent-orchestrator/internal/speech"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upload"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
	"github.com/yaad-index/personal-agent-orchestrator/internal/userapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/webauth"
	"github.com/yaad-index/personal-agent-orchestrator/internal/webui"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

// nodeBackends derives the node's transcript and file policies from the
// same adapters that launch its agents.
type nodeBackends struct {
	config.Loader
	formats  transcriptReaders
	keptDirs []string
	locators map[string]func(string, core.Profile) string
}

func newNodeBackends(t backend.Table) nodeBackends {
	return nodeBackends{Loader: config.Loader{Backends: t}, formats: t.TranscriptReaders(), keptDirs: t.KeptDirs(), locators: t.TranscriptDirs()}
}
func compiledBackends() nodeBackends { return newNodeBackends(backends.Table()) }

// A running node uses the same adapter table for adoption, live output
// and replay. Standalone components default to the compiled readers.
type transcriptReaders map[string]core.TranscriptReader

func (r transcriptReaders) lookup(format string) (core.TranscriptReader, bool) {
	if r == nil {
		r = compiledBackends().formats
	}
	rd, ok := r[format]
	return rd, ok
}

// Options tune a Run; the zero value is the production configuration.
type Options struct {
	// Listener, when set, replaces listening on the configured address.
	Listener net.Listener
	// UserListener, when set, replaces listening on ui.user_listen, and
	// serves the user UI even where that is not set (ADR-0162).
	UserListener net.Listener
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
	// Authorizer is the access seam every surface asks. Nil means the access
	// matrix read from the grants in the state directory.
	Authorizer access.Authorizer
	// Adapters is the table of channel adapters to build configured channels from.
	// Nil means the adapters compiled into this build.
	Adapters adapter.Table
	// Self is the pao binary an agent's pane runs to sandbox it behind the
	// egress plane (ADR-0049). Empty means the node cannot sandbox: it starts
	// no agent.
	Self string
	// Version is the release this build is, which an agent's update compares
	// with the one it asks for. Empty is unknown.
	Version string
	// Serving, when set, is called once the node serves, and waits until the
	// node may report an update it was installed by: a supervising update
	// keeps the previous build until it is called (ADR-0137 point 4).
	Serving func(ctx context.Context)
	// LegacySupervisor says the node serves under a supervisor from a release
	// before #952, which installs an agent's update but not a release the
	// node staged of itself. The node then does not update itself, and tells
	// the operator to restart the service, after which the node supervises
	// itself with this build.
	LegacySupervisor bool
	// Unsandboxed runs every agent outside the sandbox. It is for pao's own
	// tests, which have no pao binary to sandbox with; pao never sets it.
	Unsandboxed bool
	// ServerEnvKept, when set, stands for paneEnvKept: what of pao's
	// environment the agents' tmux server is given. It is for pao's own tests,
	// whose stand-in harnesses read what the test sets; pao never sets it.
	ServerEnvKept func(name string) bool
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
	// StartEnviron is the environment pao was started with, which a new
	// build's configuration check runs with. Nil is the current one.
	StartEnviron []string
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
	nb := newNodeBackends(drivers)
	// pao's own writes to the managed file are committed on a git-sourced
	// folder (ADR-0140 point 8); a commit that fails is told to the operator
	// once the operator can be told.
	var warnOwnWrite atomic.Pointer[func(kind, text string)]
	nb.Own = ownWrites(&warnOwnWrite)
	if err := nb.checkTriggers(cfg); err != nil {
		return err
	}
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
	for _, name := range cfg.Orchestrator.MCPCredentialEnvs() {
		_ = os.Unsetenv(name)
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
	formats, keptDirs := nb.formats, nb.keptDirs
	retirer := &agenthandle.Retirer{Ledger: handles, Upstreams: proxy}

	reg := registry.New()

	if err := os.MkdirAll(cfg.Orchestrator.StateDir, 0o700); err != nil {
		return err
	}
	if err := conferralGate(cfg); err != nil {
		return err
	}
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
	routes := routingFiles(cfg, opts.ConfigPath, nb.Loader)
	defaults, err := routes.defaults()
	if err != nil {
		return err
	}
	grantStore, err := grants.Open(filepath.Join(cfg.Orchestrator.StateDir, grantsFile))
	if err != nil {
		return err
	}
	// The dispatcher finds the task a one-off works, once the tasks exist.
	var dispatch atomic.Pointer[task.Dispatcher]
	carried := carriedTags(reg, func(agent string) (task.Task, bool) {
		if d := dispatch.Load(); d != nil {
			return d.Svc.RunOf(agent)
		}
		return task.Task{}, false
	})
	tagPolicy := access.TagPolicy{
		Person:    tagPerson(cfg.Orchestrator.Owner, ids.Subjects),
		AdminOnly: func(tag string) bool { return orch().Tags[tag].IsAdminOnly() },
	}
	auth := opts.Authorizer
	if auth == nil {
		// Reach follows the current operator flag even for the node owner.
		reach := tagPolicy
		reach.Person = tagPerson("", ids.Subjects)
		auth = access.Matrix{
			AgentUser:  userIn(reg),
			ProfileTag: func(name string) bool { _, ok := orch().Tags[name]; return ok },
			Policy:     reach,
			Grants:     grantStore,
			Carries:    carried,
			Launched:   launchedBy(reg),
		}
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
	sockDir := filepath.Join(cfg.Orchestrator.StateDir, egress.SocketsDir)
	gateSock := filepath.Join(sockDir, "gate.sock")
	// An agent calls pao as itself with a token minted when its session starts
	// and revoked when the session ends; the MCP address is filled in once the
	// node is listening.
	tokens := agenttoken.New()
	// The token reaches the session through a file only the node user can read,
	// never a command line, which any local user can read. A session that
	// outlived the last run of pao still holds its token (ADR-0051 point 3).
	tokenFiles := egress.AgentTokenFiles{Dir: filepath.Join(cfg.Orchestrator.StateDir, "agent-tokens")}
	if err := tokenFiles.Prepare(); err != nil {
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
	secrets := &runsecret.Store{Dir: filepath.Join(cfg.Orchestrator.StateDir, "run-secrets"), Resolve: egress.ResolveSecret(cfg.Orchestrator, secretValues)}
	if err := secrets.Sweep(); err != nil {
		return fmt.Errorf("sweep run secrets: %w", err)
	}
	fileSecrets := egress.FileSecretsOf(cfg.Orchestrator)
	// Every agent runs behind the egress plane (ADR-0049); pao's MCP is also
	// served on a socket, so a sandboxed agent reaches it through its own
	// network's forward.
	mcpSock := filepath.Join(sockDir, "mcp.sock")
	logins := egress.AccountLogins{Loader: nb.Loader, Config: cfg.Orchestrator, Home: opts.Home}
	if logins.Home == "" {
		logins.Home, _ = os.UserHomeDir()
	}
	// An account login delivered directly reaches its agent as the session's
	// agent token does: through a file only the node user reads, read into the
	// agent's environment before it starts (ADR-0111 point 3).
	loginFiles := egress.AgentTokenFiles{Dir: filepath.Join(cfg.Orchestrator.StateDir, "agent-logins")}
	if err := loginFiles.Prepare(); err != nil {
		return fmt.Errorf("agent logins: %w", err)
	}
	loginValue := egress.ProxySecret(cfg.Orchestrator, secretValues)
	startTags := launchTags(reg)
	// label is an agent's session label. One whose backend gives it a home of
	// its own is told apart from a session left keeping that backend's state
	// in the user's home, whose transcript is not where pao follows it.
	label := func(p core.Profile) string {
		if _, own := drivers[p.Backend].(backend.HarnessHomer); own {
			return sessionLabel(p, "own-home")
		}
		return sessionLabel(p)
	}
	sd := skillDeliverer{o: orch, ids: ids}
	egressPl := egress.NewPlane(egress.Options{
		ProfileMounts: sd.mounts,
		Config:        orch, Self: opts.Self, FromEnv: secretValues, SocketDir: sockDir, MCPSocket: mcpSock,
		Backends: drivers, Logins: logins, KeptDirs: keptDirs, Mode: modeOf(reg, orch),
		Carries: egressTags(reg, dispatch.Load), SSHHosts: sshHostsIn(orch, carried), Unsandboxed: opts.Unsandboxed,
	})
	if err := egressPl.Sweep(); err != nil {
		return fmt.Errorf("sweep egress state: %w", err)
	}
	switch {
	case opts.Unsandboxed:
		slog.Warn("every agent runs outside the sandbox")
		notices.Raise(noticeEgress, "Every agent of this node runs outside the sandbox: each sees pao's home and the node's whole network, and an agent in auto or skip mode is asked as in ask mode.")
	case egressPl.SandboxError() != nil:
		slog.Warn("this node cannot sandbox, so it starts no agent", "reason", egressPl.SandboxError())
		notices.Raise(noticeEgress, fmt.Sprintf("This node cannot sandbox (%v), so it starts no agent. Run pao where it can sandbox, which needs unprivileged user namespaces, to start them.", egressPl.SandboxError()))
	}
	// Launch, adoption and delivery must check the same effective exclusions.
	backendReady := func(p core.Profile) bool {
		if p.ProvisionedLogin && resolveProvisionedLogin(&p, orch()) != nil {
			return false
		}
		l := launch().For(p)
		ms, memory, known := egressPl.HeldMounts(p.Name)
		if !known {
			o := orch()
			var err error
			memory, err = o.MemoryFolder(p.Tags)
			if err != nil {
				return false
			}
			ms = sd.mounts(p)
		}
		if egress.MemoryLaunch(&l, p, ms, memory) != nil {
			return false
		}
		l.PolicyMounted = egressPl.PolicyCheck(p.Name)
		return drivers.Ready(p.WithToolDefaults(defaultTools()), l)
	}
	ctlOpts = append(ctlOpts,
		control.WithEnv(func(agent string) []string {
			if err := tokenFiles.Write(agent, tokens.Mint(agent)); err != nil {
				slog.Error("could not hand an agent its token; its calls to pao will be refused", "agent", agent, "error", err)
				notices.Raise(noticeAgentToken+agent, fmt.Sprintf("Agent %q could not be handed its token as it started, so its calls to pao are refused until it starts again: %v", agent, err))
			} else {
				notices.Clear(noticeAgentToken + agent)
			}
			env := []string{"PAO_AGENT=" + agent, "PAO_GATE_SOCKET=" + gateSock}
			if u := mcpURL.Load(); u != nil {
				env = append(env, backend.EnvMCPURL+"="+*u)
			}
			// Where each file-held secret its launch tags give it is, there
			// or not: whether it is follows the tags it carries, with no
			// relaunch (ADR-0109). One it gains later is named at its next
			// start.
			tags := startTags(agent)
			return append(env, secrets.Env(agent, fileSecrets.Granted(tags))...)
		}),
		control.WithCommand(func(p core.Profile) (string, []string, error) {
			if p.ProvisionedLogin {
				if err := resolveProvisionedLogin(&p, orch()); err != nil {
					return "", nil, err
				}
			}
			// The node's profile defaults apply to every agent where its profile
			// does not give its own (#179).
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
			if err := egress.MemoryLaunch(&l, p, sd.mounts(p), memory); err != nil {
				return "", nil, err
			}
			// An agent given its account's login at the proxy holds no other
			// credential, or it does not start (ADR-0111).
			login, err := logins.Check(p)
			if err != nil {
				return "", nil, err
			}
			l.Login = login
			l.ProxyEnv, l.ProxyFiles = egressPl.ShellAccess(p)
			l.Loopback = o.Loopback(p.Tags)
			s, err := drivers.Command(p, l)
			if err != nil {
				return "", nil, err
			}
			// Its secrets' directory is made before its confinement keeps it,
			// and filled for the tags it carries now.
			if err := secrets.Open(p.Name); err != nil {
				return "", nil, fmt.Errorf("run secrets: %w", err)
			}
			if err := secrets.Sync(p.Name, fileSecrets.Granted(carried(p.Name))); err != nil {
				slog.Warn("an agent's file-held secrets could not all be put in place", "agent", p.Name, "error", err)
			}
			command, env, err := egressPl.WrapStart(p, s)
			if err != nil {
				return "", nil, err
			}
			if secret, envName, _, ok := logins.Direct(p); ok {
				v, err := loginValue(secret)
				if err != nil {
					return "", nil, fmt.Errorf("account %q's login: %w", p.Account, err)
				}
				if err := loginFiles.Write(p.Name, strings.TrimSpace(string(v))); err != nil {
					return "", nil, fmt.Errorf("account %q's login could not be handed to agent %q: %w", p.Account, p.Name, err)
				}
				command = loginFiles.LoadAs(envName, p.Name, command)
			}
			return tokenFiles.Load(p.Name, command), append(env, "PAO_SESSION_LABEL="+label(p)), nil
		}),
		// A backend's start-up question, such as whether to trust the working
		// directory, is answered for every agent: pao provisioned its workdir,
		// whose settings its adapter shuts out (ADR-0033).
		// A menu no prompt answers is put to the operator (ADR-0067 point 3),
		// through the registry made with the gate's notifier below.
		control.WithReady(backendReady),
		// an agent is read as at its input prompt by the glyphs its backend's
		// adapter declares for it
		control.WithInputGlyphs(drivers.InputGlyphs),
		control.WithAsk(func(ctx context.Context, q prompt.Question) error { return prompts.Ask(ctx, q) }),
		control.WithPrompts(func(p core.Profile) []control.Prompt {
			var out []control.Prompt
			for _, q := range drivers.Prompts(p) {
				out = append(out, control.Prompt{About: q.About, Pattern: q.Pattern, Keys: q.Keys, Tries: q.Tries})
			}
			// then what the template knows of its backend's menus (ADR-0065
			// point 15), each checked when the configuration was loaded
			for _, q := range p.Prompts {
				re, err := regexp.Compile(q.Match)
				if err != nil {
					slog.Warn("a profile's start-up prompt does not compile, so it is not answered", "agent", p.Name, "prompt", q.About, "error", err)
					continue
				}
				out = append(out, control.Prompt{About: q.About, Pattern: re, Keys: q.Keys, Tries: q.Tries})
			}
			return out
		}),
		control.WithOnStop(func(agent string) {
			tokens.Revoke(agent)
			if err := tokenFiles.Remove(agent); err != nil {
				slog.Warn("could not remove an agent's token", "agent", agent, "error", err)
			}
			if err := loginFiles.Remove(agent); err != nil {
				slog.Warn("could not remove an agent's login", "agent", agent, "error", err)
			}
			forgetMCP(agent)
			retirer.Stopped(agent)
			if err := secrets.Wipe(agent); err != nil {
				slog.Warn("could not wipe an agent's run secrets", "agent", agent, "error", err)
			}
			if err := egressPl.Stop(agent); err != nil {
				slog.Warn("could not close an agent's egress", "agent", agent, "error", err)
			}
		}))
	// Agents run under a tmux server with only the environment paneEnvKept
	// keeps, not pao's: a server left by an earlier run is brought to the same.
	kept := paneEnvKept
	if opts.ServerEnvKept != nil {
		kept = opts.ServerEnvKept
	}
	term := tmux.New(tmux.WithSocket(cfg.Orchestrator.TmuxSocket), tmux.WithEnv(serverEnv(os.Environ(), kept)))
	if err := term.KeepOnlyEnv(ctx, kept); err != nil {
		return fmt.Errorf("clear the agents' tmux server's environment: %w", err)
	}
	plane := control.New(term, append(ctlOpts, control.WithMessagePrefix(cfg.Orchestrator.MessagePrefix))...)

	reuse := func(ctx context.Context, p core.Profile) error {
		was, err := term.SessionLabel(ctx, p.Name)
		if err != nil {
			return fmt.Errorf("check session for %q: %w", p.Name, err)
		}
		if was != "" && was != label(p) {
			return fmt.Errorf("agent %q has a session from a different profile: end it under \"Left by a restart\" on the Agents page (or stop it), then start it again", p.Name)
		}
		return nil
	}
	node := &nodeRuntime{nb: nb, Plane: plane, sessions: term.Sessions, reuse: func(ctx context.Context, p core.Profile) error {
		exists, err := term.HasSession(ctx, p.Name)
		if err != nil || !exists {
			return err
		}
		return reuse(ctx, p)
	}}
	var rt core.AgentRuntime = node
	router := route.New(reg, rt, rt)
	layer := comm.New(store, router)
	// made before any agent is launched, so the plane's ask always finds it
	prompts = prompt.NewPending(gateNotifier{layer: layer})
	prompts.OnSettled(answeredAt(reg, time.Now))
	// The layer routes by the defaults that belong to their channel's owner.
	defaultsCtl := newDefaultsAPI(defaults, cfg.Orchestrator.Channels, router.Resolve)
	defaultsCtl.by, defaultsCtl.auth = ownersOf(cfg).Resolve(reach.Admin), auth
	layer.SetDefaults(defaultsCtl)
	layer.SetOperatorAccess(func(p core.Profile) bool {
		return access.Allowed(auth, access.Operator, access.Route, access.AgentResource(p.Name, p.Tags))
	})
	// A channel's owner who is not the operator reaches only their own agents through held tags
	// (ADR-0128 point 2, ADR-0012 point 1), and the node's own channel is its
	// owner's (ADR-0078).
	layer.SetPersonAccess(func(person string, p core.Profile) bool {
		return access.Allowed(auth, access.Person(person), access.Route, access.AgentResource(p.Name, p.Tags))
	})
	layer.SetLocalPerson(cfg.Orchestrator.Owner)
	// Every notice is kept in its person's operational folder; their chat is
	// shown those at or above their chat level (ADR-0148).
	folders := operationalFolders(cfg.Orchestrator)
	ensureFolders(folders, ids)
	if err := layer.SetNoticePolicy(cfg.Orchestrator.NoticeQuietHours, cfg.Orchestrator.NoticePerMinute); err != nil {
		return err
	}
	layer.SetNoticeLog(noticeLog{Folders: folders, ids: ids})
	node.layer = layer
	// A host that refuses a secret pao put in is told to the operator, an
	// account's expired login among them (ADR-0111 point 6).
	notifyOperator := func(kind, text string) {
		if err := tellOperators(ctx, layer, core.NewNotice(kind), text); err != nil {
			slog.Warn("could not tell the operator", "error", err)
		}
	}
	warnOwnWrite.Store(&notifyOperator)
	egressPl.WatchRefusals(nb.Loader, cfg.Orchestrator, notifyOperator)
	// An agent's skills are delivered as it starts and kept current while it
	// runs (ADR-0070 points 4 to 7).
	skillsRef := newSkillRefresher(skillDeliverer{o: orch, ids: ids, unconfined: opts.Unsandboxed, held: egressPl.HeldMounts}, reg, cmp.Or(opts.SkillsEvery, DefaultSkillsEvery),
		func(ctx context.Context, text string) {
			if err := tellOperators(ctx, layer, core.NewNotice(core.NoticeConfigRefused), text); err != nil {
				slog.Warn("could not tell the operator of an agent's skills", "error", err)
			}
		},
		func(ctx context.Context, agent, text string) error {
			p, state, ok := reg.Lookup(agent)
			if !ok || state != core.Running {
				return fmt.Errorf("agent %q is not running", agent)
			}
			for _, r := range router.Deliver(ctx, []core.Profile{p}, core.Message{Sender: core.Pao, Text: notifyLabel() + " " + text}) {
				if r.Err != nil {
					return r.Err
				}
			}
			return nil
		})
	skillsRef.notices = notices
	node.skills = skillsRef.atStart
	output := &followers{nb: nb,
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
	// The node's templates, read from the management UI (ADR-0146).
	var templates *templateFiles
	if cfg.Orchestrator.ProfilesDir != "" {
		templates = nb.newTemplateFiles(orch)
	}
	session := func(p core.Profile) (string, error) {
		adapter, ok := drivers[p.Backend].(backend.Resumer)
		if !ok {
			return "", fmt.Errorf("backend does not support resume")
		}
		p, err := nb.resolveTranscript(p)
		if err != nil {
			return "", err
		}
		p.Transcript.Path = expandPath(p.Transcript.Path)
		file := output.binding(p.Name)
		if file == "" {
			return "", errors.New("no conversation recorded for this launch")
		}
		current, err := nb.locateTranscript(p, p.Transcript.Path)
		if err != nil {
			return "", err
		}
		if file != current {
			return "", errors.New("the recorded transcript changed")
		}
		l := launch().For(p)
		o := orch()
		memory, err := o.MemoryFolder(p.Tags)
		if err != nil {
			return "", err
		}
		if err := egress.MemoryLaunch(&l, p, sd.mounts(p), memory); err != nil {
			return "", err
		}
		return adapter.ResumeSession(p, l)
	}
	life := lifecycle{restartChat: restartChat{held: egressPl.HeldMounts, send: layer.AgentRestarted}, session: session, router: router, plane: rt, reg: reg, follow: rt.Output()}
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
	saved, err := routes.streams()
	if err != nil {
		return err
	}
	streams := &streamControl{
		formats: formats, resolve: nb.resolveTranscript,
		layer: layer, reg: reg, views: output.views, level: cfg.Orchestrator.Level, saved: saved,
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
	reportDropped(policy.Dropped)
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
	pending.Owner = userIn(reg)
	pending.Personal = func(owner string) bool {
		admin, _ := tagPolicy.Person(owner)
		return !admin
	}
	pending.MayAnswer = func(owner, agent string) bool {
		p, _, ok := reg.Lookup(agent)
		return ok && p.User == owner && access.Allowed(auth, access.Person(owner), access.Lifecycle, access.AgentResource(agent, p.Tags))
	}
	pending.OnSettled(answeredAt(reg, time.Now))
	decider := pending
	// An agent with a compact policy is watched beside its menus, and
	// prepared and compacted at its policy's moments (ADR-0069).
	sessionWork := &sync.Map{}
	compactState := compactEnv{
		work:  sessionWork,
		gauge: output.gauge, reg: reg, gates: pending, menus: prompts, plane: rt, router: router,
		label: notifyLabel,
		quiet: cmp.Or(opts.CompactQuiet, DefaultCompactQuiet), now: time.Now,
	}
	compactor := &compact.Compactor{Env: compactState,
		Log: compactLog(ctx, layer, output.views, level),
		Tell: func(agent, text string) {
			if err := tellOperators(ctx, layer, core.NewNotice(core.NoticeAgentFailed), text); err != nil {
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
	versions := perConfig(live, versionParts{reg: reg, auth: auth, inEffect: egressPl.ModeInEffect, standing: link, secrets: secretValues,
		taskTags: func(agent string) ([]string, bool) {
			if taskTags == nil {
				return nil, false
			}
			return taskTags(agent)
		}}.of)
	// An agent's own files, in its working directory and its inbox, are its
	// own (ADR-0085, ADR-0086).
	owned := ownedFiles{openRoot: egressPl.OpenFileRoot, roots: agentRoots(reg, filepath.Join(cfg.Orchestrator.StateDir, inboxDir)), kept: keptDirs, fences: paoPlaces(cfg.Orchestrator, opts.ConfigPath, ids),
		workdir: func(agent string) string { p, _, _ := reg.Lookup(agent); return p.Workdir }}
	gt := &gate.Gate{Owner: pending.Owner, Policy: policy, Asker: pending, Live: func() gate.Settings { return versions().gate },
		Owned: owned,
		Mode:  egressPl.ModeInEffect(modeOf(reg, orch)), Rejudged: rejudged(mcpsrv.DefaultServerName)}
	// An upstream's confirmation forms are put to the operator as the gate's
	// questions, for this once alone (ADR-0103).
	for _, u := range upstreams {
		u.WithForms(formConfirmer{gate: gt})
	}
	gateLn, err := gate.Listen(gateSock)
	if err != nil {
		return err
	}
	if err := egress.LinkSocket(gateSock, filepath.Join(cfg.Orchestrator.StateDir, "gate.sock")); err != nil {
		return err
	}
	// The gate socket also takes the limits agents' status lines report
	// (ADR-0110), registered once the budget book exists, before it serves.
	gateMux := http.NewServeMux()
	gateMux.Handle("/", (&gate.Server{Gate: gt, Agents: tokens.Resolve}).Handler())
	gateSrv := &http.Server{Handler: gateMux, ReadHeaderTimeout: 10 * time.Second}

	harvests := harvest.New(filepath.Join(cfg.Orchestrator.StateDir, "harvest"), auth)
	check := nb.tempProfileCheck(orch)
	mgr := &temp.Manager{
		TagPolicy: tagPolicy,
		MaxAgents: func(name string) uint { a, _ := orch().Account(name); return a.MaxAgents },
		Loosens:   loosens(orch),
		Undefined: func(tags []string) (string, bool) { return orch().UndefinedTag(tags) },
		Defined:   func() []string { return slices.Sorted(maps.Keys(orch().Tags)) },
		Launch: func(be string, tags []string) launchcfg.Extra {
			o := orch()
			x := launchcfg.Extra{Tools: o.LaunchToolsOf(tags)}
			if sb, ok := drivers[be].(backend.Sandboxer); ok {
				x.Sandbox = o.SandboxOf(tags, sb.SandboxModes())
			}
			return x
		},
		Registry: reg, Plane: rt, Starter: router, Channels: bindings{layer, output.views, saved},
		Workdirs: &workdir.Provisioner{Root: filepath.Join(cfg.Orchestrator.StateDir, workdir.WorkdirsDir), TempRoot: filepath.Join(cfg.Orchestrator.StateDir, workdir.TempFoldersDir)},
		Sessions: rt.Sessions,
		Harvests: harvests, Auth: auth, Carries: carried,
		LaunchProfiles: func() (*launchcfg.Set, error) {
			o := orch()
			set, err := nb.loadLaunchProfiles(o)
			noteLaunchProfiles(notices, o.ProfilesDir, set, err)
			return set, err
		},
		ResolveLogin: func(p *core.Profile) error {
			if _, ok := drivers[p.Backend].(backend.ProvisionedLogin); !ok {
				return fmt.Errorf("backend %q does not support profile login", p.Backend)
			}
			return resolveProvisionedLogin(p, orch())
		},
		ReleaseLogin: func(p core.Profile) error {
			a, ok := drivers[p.Backend].(backend.ProvisionedLogin)
			if !ok {
				return fmt.Errorf("backend %q cannot release profile login", p.Backend)
			}
			return a.ReleaseProvisioned(p)
		},
		Locate: nb.locate, Transcript: nb.locateTranscript, Check: check, Gate: gt, Follow: rt.Output(),
		CheckOutput: streams.taskOutput,
		NodeOwner:   func() string { return cfg.Orchestrator.Owner }, Person: isPerson(ids),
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
	// Each agent is kept on record while it exists, so a restart takes it
	// back (ADR-0093).
	if mgr.Book, err = temp.LoadBook(filepath.Join(cfg.Orchestrator.StateDir, "temps.json")); err != nil {
		return err
	}

	watch := newWatcher(opts.MirrorPoll)
	watch.formats = formats
	watch.resolve = nb.resolveTranscript
	streamOps := newStreamAPI(auth, streams, watch, ownersOf(cfg))
	standing, err := routes.loadBindingSet(filepath.Join(cfg.Orchestrator.StateDir, "bindings.json"), cfg, layer, subjectExists(ids), func(name string) bool {
		_, _, ok := reg.Lookup(name)
		return ok || mgr.Recorded(name)
	}, func(agent string) string {
		// The agents a restart takes back are registered after the bindings
		// are loaded: their user is read from their record.
		if u := userIn(reg)(agent); u != "" {
			return u
		}
		return mgr.RecordedUser(agent)
	})
	if err != nil {
		return err
	}
	standingOps := newStandingAPI(auth, reg, standing, ownersOf(cfg))
	socket := cfg.Orchestrator.TmuxSocket
	if socket == "" {
		socket = config.DefaultTmuxSocket
	}
	starts := &startTracker{ctx: ctx, entries: make(map[string]*startResult)}
	starts.hookReview = func(ctx context.Context, driver, name string) bool {
		review, ok := drivers[driver].(interface{ AwaitingHookReview(string) bool })
		if !ok {
			return false
		}
		pane, err := term.Capture(ctx, name)
		return err == nil && review.AwaitingHookReview(pane)
	}
	lifeOps := &lifecycleAPI{starts: starts, auth: auth, life: life, socket: socket}
	ops := &mcpOps{reg: reg, thresholds: mgr.Thresholds, profiles: mgr.LaunchProfiles, mgr: mgr, store: harvests, layer: layer, auth: auth, resolve: router.Resolve}
	resolver := mcpsrv.Chain{
		mcpsrv.NewOperatorResolver(token),
		mcpsrv.AgentResolver{Tokens: tokens, Alive: func(agent string) bool {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			return rt.Alive(ctx, agent)
		}},
	}
	tasks := &task.Service{
		TagPolicy: tagPolicy,
		AgentOwner: func(name string) string {
			p, _, ok := reg.Lookup(name)
			if !ok || p.User == "" {
				return ""
			}
			if p.User == cfg.Orchestrator.Owner {
				return access.Operator.String()
			}
			return access.Person(p.User).String()
		},
		CheckProfile: func(name, checkout string, owner access.Subject) error {
			set, err := mgr.LaunchProfiles()
			if err != nil {
				return err
			}
			p, ok := set.Get(name)
			if !ok {
				return errors.New("unknown or unavailable profile. Choose an available profile")
			}
			if p.ShareLogin && owner.Kind != access.KindOperator {
				return errors.New("shared login requires an operator launch")
			}
			if checkout != "" && (p.Fresh.Git == nil || p.Fresh.Git.Dir == "") {
				return errors.New("checkout requires a git source with a directory. Choose a compatible profile or omit checkout")
			}
			return nil
		},
		CheckOutput: func(ch string) error { return streams.taskOutput(cfg.Orchestrator.Owner, ch) },
		Store:       &task.Store{Root: filepath.Join(cfg.Orchestrator.StateDir, "tasks")}, Auth: auth, Carries: carried, Gate: gt,
		HasSecret: taskHasSecret(orch), SecretTags: taskSecretTags(orch), TaskAdmin: taskAdminIn(orch),
		Undefined:  func(tags []string) (string, bool) { return orch().UndefinedTag(tags) },
		Priorities: taskPriorities(orch)}
	output.tasks = tasks
	for _, n := range cfg.Orchestrator.Priorities.Notes() {
		slog.Warn("task priority configuration warning", "note", n)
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
	tasks.Resolve = func(name string) (string, string, string) {
		record, ok := reg.TempOf(name)
		if !ok {
			return "", "", ""
		}
		return tasks.AgentOwner(name), record.Info.Profile, record.Profile.User
	}
	triggers := &trigger.Engine{Resolve: tasks.Resolve, Store: &trigger.Store{Dir: filepath.Join(cfg.Orchestrator.StateDir, "triggers")}, Tasks: tasks, Gate: gt}
	if opts.ConfigPath != "" {
		triggers.Store.Live = live
		if err := triggers.Reconcile(); err != nil {
			return err
		}
	}
	ownership := taskGrants{tasks: tasks, triggers: triggers, previous: cfg}
	applied := func(next *config.Config) {
		if err := ownership.update(ctx, next); err != nil {
			slog.Error("task grant revocation", "error", err)
		}
		if err := triggers.Reconcile(); err != nil {
			slog.Error("reload triggers", "error", err)
		}
		if err := policy.SetBuiltin(mcpsrv.GateRules(mcpsrv.DefaultServerName, offeredTools(next.Orchestrator)...)...); err != nil {
			slog.Error("reload: the gate's rules for pao's own tools were left as they were", "error", err)
		}
		if srv := mcpServers.Load(); srv != nil {
			srv.Refresh(ctx)
		}
		for _, a := range reg.All() {
			skillsRef.refresh(ctx, a.Profile.Name)
		}
	}
	unapplied := []string{"channels"}
	var admin *nodeadmin.Service
	if opts.ConfigPath != "" {
		writer := config.NewStore(opts.ConfigPath, nb.Loader, live)
		writer.Unapplied = unapplied
		writer.CheckCandidate = func(ld config.Loader, next *config.Config) error {
			candidate := nb
			candidate.Loader = ld
			_, _, err := candidate.checkLoaded(opts.ConfigPath, next)
			return err
		}
		admin = &nodeadmin.Service{LogDir: cfg.Orchestrator.StateDir, Store: writer, Gate: gt, Carries: carried,
			TierOf:          func(tags []string) config.NodeTier { return orch().NodeTierOf(tags) },
			Warn:            func(_ context.Context, kind, text string) { notifyOperator(kind, text) },
			UpstreamHistory: &nodeadmin.FileHistory{Path: filepath.Join(cfg.Orchestrator.StateDir, "mcp-upstreams-removed.json")},
			Probe:           egressPl.ProbeSecret,
			Running:         egressPl.RunningSecret,
			SecretEnv: func(name, env string) (string, bool) {
				// A variable is read once, at start, for the entry as it was then.
				sec, ok := cfg.Orchestrator.Secret(name)
				if !ok || sec.Env != env {
					return "", false
				}
				v, ok := secretValues[name]
				return v, ok
			},
		}
	}
	triggers.NodeAdmin = admin
	mounts := mountView{reg: reg, plane: egressPl}
	mcpServer := mcpsrv.New(ops, resolver, mcpsrv.WithNodeAdmin(admin, func() {
		applied(live.Current())
		// A tag's mounts the change edited wait for the agents running with
		// it to restart, and are said (ADR-0144).
		if lines := mounts.announce(); len(lines) > 0 {
			notifyOperator(core.NoticeNode, strings.Join(lines, "\n"))
		}
	}), mcpsrv.WithMounts(mounts), mcpsrv.WithAuthorizer(auth), mcpsrv.WithGate(gt), mcpsrv.WithProxy(proxy),
		mcpsrv.WithTasks(tasks), mcpsrv.WithReportTurn(func(agent string, meta map[string]any) string {
			p, _, ok := reg.Lookup(agent)
			if !ok {
				return ""
			}
			return drivers.ReportTurn(p, meta)
		}), mcpsrv.WithTriggers(triggers), mcpsrv.WithExec(execs),
		mcpsrv.WithFiles(ownFiles{owned}), mcpsrv.WithFileSender(fileSender{owned: owned, layer: layer}), mcpsrv.WithAnswered(func(agent string) {
			if reg.ClearStale(agent) {
				slog.Info("an agent taken back after the restart reached pao on a new link, so it is no longer marked stale", "agent", agent)
			}
		}))
	mcpServers.Store(mcpServer)
	mcpHandler := mcpServer.Handler()

	var localOpts []adminapi.Option

	// The features the chat commands and the admin API share, each deciding
	// what its caller reaches (#1142).
	acceptance := answers.NewTaskAcceptance(tasks, notifyLabel, layer)
	answerOps := answers.Service{Gate: decider, Waiting: pending, Tasks: acceptance, Menus: prompts}
	agentOps := agentops.Service{
		Owners: ownersOf(cfg),
		Reach:  reach.Agents{Auth: auth, Lookup: reg.Lookup, Instance: reg.Instance}, Temps: mgr, Registry: reg, Store: harvests,
		Listed: reg.All, Mode: gt.Mode, KeptDirs: nb.keptDirs,
		Modes: agentModer{reg: reg, remode: mgr.Remode, view: modeView(reg, orch, egressPl.ConfinedNow)},
		Views: browserViews{handles: handles, upstreams: proxy},
	}
	catalogOps := catalog.Service{
		Tags: nb.tagsOf(reg, orch, grantStore), Profiles: nb.launchCatalogOf(mgr, defaultTools),
		Policy: tagPolicy,
	}
	chatOps := chatapi.Features{StreamFeature: streamOps, BindFeature: standingOps, AgentFeature: agentOps, AnswerFeature: answerOps, CatalogFeature: catalogOps, LifeFeature: lifeOps}

	budgetCtx, stopBudget := context.WithCancel(ctx)
	defer stopBudget()
	go egress.WatchLoginExpiries(budgetCtx, nb.Loader, cfg.Orchestrator, notifyOperator, time.Now)
	book := nb.newBudget(budgetCtx, cfg, layer, opts.BudgetReader)
	output.budgetReader = nb.workspaceReader(cfg.Orchestrator, book)
	gateMux.Handle("POST "+budget.ReportPath, budget.ReportHandler(book, agentAccount(reg)))
	// Set before any surface serves, so no create can race the hook.
	sessions := &taskSessions{life: life, exited: term.AgentGone, release: node.ReleaseIfGone, remnants: map[string]bool{}}
	fleet := taskFleet{reg: reg, turns: layer, unavailable: func(name string) bool { return sessions.unavailable(ctx, name) }}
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
	dispatch.Store(dispatcher)
	warnAs := func(kind string) func(text string) {
		return func(text string) {
			if err := tellOperators(budgetCtx, layer, core.NewNotice(kind), text); err != nil {
				slog.Warn("could not warn the operator", "error", err)
			}
		}
	}
	warnOperators := warnAs(core.NoticeTaskWaiting)
	dispatcher.OneOffs = taskOneOffs{nb: nb, mgr: mgr, egress: egressPl, orch: cfg.Orchestrator, warn: warnOperators}
	dispatcher.NodeOwner = cfg.Orchestrator.Owner
	dispatcher.UserOf = func(agent string) string {
		p, _, _ := reg.Lookup(agent)
		return p.User
	}
	dispatcher.SecretPath = secrets.Path
	triggers.Warn, triggers.Tell = warnAs(core.NoticeTriggerFailed), remindOwner(layer, notifyLabel)
	localOpts = append(localOpts, adminapi.WithTriggers(triggersAPI{triggers}))
	dispatcher.Injected = func(secret string) (string, []string, bool) {
		r := egress.InjectRule(cfg.Orchestrator, secret)
		if r == nil {
			return "", nil, false
		}
		return r.Env, r.Hosts, true
	}
	dispatcher.Holds = egressPl.Holds
	dispatcher.Warn = warnOperators
	taskToolReach := newTaskTools(auth, cfg.Orchestrator.MCPUpstreams)
	dispatcher.Tools = taskToolReach
	dispatcher.Liveness = taskLiveness{reg: reg, thresholds: mgr.Thresholds}
	dispatcher.MaxAttempts = cmp.Or(cfg.Orchestrator.Tasks.MaxAttempts, config.DefaultMaxAttempts)
	dispatcher.WaitWarnAfter = cmp.Or(cfg.Orchestrator.Tasks.WaitWarnAfter, config.DefaultWaitWarnAfter)
	dispatcher.Responsive = taskResponsiveness{asking: askingAgents(pending, prompts), reg: reg, after: cmp.Or(cfg.Orchestrator.Tasks.UnresponsiveAfter, config.DefaultUnresponsiveAfter), now: time.Now}
	dispatcher.FolderClash = cfg.Orchestrator.FolderClash
	dispatcher.Gone = sessions.gone
	tasks.Changed, tasks.Tell = dispatcher.Kick, fleet.Tell
	tasks.Notify = notifyOwner(dispatcher.UserOf, cfg.Orchestrator.Owner, layer, notifyLabel)
	tasks.Acceptance = acceptance
	tasks.Deliver = func(ctx context.Context, agent, owner, text string) error {
		return fleet.Deliver(ctx, agent, owner, notifyLabel()+" "+text)
	}
	metricsToken, err := readMetricsToken(cfg.Orchestrator.Metrics.TokenFile, token)
	if err != nil {
		return err
	}
	localOpts = append(localOpts, adminapi.WithBudget(budgetJSON(book)), adminapi.WithMetrics(metrics.Events), adminapi.WithMetricsToken(metricsToken))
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
		channelConfig = &channelConfigAPI{nb: nb,
			path: opts.ConfigPath, running: slices.Clone(cfg.Orchestrator.Channels), startEnv: startEnv, adapters: adapters,
			claims: newClaimTokens(time.Now), senders: sendersOn(ids),
			isAgent:      func(name string) bool { _, _, ok := reg.Lookup(name); return ok },
			ownerChanged: clearFormerOwners(standing, streams, defaults),
			pending:      ownerChangesAt,
		}
		layer.SetClaimer(channelConfig)
		chatOps.ChannelFeature = chanconf.Service{Store: chatChannels{channelConfig}}
		localOpts = append(localOpts, adminapi.WithChannelConfig(chanconf.Service{Store: channelConfig}), adminapi.WithRestartCheck(channelConfig.RestartCheck))
	}
	layer.SetCommands(chatOps)
	// The user surface (ADR-0162): /me and its API on a listener of their
	// own, running the same features for the person signed in.
	ui := cfg.Orchestrator.UI
	serveUsers := ui.UserListen != "" || opts.UserListener != nil
	userSessions := newUserSessions(ui)
	var userSurface *userapi.Server
	if serveUsers {
		features := userapi.Features{Agents: agentOps, Life: lifeOps, Watch: streamOps, Answers: answerOps, Catalog: catalogOps,
			Tasks: taskAPI{svc: tasks, live: taskLiveness{reg: reg, thresholds: mgr.Thresholds}}}
		if channelConfig != nil {
			features.Conversations = chatOps.ChannelFeature
		}
		userSurface = userapi.New(userapi.Config{CodeTTL: ui.UserCodeTTL, Origins: ui.UserOrigins, TrustedProxies: ui.UserProxyPrefixes, ClientHeader: ui.UserClientHeader, Heartbeat: 15 * time.Second},
			features, knownPeople{ids}, layer, userSessions, webui.MeHandler())
		localOpts = append(localOpts, adminapi.WithUserSessions(userSessions))
	}
	var restartCheck func() error
	if channelConfig != nil {
		restartCheck = channelConfig.RestartCheck
	}
	localOpts = append(localOpts, adminapi.WithNotices(noticesAPI{store: notices, probe: atMostEvery(noticeProbeEvery(opts.NoticeProbe), time.Now, nb.noticeProbe(notices, orch, mgr.LaunchProfiles, restartCheck))}))
	uiSessions := operatorSessions(cfg)
	docsSite, err := docsite.New(docs.Pages)
	if err != nil {
		return err
	}
	docsHandler := docsSite.Handler()
	localOpts = append(localOpts, adminapi.WithQuestions(func() []apitypes.QuestionJSON { return answerOps.Questions(reach.Admin) }), adminapi.WithPrompts(answerOps), adminapi.WithLaunchProfiles(func() ([]apitypes.LaunchProfileJSON, error) { return catalogOps.LaunchProfiles(ctx, reach.Admin) }), adminapi.WithLaunchProfileFailures(launchProfileFailuresOf(cfg.Orchestrator.ProfilesDir, mgr)), adminapi.WithTags(func() ([]apitypes.TagJSON, error) { return catalogOps.HeldTags(ctx, reach.Admin) }), adminapi.WithBundles(nb.bundlesOf(orch, reg, mgr, grantStore, ids, func(ctx context.Context) ([]task.Entry, error) { return tasks.List(ctx, access.Operator) })), adminapi.WithChannels(channelsOf(cfg.Orchestrator.Providers, cfg.Orchestrator.Channels)))
	restartCh := make(chan struct{}, 1)
	var updating atomic.Bool // the restart asked for installs an update
	askRestart := func() {
		select {
		case restartCh <- struct{}{}:
		default: // a restart is already on its way
		}
	}
	selfNotify := func(ctx context.Context, n *core.Notice, text string) {
		if err := tellOperators(ctx, layer, n, text); err != nil {
			slog.Warn("could not tell the operator about a self-update", "error", err)
		}
	}
	// What the self-update says while the node runs is that it could not
	// update (ADR-0148 point 1).
	updateFailed := func(ctx context.Context, text string) { selfNotify(ctx, core.NewNotice(core.NoticeUpdateFailed), text) }
	updates := newNodeUpdates(cfg.Orchestrator.SelfUpdate, cfg.Orchestrator.StateDir, opts, updateFailed, func(*update.Staged) {
		slog.Info("pao stopping to update itself")
		updating.Store(true)
		askRestart()
	})
	localOpts = append(localOpts, adminapi.WithNodeUpdates(updates))
	localOpts = append(localOpts, adminapi.WithRestart(askRestart))
	if admin != nil {
		// An agent's restart (ADR-0137 point 4) is asked a moment after it is
		// allowed, so the agent hears that it was before pao's tools stop.
		admin.RestartNode = func() { time.AfterFunc(agentRestartDelay, askRestart) }
		admin.RestartCheck = restartCheck
		admin.Restarts = &nodeadmin.RestartGuard{Path: filepath.Join(cfg.Orchestrator.StateDir, agentRestartsFile)}
		// An agent's update (ADR-0137 point 4) stops the node as a restart
		// does; pao run installs it before starting again.
		admin.UpdateNode = keepUpdate(UpdatePath(cfg.Orchestrator.StateDir), func() {
			updating.Store(true)
			time.AfterFunc(agentRestartDelay, askRestart)
		})
		admin.Version = opts.Version
		admin.LatestRelease = update.Latest
	}
	if templates != nil {
		localOpts = append(localOpts, adminapi.WithProfiles(templates))
	}
	localOpts = append(localOpts, adminapi.WithSkills(skillsView(orch, reg, ids, skillsRef)))
	localOpts = append(localOpts, adminapi.WithBackends(backendsOf(reg, mgr)), adminapi.WithLaunchProfile(launchProfileOf(orch, reg, mgr)))
	localOpts = append(localOpts, adminapi.WithCaveats(caveatSource{reg: reg, settings: gt.Live, cannotConfine: egressPl.SandboxError(), confined: egressPl.ConfinedNow, mode: gt.Mode}.caveats))
	modes := modeView(reg, orch, egressPl.ConfinedNow)
	localOpts = append(localOpts, adminapi.WithAgentMode(agentOps))
	localOpts = append(localOpts, adminapi.WithMounts(mounts), adminapi.WithNodeLog(cfg.Orchestrator.StateDir))
	localOpts = append(localOpts, adminapi.WithAgentTags(agentTagger{policy: tagPolicy, reg: reg, retag: mgr.Retag, pause: func(ctx context.Context, agent string, lost []string) {
		err := ownership.apply(ctx, func(a task.Authority, tags []string) string {
			if a.Grantor == access.Agent(agent).String() {
				for _, tag := range tags {
					if slices.Contains(lost, tag) {
						return tag
					}
				}
			}
			return ""
		})
		if err != nil {
			slog.Error("pause tasks on agent tag removal", "error", err)
		}
		dispatcher.PauseRunsOn(ctx, agent, lost)
	}, changed: mcpServer.Refresh, skills: skillsRef.refresh,
		announceMounts: egressPl.AnnounceMounts,
		drivers:        nb.Drivers(),
		memory:         memoryIn(orch),
		required:       requiredIn(orch),
		remember:       egress.MemoryLoss{Registry: reg, Pause: dispatcher.PauseRunOf, Restart: life.restartSession, Tell: func(text string) { notifyOperator(core.NoticeAgentFailed, text) }}.Lost}))
	// A reload puts a new configuration in effect whole or not at all
	// (ADR-0120). What reads the configuration at each use sees it at once;
	// what is made from it once is made again here, and the operator is told
	// what changed (point 6).
	reloader := &Reloader{nb: nb,
		Path: opts.ConfigPath,
		Live: live,
		// The channel layer, its scopes and its provider mappings are made
		// once, at start.
		Unapplied: unapplied,
		Applied:   applied,
	}
	reload := func() (Reloaded, error) {
		got, err := reloader.Reload()
		if err != nil {
			slog.Warn("reload refused", "error", err)
			return got, err
		}
		// A tag's mounts changed for agents running with it wait for their
		// next start, and are said (ADR-0144).
		got.Mounts = mounts.announce()
		slog.Info("reloaded", "applied", got.Applied)
		if len(got.Applied) > 0 {
			notifyOperator(core.NoticeConfigReloaded, reloadReport(got))
		}
		return got, nil
	}
	if opts.ConfigPath != "" {
		localOpts = append(localOpts, adminapi.WithReload(reloadAPI(reload)))
		// The UI's sync is the command's (ADR-0135), then this reload.
		localOpts = append(localOpts, adminapi.WithConfigSync(configSyncer{folder: nb.configFolder(opts.ConfigPath), reload: reload}))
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
						notifyOperator(core.NoticeConfigRefused, err.Error())
					}
				}
			}
		}()
	}
	uploads := upload.New(cfg.Orchestrator.StateDir, int64(cfg.Orchestrator.UIUploadMaxMB)<<20, reg, rejects, layer.ReceiveAsOperator)
	go uploads.Clean(ctx)
	localOpts = append(localOpts, adminapi.WithUploads(uploads.Handler(upload.Operator)))

	srv, err := adminapi.New(layer, token, append([]adminapi.Option{adminapi.WithDecider(answerOps), adminapi.WithTemp(agentOps), adminapi.WithStream(streamOps), adminapi.WithStanding(standingOps), adminapi.WithWatch(streamOps), adminapi.WithLifecycle(lifeOps), adminapi.WithRejected(rejectedAPI{rejects}), adminapi.WithTasks(taskAPI{svc: tasks, live: taskLiveness{reg: reg, thresholds: mgr.Thresholds}}), adminapi.WithIdentity(identityAPI{s: ids, providers: providerNames(cfg.Orchestrator.Providers), owners: channelOwners(cfg.Orchestrator.Channels), tagged: taggedBy(reg, mgr), reaches: layer.Reaches, folders: &folders}),
		adminapi.WithDefaults(defaultsCtl), adminapi.WithGrants(grantsAPI{store: grantStore, removed: func(subject, removedTag string) error {
			return ownership.apply(ctx, func(a task.Authority, tags []string) string {
				if a.Grantor != subject {
					return ""
				}
				who, err := access.ParseSubject(subject)
				if err != nil || who.Kind != access.KindAgent {
					return ""
				}
				holder := access.Holder{Policy: tagPolicy, Auth: auth, Carries: carried}
				for _, tag := range tags {
					if tag == removedTag && !holder.Holds(who, access.Route, tag) {
						return tag
					}
				}
				return ""
			})
		}, changed: mcpServer.Refresh}), adminapi.WithRemembered(policy), adminapi.WithFences(policy),
		adminapi.WithMount("/mcp", mcpHandler),
		// The management UI (ADR-0047), on this same listener: its session is the
		// operator's, opened with the operator token.
		adminapi.WithSessions(uiSessions), adminapi.WithMount(webui.Prefix, webui.Handler(uiSessions, token)),
		// The docs embedded in the binary, at /docs: the pages of the running version.
		adminapi.WithMount(docsite.Prefix, docsHandler),
		adminapi.WithNode(lifeOps.withStarts(nb.nodeInfo(cfg.Orchestrator.Node, opts.Version, reg, tasks.Store, modes, defaultTools, mgr.Thresholds, mounts.ofAgent)))}, localOpts...)...)
	if err != nil {
		return err
	}
	if admin != nil {
		installOperations(admin, srv.Handler(), token, opts.ConfigPath, operatorEnvironment{ops: ops, tasks: tasks, target: func(ctx context.Context, id string) (task.Task, error) {
			e, err := tasks.Get(ctx, access.Operator, id)
			return e.Task, err
		}})
	}
	layer.AddChannel(srv.Channel())

	table := opts.Adapters
	if table == nil {
		table = builtin.Table()
	}
	shared := egress.SharedLogins{Term: term, Tasks: tasks, Tell: func(text string) { notifyOperator(core.NoticeSharedLoginWithdrawn, text) }, StopSession: life.stopSharedSession}
	if err := shared.Load(ctx, cfg.Orchestrator.StateDir); err != nil {
		return fmt.Errorf("withdraw the shared logins of agent files: %w", err)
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
		follow:   adoptedOutput{output},
		resolve:  nb.resolveTranscript,
		running:  reg.Adopt,
		egress:   egressPl,
	}.adopt(ctx)
	if err != nil {
		return fmt.Errorf("take back running agents: %w", err)
	}
	// Sessions it could not take back are surfaced to be ended or collected,
	// never left running with nothing to manage them.
	mgr.Leave(found.why)
	for _, agent := range found.stale {
		reg.MarkStale(agent)
	}
	if err := egressPl.Prune(func(agent string) bool { return slices.Contains(found.adopted, agent) }); err != nil {
		return fmt.Errorf("sweep egress state: %w", err)
	}
	found.log()
	if err := tokenFiles.Prune(found.keep()); err != nil {
		return fmt.Errorf("agent tokens: %w", err)
	}
	if err := loginFiles.Prune(found.keep()); err != nil {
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
	// What mounts left behind that no live agent owns is checked for once
	// the agents still running are known, and reported (ADR-0144).
	if lines := mounts.announce(); len(lines) > 0 {
		notifyOperator(core.NoticeNode, strings.Join(lines, "\n"))
	}
	if ls := mounts.startupLeftovers(); len(ls) > 0 {
		notifyOperator(core.NoticeMountLeftovers, fmt.Sprintf("pao found %d mount leftover(s) that no live agent owns: `pao mounts list` shows them and `pao mounts clean` removes them.", len(ls)))
	}
	// An agent with a handle that the node no longer has, registered or kept
	// on record, was removed while pao was not running: its per-agent state is
	// dropped too. Then waiting handles are tried, now and from time to time.
	retirer.Sweep(func(agent string) bool {
		_, _, registered := reg.Lookup(agent)
		return registered || mgr.Recorded(agent)
	})
	go retirer.Run(ctx)
	go egress.KeepSecretsInStep(ctx, secrets, fileSecrets, carried)
	adapters, err := wireChannels(cfg, creds, table, layer, ids, rejects)
	if err != nil {
		return err
	}
	if channelConfig != nil {
		channelConfig.providers = adapters
	}
	// Every channel is known now: the agents taken back are bound to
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
			read, name := egress.ReadSecret(cfg.Orchestrator, secretValues), sp.Secret
			c.Token = func() (string, error) {
				b, err := read(name)
				return strings.TrimSpace(string(b)), err
			}
		}
		box.speech, box.maxSeconds = c, sp.MaxSeconds
		box.echo = sp.Echo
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
	// Recover live and stopped launch records and bind notice channels
	// before resolving old owners. Neither scheduler has started yet.
	if err := ownership.apply(ctx, nil); err != nil {
		return fmt.Errorf("migrate task ownership: %w", err)
	}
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
	if text := found.notice(); text != "" {
		if err := tellOperators(ctx, layer, core.NewNotice(core.NoticeRestart), text); err != nil {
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
	egressPl.SetListen(ln.Addr().String())
	mcpLn, err := gate.Listen(mcpSock)
	if err != nil {
		return fmt.Errorf("mcp socket: %w", err)
	}
	if err := egress.LinkSocket(mcpSock, filepath.Join(cfg.Orchestrator.StateDir, "mcp.sock")); err != nil {
		return err
	}
	mcpMux := http.NewServeMux()
	mcpMux.Handle("/mcp", mcpHandler)
	mcpSrv := &http.Server{Handler: mcpMux, ReadHeaderTimeout: 10 * time.Second}

	serveErr := make(chan error, 4)
	go func() { serveErr <- httpSrv.Serve(ln) }()
	var userSrv *http.Server
	if userSurface != nil {
		uln := opts.UserListener
		if uln == nil {
			if uln, err = net.Listen("tcp", ui.UserListen); err != nil {
				_ = httpSrv.Close()
				return fmt.Errorf("ui.user_listen: %w", err)
			}
		}
		userSrv = userapi.NewHTTPServer(userSurface.Handler())
		go func() { serveErr <- userSrv.Serve(uln) }()
		slog.Info("pao serving the user UI", "listen", uln.Addr().String(), "behind_proxy", len(ui.UserProxyPrefixes) > 0)
	}
	go func() { serveErr <- mcpSrv.Serve(mcpLn) }()
	go func() { serveErr <- gateSrv.Serve(gateLn) }()
	go book.Run(budgetCtx, cfg.Orchestrator.Budget.Poll)
	dispatcher.Start(budgetCtx, opts.DispatchEvery)
	auto := &autoRestart{execs: execs, life: life, env: compactState, tasks: tasks, orch: orch, tell: notifyOperator,
		idle: func(ctx context.Context, p core.Profile) bool {
			reporter, ok := drivers[p.Backend].(backend.ContextReporter)
			if !ok {
				return false
			}
			pane, err := term.Capture(ctx, p.Name)
			if err != nil || !prompt.AtInput(pane, drivers.InputGlyphs(p)) {
				return false
			}
			return endedTurn(output.binding(p.Name), reporter.ContextReader(), reg.LastInput(p.Name))
		}}
	go auto.run(budgetCtx)
	triggerEvery := opts.TriggerEvery
	if triggerEvery <= 0 {
		triggerEvery = time.Minute
	}
	go triggers.Run(budgetCtx, triggerEvery)
	go skillsRef.run(budgetCtx)
	hooks := &logHooks{orch: orch, agents: reg.All, carried: carried, person: tagPolicy.Person, send: func(ctx context.Context, a registry.AgentView, m core.Message) {
		if attempted, err := router.DeliverIfRunning(ctx, a, m); err != nil {
			slog.Warn("log hook delivery failed", "agent", a.Profile.Name, "error", err)
		} else if !attempted {
			slog.Debug("log hook batch skipped during restart, stop or agent change", "agent", a.Profile.Name)
		}
	}}
	go hooks.run(budgetCtx)
	slog.Info("pao serving", "node", cfg.Orchestrator.Node, "listen", ln.Addr().String(), "agents", len(reg.All()))
	// The node also updates its own build itself, outside any agent's
	// confinement (#952). Once the node serves and has reported any update
	// it was installed by, it looks for a newer release on its schedule; a
	// staged one stops the node as an agent's update does.
	go func() {
		servingThenReport(budgetCtx, opts.Serving, UpdatePath(cfg.Orchestrator.StateDir), admin, func(ctx context.Context, agent, text string) {
			if _, err := router.Route(ctx, core.Target{Kind: core.ByName, Value: agent}, core.Message{Sender: core.Pao, Kind: core.MessageSystemEvent, Text: text}); err != nil {
				slog.Warn("node update: the outcome could not be told to the agent that asked", "agent", agent, "error", err)
			}
		})
		reportSelfUpdate(budgetCtx, cfg.Orchestrator.StateDir, selfNotify)
		close(updates.started)
		if auto := updates.scheduled(budgetCtx); auto != nil {
			auto.Run(budgetCtx, selfUpdateFirstLook)
		}
	}()

	restarting := false
	select {
	case err := <-serveErr:
		_ = gateSrv.Close()
		_ = mcpSrv.Close()
		_ = httpSrv.Close()
		if userSrv != nil {
			_ = userSrv.Close()
			userSurface.Close()
		}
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
	if userSrv != nil {
		// Closed, not drained: a person's watch holds its request open, and
		// the sessions end with the node anyway. A code still being sent
		// is stopped.
		_ = userSrv.Close()
		userSurface.Close()
	}
	err = httpSrv.Shutdown(shutdown)
	if errors.Is(err, context.DeadlineExceeded) {
		// A client still holds a stream open; that is not a failure to stop.
		_ = httpSrv.Close()
		err = nil
	}
	stopAdapters()
	adaptersWG.Wait()
	if restarting && err == nil {
		if updating.Load() {
			return ErrUpdate
		}
		return ErrRestart
	}
	return err
}

// agentRestartsFile records, in the state directory, the restarts agents
// made, for the restart-loop guard.
const agentRestartsFile = "agent-restarts.json"

// agentRestartDelay is how long after an agent's restart is allowed the node
// is asked to stop, so the tool's answer reaches the agent first.
const agentRestartDelay = time.Second

// ErrRestart is what Run returns when it stopped because the operator asked
// pao to restart: the caller starts it again.
var ErrRestart = errors.New("pao was asked to restart")

// surface reports what a kill harvested to whoever asked for it: to each
// operator privately, never to a group, or to an agent as a message from pao.
func surface(layer *comm.Layer, router *route.Router) temp.Surface {
	return func(ctx context.Context, who access.Subject, text string) {
		switch who.Kind {
		case access.KindOperator:
			if err := tellOperators(ctx, layer, core.NewNotice(core.NoticeAgent), text); err != nil {
				slog.Warn("could not report a harvest to the operator", "error", err)
			}
		case access.KindAgent:
			if _, err := router.Route(ctx, core.Target{Kind: core.ByName, Value: who.Name}, core.Message{Sender: core.Pao, Kind: core.MessageSystemEvent, Text: text}); err != nil {
				slog.Warn("could not report a harvest to the requesting agent", "agent", who.Name, "error", err)
			}
		}
	}
}

// followers runs one mirror per agent, started the first time the agent is
// up, and sends what the agent says to the human.
type followers struct {
	// bound tracks the file actually read by each live follower. A fresh
	// launch must not resume a previous conversation found during backlog.
	bound        map[string]string
	nb           nodeBackends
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
		delete(f.bound, name)
	}
	if f.gauge != nil {
		f.gauge.Forget(name)
	}
	if f.forget != nil {
		f.forget(name)
	}
}

type adoptedOutput struct{ *followers }

func (a adoptedOutput) Follow(p core.Profile) { a.follow(p, true) }
func (f *followers) Follow(p core.Profile)    { f.follow(p, false) }

func (f *followers) binding(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bound[name]
}

func (f *followers) follow(p core.Profile, adopted bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.seen[p.Name]; f.seen == nil || ok {
		return
	}
	ctx, cancel := context.WithCancel(f.ctx)
	f.seen[p.Name] = cancel
	if f.bound == nil {
		f.bound = make(map[string]string)
	}
	bind := func(file string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if ctx.Err() == nil {
			f.bound[p.Name] = file
		}
	}

	levels := p.EffectiveLevels()
	path := expandPath(p.Transcript.Path)
	var backlog func(core.Entry)
	live := f.reader(p, path)
	plain, _ := f.formats.lookup(p.Transcript.Format)
	m := &mirror.Mirror{
		Reader:        live,
		BacklogReader: plain,
		History: func(file string) func(core.Entry) {
			if adopted {
				bind(file)
			}
			if plain == nil {
				return nil
			}
			return f.reportHistory(p, live, file, backlog)
		},
		Poll:    f.poll,
		OnError: func(err error) { slog.Warn("transcript read error", "agent", p.Name, "error", err) },
	}
	if f.reg != nil {
		// Recover calls and the last write before judging any agent silent.
		var open []string
		backlog = func(e core.Entry) { open = openCalls(open, e) }
		m.CaughtUp = func(written time.Time) { f.reg.Recovered(p.Name, open, written) }
	}

	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		err := m.FollowFile(ctx, path, mirror.FromEnd, func(file string, e core.Entry) {
			bind(file)
			// Any line the agent writes is activity, shown to the human or not.
			f.reg.Touch(p.Name, time.Now(), false)
			noteCall(f.reg, p.Name, e)
			if e.Kind == core.KindOther && e.IsError && !e.Sidechain {
				if f.tasks != nil {
					key := f.nb.Drivers().FailedTurn(p, m.Reader, file, e)
					if err := f.tasks.NoteInterruption(p.Name, key); err != nil {
						slog.Warn("could not record interrupted task", "agent", p.Name, "error", err)
					}
				}
				// A failed turn is a notice for this agent's stderr, never
				// a reply from the agent or a reason to resend the task.
				text := fmt.Sprintf("Agent %q: %s", p.Name, e.Text)
				if _, err := f.layer.NotifyAgent(ctx, p.Name, core.Message{Sender: core.Pao, Text: text, Notice: agentNotice(core.NoticeAgentFailed, p.Name)}); err != nil {
					slog.Warn("could not report a failed turn", "agent", p.Name, "error", err)
				}
				return
			}
			at := func(level int) (core.Message, bool) { return f.nb.entryMessage(p, e, levels, level) }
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
	turns, ok := f.nb.Drivers()[p.Backend].(backend.TaskTurns)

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
	cr, ok := f.nb.Drivers().ContextReaders()[p.Compact.Reader]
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

// reportDropped warns of each stored rule loading the policy took out. A rule
// for a removed exec tool is dropped whatever its scope or command, so it is
// told apart first: it may carry no command at all.
func reportDropped(dropped []gate.Rule) {
	for _, r := range dropped {
		if action.LegacyExec(r.Tool) {
			// The per-grant exec tools are gone (ADR-0074 point 5): what was
			// remembered for one is asked again, and remembered on its host.
			slog.Warn("dropped a remembered approval for a removed exec tool", "tool", r.Tool)
			continue
		}
		// A scope from a later pao (ADR-0091): the command is asked again.
		slog.Warn("dropped a remembered approval with a scope this pao does not know", "tool", r.Tool, "binary", r.Command.Binary, "scope", r.Scope)
	}
}

func operatorSessions(cfg *config.Config) *webauth.Sessions {
	ui := cfg.Orchestrator.UI
	return webui.NewSessions(ui.OperatorSessionTTL, ui.SecureCookie)
}

// tagPerson treats the configured owner as an operator even on older records.
func tagPerson(owner string, subjects func() ([]identity.Subject, error)) func(string) (bool, []string) {
	return func(name string) (bool, []string) {
		if name == "" {
			return false, nil
		}
		if name == owner {
			return true, nil
		}
		people, err := subjects()
		if err != nil {
			slog.Warn("could not read people for tag policy", "error", err)
			return false, nil
		}
		for _, person := range people {
			if person.Name == name {
				return person.Operator, person.Tags
			}
		}
		return false, nil
	}
}

func newUserSessions(ui config.UI) *webauth.Sessions {
	return userapi.NewSessions(ui.UserSessionTTL, len(ui.UserProxyPrefixes) > 0)
}
