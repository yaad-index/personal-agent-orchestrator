// Package config loads pao's two configs (ADR-0001 point 4): the orchestrator
// config (this node and where its agents' profiles live) and the per-agent
// profiles. Unknown keys are an error, so a typo is not silently ignored.
package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/rotate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

// AutoRestart permits a resume at a safe point (ADR-0142, ADR-0146 point 5).
// Enabled is the node's setting; Profiles overrides it for the agents started
// from a named profile.
type AutoRestart struct {
	Enabled  bool            `yaml:"enabled"`
	Profiles map[string]bool `yaml:"profiles"`
	// Agents was the switch by configured agent name. It is kept as the node
	// it was written as, so it is refused at load whenever its key is present,
	// even empty or null.
	Agents yaml.Node `yaml:"agents,omitempty"`
}

// Allows reports whether an agent started from profile may be resumed
// automatically.
func (a AutoRestart) Allows(profile string) bool {
	if on, ok := a.Profiles[profile]; ok {
		return on
	}
	return a.Enabled
}

// UI configures operator browser sessions.
type UI struct {
	// OperatorSessionTTL defaults to 12 hours when zero.
	OperatorSessionTTL time.Duration `yaml:"operator_session_ttl"`
	// SecureCookie forces the Secure flag on the operator cookie behind a TLS-terminating proxy.
	SecureCookie bool `yaml:"secure_cookie"`
	// UserListen is the address of the user surface, /me and its API
	// (ADR-0162); empty serves none.
	UserListen string `yaml:"user_listen,omitempty"`
	// UserOrigins lists the exact browser origins allowed on the user listener.
	UserOrigins []string `yaml:"user_origins,omitempty"`
	// UserTrustedProxies lists proxy addresses or networks for the user listener.
	UserTrustedProxies []string `yaml:"user_trusted_proxies,omitempty"`
	// UserProxyPrefixes holds the validated addresses for the user listener.
	UserProxyPrefixes []netip.Prefix `yaml:"-"`
	// UserClientHeader names the client IP header trusted from those user listener proxies.
	UserClientHeader string `yaml:"user_client_header,omitempty"`
	// UserCodeTTL is how long a sign-in code lasts; 10 minutes when zero.
	UserCodeTTL time.Duration `yaml:"user_code_ttl,omitempty"`
	// UserSessionTTL is how long a person's sign-in lasts; 12 hours when zero.
	UserSessionTTL time.Duration `yaml:"user_session_ttl,omitempty"`
}

// Orchestrator is the node-level config. Sources, channels, routing and
// credentials join it as the milestones that need them land.
type Orchestrator struct {
	UI               UI             `yaml:"ui"`
	NoticeQuietHours string         `yaml:"notice_quiet_hours,omitempty"`
	NoticePerMinute  uint           `yaml:"notice_per_minute,omitempty"`
	AutoRestart      AutoRestart    `yaml:"auto_restart"`
	EgressLAN        []netip.Prefix `yaml:"egress_lan,omitempty"`
	// Node names this node.
	Node string `yaml:"node"`
	// Managed names the file pao manages beside this one (ADR-0055): the
	// settings the management UI sets, in the same form. A relative path is
	// resolved against the directory of the orchestrator config. Unset, it is
	// managed.yaml beside this file (ADR-0082 point 2); "none" turns it off,
	// and pao then writes no configuration at all.
	Managed string `yaml:"managed"`
	// managedChannels are the names of the channels the managed file defines.
	managedChannels map[string]bool
	// AgentsDir named the directory of agent files. Agent files are withdrawn
	// (ADR-0146): the setting, and any agent file in agents/ beside this file,
	// are refused at load. It is kept as the node it was written as, so the
	// setting is refused whenever its key is present, even empty or null.
	AgentsDir yaml.Node `yaml:"agents_dir,omitempty"`
	// ProfilesDir holds the profiles, one YAML file each, named by the file. A relative path is
	// resolved against the directory of the orchestrator config.
	ProfilesDir string `yaml:"profiles_dir"`
	// StateDir holds pao's own state (the message store). A relative path is
	// resolved against the directory of the orchestrator config.
	StateDir string `yaml:"state_dir"`
	// Logs is how pao rotates the logs it keeps: the node log, and each
	// person's notices.jsonl in their operational folder (ADR-0148).
	Logs Logs `yaml:"logs"`
	// Metrics configures GET /metrics on the local channel (ADR-0156).
	Metrics Metrics `yaml:"metrics"`
	// Owner is the person who owns the node. The operator acts for them: an
	// agent the operator spawns belongs to them unless the spawn names another
	// user (ADR-0078).
	Owner string `yaml:"owner"`
	// Listen is the address of the local channel. It must be a loopback
	// address; exposing it further is the operator's own choice and is not
	// supported yet. Default 127.0.0.1:7744.
	Listen string `yaml:"listen"`
	// TokenEnv names the environment variable that holds the channel's bearer
	// token. The token itself never lives in a config file.
	TokenEnv string `yaml:"token_env"`
	// TmuxSocket names pao's tmux server socket. Default "pao".
	TmuxSocket string `yaml:"tmux_socket"`
	// MessageWindow is how many recent messages the id map keeps. Default 500.
	MessageWindow int `yaml:"message_window"`
	// Level is the verbosity level agent output is mirrored to the human at
	// (ADR-0008). Default 1.
	Level int `yaml:"level"`
	// MessagePrefix is how a message an agent reads carries its sender: off,
	// the default, name or channel (ADR-0058 point 10). An agent's profile may
	// say otherwise.
	MessagePrefix string `yaml:"message_prefix"`
	// NotifyLabel marks a notice pao sends of its own accord, a task's change
	// or a reminder, as an automated notification (ADR-0061 point 3). Default
	// DefaultNotifyLabel.
	NotifyLabel string `yaml:"notify_label"`
	// UnattendedTags are the tags a task may run under standing authorization
	// with (ADR-0062 point 8): an operator-owned task, every tag of which is
	// listed, runs its in-scope calls on a one-off without the gate asking.
	// Empty, the default, means no task does. Configure the deny rules for a
	// tag's tools before listing it.
	UnattendedTags []string `yaml:"unattended_tags"`
	// Hosts are the hosts the exec tool reaches, by user@address (ADR-0074
	// point 3): how pao connects to each. A tag's exec block names the hosts
	// it reaches, and the commands it may run there (point 2).
	Hosts map[string]action.Conn `yaml:"hosts"`
	// SSH is the named keys and host keys a confined agent's own ssh
	// connects with (ADR-0104 point 5, ADR-0163). Nil gives no agent ssh.
	SSH *SSHKeys `yaml:"ssh"`
	// Tags are the capability bundles, by tag (ADR-0065 point 1). A tag
	// defined nowhere is an empty bundle.
	Tags map[string]Bundle `yaml:"tags"`
	// Skills is the global skills source (ADR-0070 point 1): a directory with
	// an index, the base every agent's skills are looked up in. A relative
	// path is resolved against the directory of the orchestrator config.
	// Defaults to skills/ beside the configuration file when present.
	Skills string `yaml:"skills"`
	// Gate configures the approval gate (ADR-0004).
	Gate Gate `yaml:"gate"`
	// Temp configures agents (ADR-0006).
	Temp Temp `yaml:"temp"`
	// Tasks are the settings of how tasks are run.
	Tasks Tasks `yaml:"tasks"`
	// ProfileDefaults apply to every agent profile that does not say otherwise,
	// an agent's included (#179).
	ProfileDefaults ProfileDefaults `yaml:"profile_defaults"`
	// Providers are the platform connections channels are carried on, defined
	// here only (ADR-0058 point 1).
	Providers []Provider `yaml:"providers"`
	// Channels are the human fronts to bring up beyond the local channel
	// (ADR-0020 point 6), each one conversation on a provider (ADR-0058 point 2).
	Channels []Channel `yaml:"channels"`
	// MCPUpstreams are the MCP servers pao reaches as a client and offers tools of
	// on its own MCP surface (ADR-0024).
	MCPUpstreams []MCPUpstream `yaml:"mcp_upstreams"`
	// MCPBindable is the operator's reservation for URL server bindings.
	MCPBindable MCPBindable `yaml:"mcp_bindable,omitempty"`
	// Bindings are the standing bindings: who follows an agent besides the
	// conversation it is answering (ADR-0029 point 3).
	Bindings []Binding `yaml:"bindings"`
	// Accounts are the accounts the node's agents draw on (ADR-0015 point 3,
	// ADR-0035). A profile names one by its name.
	Accounts []Account `yaml:"accounts"`
	// Budget is how the accounts' figures are kept read.
	Budget Budget `yaml:"budget"`
	// SelfUpdate is whether and how the node updates its own build to a newer
	// published release (docs/self-update.md).
	SelfUpdate SelfUpdate `yaml:"self_update"`
	// Priorities are the priorities a task may carry (ADR-0113). Empty is
	// high (exempt from the budget), normal and low, normal the default.
	Priorities Priorities `yaml:"priorities"`
	// Secrets are the secrets a task may name, each held orchestrator-side and
	// resolved only at run (ADR-0036 point 3, extending ADR-0015 point 4).
	Secrets []Secret `yaml:"secrets"`
	// Speech is where a voice note or an audio file is transcribed (ADR-0066
	// point 4): an OpenAI-compatible transcription endpoint. Unset, voice is
	// refused with a reason and audio never leaves the node.
	Speech *Speech `yaml:"speech"`
	// InboxDays is how long media kept for agents stays in the inbox
	// (ADR-0066 point 2). Default 30.
	InboxDays int `yaml:"inbox_days"`
	// InboxMaxMB is the largest file, in megabytes, taken into the inbox; a
	// larger one is refused and its sender told. A channel whose service
	// hands a bot less refuses past its own limit. Default 20, at most
	// MaxInboxMaxMB.
	InboxMaxMB int `yaml:"inbox_max_mb"`
	// UIUploadMaxMB limits each browser upload in MiB. Default 4096, maximum
	// 1 << 30. Changes require a restart.
	UIUploadMaxMB int `yaml:"ui_upload_max_mb"`
	// OutboundFiles is what an agent may send its user and how large, per
	// platform and per kind (ADR-0118 point 7); the sizes are also the
	// command path's.
	OutboundFiles OutboundFiles `yaml:"outbound_files"`
}

// Secret is one secret a task may name. Its value is in the daemon's
// environment or in a file, never in this config.
type Secret struct {
	// Name is how a task names it.
	Name string `yaml:"name"`
	// Env names the variable in the daemon's environment that holds it.
	Env string `yaml:"env"`
	// File is the path of a file that holds it. A relative path is resolved
	// against the config file's directory.
	File string `yaml:"file"`
	// Inject, when set, puts the secret into an agent's calls through the
	// egress proxy instead of giving the agent its value (ADR-0049). The hosts
	// it may go to are set here, by the operator, never by the task that names
	// the secret: a task can be written by an agent.
	Inject *SecretInject `yaml:"inject"`
	// Tags are the tags that give the secret: an agent has it only while it
	// carries one of them, and a task may name it only if it carries one
	// (ADR-0044 point 2). Empty gives it to no agent, though any task may
	// name it.
	Tags []string `yaml:"tags"`
	// Confine is the node's secrets directory when File lies in it, and the
	// file is then read within it: a link there never leads the read out
	// (ADR-0137 point 6). It is set as the configuration is read.
	Confine string `yaml:"-" json:"-"`
}

// ReadFile reads the value of a file secret. A file in the node's secrets
// directory is read within that directory, so a link in it that leads out is
// refused rather than followed.
func (s Secret) ReadFile() ([]byte, error) {
	if s.Confine == "" {
		return os.ReadFile(s.File)
	}
	rel, err := filepath.Rel(s.Confine, s.File)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("%s is outside the secrets directory %s", s.File, s.Confine)
	}
	root, err := os.OpenRoot(s.Confine)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	b, err := root.ReadFile(rel)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.File, err)
	}
	return b, nil
}

// SecretInject is where an injected secret may go and how the agent names it.
type SecretInject struct {
	// Hosts are the exact hosts the value is filled in for.
	Hosts []string `yaml:"hosts"`
	// Env is the variable the agent is given the placeholder in.
	Env string `yaml:"env"`
}

// Secret returns the secret named name.
func (o Orchestrator) Secret(name string) (Secret, bool) {
	for _, s := range o.Secrets {
		if s.Name == name {
			return s, true
		}
	}
	return Secret{}, false
}

// Account is one account agents draw on. Whether it is metered is a
// declaration that must be made (ADR-0035 point 2): an account that leaves it
// out is refused, so an account is never unmetered by omission.
type Account struct {
	MaxAgents uint `yaml:"max_agents,omitempty"`
	// LoginOwner is the PAO user allowed to reuse the service user's native login.
	LoginOwner string `yaml:"login_owner,omitempty"`
	// WorkspaceID pins a native subscription login to one provider workspace.
	WorkspaceID string `yaml:"workspace_id,omitempty"`
	// Name is how a profile names the account.
	Name string `yaml:"name"`
	// Metered says the account has a budget pao reads. False declares it
	// unmetered: its agents are never held back for budget.
	Metered *bool `yaml:"metered"`
	// Reader names how a metered account's figure is read. It is required on a
	// metered account and refused on an unmetered one.
	Reader string `yaml:"reader,omitempty"`
	// Credentials is the path of the file the reader reads the account's
	// credential from, kept orchestrator-side (ADR-0015 point 4): for a reader
	// of a backend's login, that backend's credentials file for the login. A
	// relative path is resolved against the config file's directory.
	Credentials string `yaml:"credentials,omitempty"`
	// Login, when set, is the account's long-lived login token, held as a
	// node secret and put into its agents' calls at pao's egress proxy: each
	// agent holds only a placeholder (ADR-0111).
	Login *AccountLogin `yaml:"login,omitempty"`
}

// WeeklyOnly reports whether the configured meter has only a weekly window.
func (a Account) WeeklyOnly() bool { return Loader{}.WeeklyOnly(a) }

// AccountLogin is an account's long-lived login token.
type AccountLogin struct {
	// Secret names the node secret holding the token. It is the account's
	// alone: no task names it and no run is given it.
	Secret string `yaml:"secret"`
	// Deliver is how its agents are given it, chosen explicitly (ADR-0111
	// point 2): LoginDirect gives each the token and keeps pao out of the
	// provider connection; LoginProxy gives each a placeholder and fills the
	// token in at pao's egress proxy.
	Deliver string `yaml:"deliver"`
	// Issued is the day the token was issued, YYYY-MM-DD: its expiry is told
	// to the operator ahead of time from it.
	Issued string `yaml:"issued"`
}

// How an account's login is delivered (ADR-0111 points 3 and 4).
const (
	LoginDirect = "direct"
	LoginProxy  = "proxy"
)

// LoginIssuedLayout is how an account login's issue day is written.
const LoginIssuedLayout = "2006-01-02"

// AccountLogin returns the login of the account named account, if it has one.
func (o Orchestrator) AccountLogin(account string) (AccountLogin, bool) {
	a, ok := o.Account(account)
	if !ok || a.Login == nil {
		return AccountLogin{}, false
	}
	return *a.Login, true
}

// BoundToAccount reports whether the secret named name is an account's login
// token, which no task may name and no run is given (ADR-0111 point 2).
func (o Orchestrator) BoundToAccount(name string) bool {
	return name != "" && slices.ContainsFunc(o.Accounts, func(a Account) bool { return a.Login != nil && a.Login.Secret == name })
}

// Budget is how accounts' figures are kept read.
type Budget struct {
	// Poll is how often each metered account is read. Default 5m. How an
	// agent's headroom is judged from the figure is the agent's own, in its
	// profile's budget.
	Poll time.Duration `yaml:"poll"`
	// MaxStale is how old the last good figure may grow while reads fail for a
	// reason that passes (a rate limit, a server error, no connection) before
	// the account is at fault. Default 15m; never less than Poll.
	MaxStale time.Duration `yaml:"max_stale"`
	// Recheck is how soon a failed read is tried again, until the operator is
	// told. Default 1m, or Poll if that is shorter; never more than Poll.
	Recheck time.Duration `yaml:"recheck"`
	// NotifyAfter is how many reads in a row must fail before the operator is
	// told the account is at fault. Default 5.
	NotifyAfter int `yaml:"notify_after"`
}

// SelfUpdate is the node updating its own build. The node does it itself,
// outside any agent's confinement: it looks for a newer release, stages and
// verifies it, checks the configuration with it, swaps it in and keeps the
// previous build until the new one serves.
type SelfUpdate struct {
	// Auto turns the automatic update on. Off by default: the operator opts in.
	Auto bool `yaml:"auto"`
	// Every is how often to look for a newer release. Default 6h, at least 5m.
	Every time.Duration `yaml:"every"`
	// Pin, when set, is the one release the node runs (pao-vMAJOR.MINOR.PATCH):
	// it updates to the pin when that is newer than what runs and never past
	// it. Empty follows the latest release.
	Pin string `yaml:"pin"`
}

// The self-update defaults and floor.
const (
	DefaultSelfUpdateEvery = 6 * time.Hour
	MinSelfUpdateEvery     = 5 * time.Minute
)

// The budget defaults.
const (
	DefaultBudgetPoll     = 5 * time.Minute
	DefaultBudgetMaxStale = 15 * time.Minute
	DefaultBudgetRecheck  = time.Minute
	DefaultBudgetNotify   = 5
)

// Account returns the account named name.
func (o Orchestrator) Account(name string) (Account, bool) {
	for _, a := range o.Accounts {
		if a.Name == name {
			return a, true
		}
	}
	return Account{}, false
}

func (o Orchestrator) withWorkspace(p core.Profile) core.Profile {
	a, _ := o.Account(p.Account)
	p.WorkspaceID = a.WorkspaceID
	return p
}

// CheckAccount reports whether a profile's account is one this node has. A
// profile that names none passes: its agent has no readable budget, which the
// budget reader treats as a fault, never as unmetered (ADR-0035 point 3).
func (o Orchestrator) CheckAccount(name string) error {
	if name == "" {
		return nil
	}
	if _, ok := o.Account(name); !ok {
		return fmt.Errorf("account %q is not a configured account", name)
	}
	return nil
}

// Binding subscribes a destination to an agent's stream at a level (ADR-0029
// point 3).
type Binding struct {
	// Agent is the agent followed, by name.
	Agent string `yaml:"agent"`
	// Stream is the stream followed: "stdout", the agent's output, which is the
	// default, or "stderr", pao's gate questions and notices about the agent
	// (ADR-0029 point 4).
	Stream string `yaml:"stream"`
	// To is the destination, by name: group:<name>, private:<subject>,
	// private:<subject>@<channel> or channel:local (ADR-0029 point 1).
	To string `yaml:"to"`
	// Level is the verbosity level the destination is shown the stream at, read
	// against the agent's level map (ADR-0008), or "log": every kind, and the
	// messages delivered to the agent too. Default: the node's level. stdout
	// only: stderr is not shown by level.
	Level BindingLevel `yaml:"level"`
	// Prefix, when set, is put before every message the binding sends, in place
	// of the agent's name (ADR-0029 point 5). At most MaxPrefix characters.
	// stdout only.
	Prefix string `yaml:"prefix"`
}

// BindingLevel is a binding's level: a number, or "log", which is core.LevelLog.
type BindingLevel int

// LevelLog is the word for the highest level, core.LevelLog.
const LevelLog = "log"

// UnmarshalYAML reads a number or "log".
func (l *BindingLevel) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode && n.Value == LevelLog {
		*l = BindingLevel(core.LevelLog)
		return nil
	}
	var i int
	if err := n.Decode(&i); err != nil {
		return fmt.Errorf("level must be a number or %q", LevelLog)
	}
	*l = BindingLevel(i)
	return nil
}

// The streams a binding may follow (ADR-0023 point 1).
const (
	// StreamStdout is an agent's output.
	StreamStdout = "stdout"
	// StreamStderr is pao's gate questions and notices about an agent.
	StreamStderr = "stderr"
)

// MaxPrefix is the longest prefix a binding may carry (ADR-0029 point 5).
const MaxPrefix = 10

// The kinds of destination (ADR-0029 point 1).
const (
	DestGroup   = "group"
	DestPrivate = "private"
	DestChannel = "channel"
)

// Destination is a parsed destination name.
type Destination struct {
	// Kind is DestGroup, DestPrivate or DestChannel.
	Kind string
	// Name is the group's name, the subject's name or the channel's name.
	Name string
	// Channel qualifies a private destination by the channel it is on; empty
	// leaves it to the subject's one channel.
	Channel string
}

// String is the destination's name.
func (d Destination) String() string {
	s := d.Kind + ":" + d.Name
	if d.Channel != "" {
		s += "@" + d.Channel
	}
	return s
}

// ParseDestination reads a destination name. It checks the form only: whether the
// group, subject or channel exists is checked where they are known.
func ParseDestination(s string) (Destination, error) {
	kind, rest, ok := strings.Cut(s, ":")
	if !ok {
		return Destination{}, fmt.Errorf("destination %q must be group:<name>, private:<subject>[@<channel>] or channel:<name>", s)
	}
	d := Destination{Kind: kind, Name: rest}
	if kind == DestPrivate {
		d.Name, d.Channel, _ = strings.Cut(rest, "@")
		if strings.Contains(rest, "@") && !channelNamePattern.MatchString(d.Channel) {
			return Destination{}, fmt.Errorf("destination %q: channel %q is not a channel name", s, d.Channel)
		}
	}
	switch kind {
	case DestGroup, DestChannel:
		if !channelNamePattern.MatchString(d.Name) {
			return Destination{}, fmt.Errorf("destination %q: %q is not a %s name", s, d.Name, kind)
		}
	case DestPrivate:
		if !namePattern.MatchString(d.Name) {
			return Destination{}, fmt.Errorf("destination %q: %q is not a subject name", s, d.Name)
		}
	default:
		return Destination{}, fmt.Errorf("destination %q: kind %q must be %s, %s or %s", s, kind, DestGroup, DestPrivate, DestChannel)
	}
	return d, nil
}

// MCPUpstream configures one upstream MCP server (ADR-0024 points 1 and 7).
type MCPUpstream struct {
	// Name is the server's name: it begins every pao-side name of its tools, as
	// "<name>__<tool>", so it holds no underscore.
	Name string `yaml:"name"`
	// URL is the server's streamable HTTP endpoint. A server has a URL or a
	// Command, not both.
	URL string `yaml:"url"`
	// Command starts a local server that pao talks to over its standard input
	// and output: the program and its arguments. The process is pao's, never an
	// agent's, and it is given only PATH, HOME and LANG from pao's environment,
	// with the secret where SecretEnv says.
	Command []string `yaml:"command"`
	// CredentialEnv names the environment variable holding the bearer token pao
	// presents to an HTTP server, if it needs one. The token never lives in a
	// file and is never given to an agent. Secret is the other way to give one.
	CredentialEnv string `yaml:"credential_env"`
	// Secret names one of the node's secrets as the server's credential
	// (ADR-0053 point 1). A secret named here is this server's alone: no task
	// may name it, and no other server gets it.
	Secret string `yaml:"secret"`
	// Header is the request header an HTTP server takes the secret in. Empty is
	// Authorization, given as "Bearer <secret>"; any other header is given the
	// secret as it is.
	Header string `yaml:"header"`
	// SecretEnv is the environment variable a local server takes the secret in.
	SecretEnv string `yaml:"secret_env"`
	// OAuth is an HTTP server's credential as an OAuth 2.0 refresh token that
	// pao renews access tokens with (ADR-0102), in place of secret or
	// credential_env.
	OAuth *UpstreamOAuth `yaml:"oauth"`
	// Forms marks a server whose confirmation forms pao puts to the operator
	// (ADR-0103), naming the server's answers to allow and to refuse one call.
	// pao tells no other server it can answer a form.
	Forms *UpstreamForms `yaml:"forms"`
	// PerAgent marks a server that keeps state for each agent apart (ADR-0100):
	// pao opens a session per agent and names the agent on it. It is for an HTTP
	// server that only pao can use: one with a credential pao holds, or one on
	// this host's loopback, with no agent on the host (the operator's to ensure).
	PerAgent bool `yaml:"per_agent"`
	// View marks a per-agent server that shows each agent's session to a person,
	// such as a browser's screen: the operator may ask it for a short link to one
	// agent's (ADR-0101). At most one server is marked.
	View bool `yaml:"view"`
	// Tools are the server's tools pao offers, by the server's own tool name. A
	// tool the server has and this does not name is not offered.
	Tools map[string]UpstreamTool `yaml:"tools"`
}

// UpstreamForms are the answers, in the server's own form, that allow one call
// and that refuse it (ADR-0103 point 1). A form that doesn't offer both, as
// the choices of its one field, is declined.
type UpstreamForms struct {
	Allow string `yaml:"allow"`
	Deny  string `yaml:"deny"`
}

// UpstreamOAuth is an upstream's OAuth 2.0 credential (ADR-0102 point 1).
type UpstreamOAuth struct {
	// AuthURL is the provider's authorization endpoint, where the operator
	// grants access once.
	AuthURL string `yaml:"auth_url"`
	// TokenURL is the provider's token endpoint, where pao gets access tokens.
	TokenURL string `yaml:"token_url"`
	// Scopes are the scopes asked for.
	Scopes []string `yaml:"scopes"`
	// ClientID is the client's id. It is not a secret.
	ClientID string `yaml:"client_id"`
	// ClientSecret names one of the node's secrets as the client's secret.
	ClientSecret string `yaml:"client_secret"`
	// RefreshToken names one of the node's secrets, held in a file, as the
	// refresh token. pao writes it when the operator authorizes and when the
	// provider replaces it.
	RefreshToken string `yaml:"refresh_token"`
	// RedirectURL is the loopback address the provider sends the operator's
	// browser back to. Empty is DefaultRedirectURL.
	RedirectURL string `yaml:"redirect_url"`
}

// DefaultRedirectURL is where the provider sends the operator's browser back to
// when an upstream names no redirect_url. Nothing need listen there: the
// operator pastes the address the browser lands on.
const DefaultRedirectURL = "http://localhost:8976/callback"

// Secrets are the names of the node's secrets the credential is made of.
func (o *UpstreamOAuth) Secrets() []string {
	if o == nil {
		return nil
	}
	return []string{o.ClientSecret, o.RefreshToken}
}

// UpstreamTool is how pao offers one upstream tool. Both fields are the
// operator's: nothing the upstream server says about its tool decides them.
type UpstreamTool struct {
	// Tags are the tool's tags in the access matrix (ADR-0012 point 3).
	Tags []string `yaml:"tags"`
	// Risk is the risk level the approval gate reads a call of the tool at
	// (ADR-0004 point 2). Empty leaves it unclassified, so every call is asked.
	Risk gate.Risk `yaml:"risk"`
}

// MaxToolName is the longest pao-side tool name: the limit MCP clients hold a tool
// name to.
const MaxToolName = 64

// ToolName is the pao-side name of an upstream server's tool.
func ToolName(upstream, tool string) string { return upstream + "__" + tool }

// Provider configures one platform connection, which carries channels
// (ADR-0058 point 1). It is defined in the configuration only, never by the UI.
type Provider struct {
	// Name is the provider's name: lowercase letters, digits, '-' or '_',
	// unique among the node's providers.
	Name string `yaml:"name"`
	// Kind selects an adapter compiled into this build.
	Kind string `yaml:"kind"`
	// CredentialEnv names the environment variable that holds the provider's
	// credential. The credential itself never lives in a config file.
	CredentialEnv string `yaml:"credential_env,omitempty"`
	// CredentialSecret names one of the node's secrets as the provider's
	// credential instead (ADR-0057 point 2, the provider's by ADR-0058 point
	// 1). A provider names one or the other. Either way, where the value is
	// read from is this provider's alone (ADR-0057 point 3).
	CredentialSecret string `yaml:"credential_secret,omitempty"`
	// Options are the adapter's own settings; only the adapter interprets them.
	Options map[string]any `yaml:"options,omitempty"`
}

// Channel configures one channel: one conversation of one owner, carried on a
// provider (ADR-0058 point 2, ADR-0021 points 1 and 2).
type Channel struct {
	// AddedBy records a personal claim, independently of admin assignment.
	AddedBy string `yaml:"added_by,omitempty"`
	// ID is the channel's numeric id, positive and unique, assigned once and never
	// reused: it names the channel in every composite message id.
	ID int `yaml:"id"`
	// Name is the channel's name, the namespace of its bindings.
	Name string `yaml:"name"`
	// Provider names the provider the channel is carried on.
	Provider string `yaml:"provider"`
	// Owner is the subject the channel belongs to. Only the owner's inbound is
	// acted on; anyone else's is rejected and recorded.
	Owner string `yaml:"owner"`
	// Target is the one conversation the channel is: TargetPrivate for the
	// owner's private conversation with the channel, a group's id, or a topic
	// of a group as "<group id>/<topic id>". Inbound from any other
	// conversation is rejected and recorded, and the channel's output goes
	// there alone.
	Target string `yaml:"target"`
	// Groups are the group conversations the channel serves (ADR-0028 point 1).
	// A group not listed here is refused. If the platform moves a conversation to
	// a new id, the new id is not listed and the group is refused until it is.
	Groups []Group `yaml:"groups,omitempty"`
}

// TargetPrivate is the target of a channel that is its owner's private
// conversation with it.
const TargetPrivate = "private"

// TargetGroup returns the group a channel's target is in, and the topic within
// it if the target is a topic. ok is false for a private target.
func (c Channel) TargetGroup() (group, topic string, ok bool) {
	if c.Target == TargetPrivate || c.Target == "" {
		return "", "", false
	}
	group, topic, _ = strings.Cut(c.Target, "/")
	return group, topic, true
}

// MembersOperators is the member policy that admits only subjects routed as the
// operator (ADR-0028 point 2). It is the only policy there is.
const MembersOperators = "operators"

// Group admits one group conversation on a channel (ADR-0028 points 1 and 2).
type Group struct {
	// ID is the platform's own id for the conversation, the one a reply to it
	// goes to. It is what the group is admitted and delivered by.
	ID string `yaml:"id"`
	// Name is the operator's handle for the group: lowercase letters, digits,
	// '-' or '_', unique among the node's groups. It names the group wherever pao
	// shows it to the operator, such as the record of rejected inbound.
	Name string `yaml:"name"`
	// Members is the group's member policy: who may act in it.
	Members string `yaml:"members"`
	// Topics names some of the group's topics, on a platform that splits a group
	// into topics (ADR-0038 point 10). Every topic of an admitted group is served
	// whether it is named or not; a named one is also a destination, group:<name>.
	Topics []Topic `yaml:"topics,omitempty"`
}

// Topic names one topic of an admitted group (ADR-0038 point 10). It has no
// member policy of its own: its readers are its group's.
type Topic struct {
	// ID is the platform's own id for the topic within its group.
	ID string `yaml:"id"`
	// Name is the operator's handle for the topic, unique among the node's
	// groups and topics, in the same form as a group's name.
	Name string `yaml:"name"`
}

// Names returns the names the group gives the node's destinations: its own, and
// each of its named topics'.
func (g Group) Names() []string {
	out := []string{g.Name}
	for _, t := range g.Topics {
		out = append(out, t.Name)
	}
	return out
}

var (
	upstreamNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	toolNamePattern     = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	channelNamePattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	envNamePattern      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// reservedChannelNames are names the node itself uses for a channel.
var reservedChannelNames = map[string]bool{"local": true}

// channelSource is the channels one configuration file defines.
type channelSource struct {
	path     string
	channels []Channel
}

// checkChannels validates the channels of every file that defines some, as one
// list: a name, id, group or topic used twice is an error whether the two are in
// one file or in two (ADR-0055 point 3), and the error names where each is.
func checkChannels(providers []Provider, sources ...channelSource) error {
	ids, names, groupNames := map[int]string{}, map[string]string{}, map[string]string{}
	// carried holds each provider by name, and each conversation on one with
	// the channel that is it.
	carried := map[string]string{}
	for _, p := range providers {
		carried[p.Name] = ""
	}
	var errs problems
	for _, src := range sources {
		errs.add(checkChannelsOf(src, carried, ids, names, groupNames))
	}
	return errors.Join(errs...)
}

// checkProviders validates the node's providers (ADR-0058 point 1).
func checkProviders(path string, ps []Provider) error {
	var errs problems
	names := map[string]int{}
	for i, p := range ps {
		at := fmt.Sprintf("%s: providers[%d]", path, i)
		switch {
		case !channelNamePattern.MatchString(p.Name):
			errs.report("%s: name %q must be lowercase letters, digits, '-' or '_', at most 32", at, p.Name)
		case p.Kind == "":
			errs.report("%s: kind is required", at)
		case (p.CredentialEnv == "") == (p.CredentialSecret == ""):
			errs.report("%s: name the credential with credential_env or credential_secret, one of them", at)
		case p.CredentialEnv != "" && !envNamePattern.MatchString(p.CredentialEnv):
			errs.report("%s: credential_env must name an environment variable", at)
		}
		if prev, dup := names[p.Name]; dup {
			errs.report("%s: name %q is already providers[%d]", at, p.Name, prev)
		}
		names[p.Name] = i
	}
	return errors.Join(errs...)
}

// KindOf is the adapter kind of the provider a channel is carried on, empty if
// it names none configured.
func KindOf(providers []Provider, c Channel) string {
	for _, p := range providers {
		if p.Name == c.Provider {
			return p.Kind
		}
	}
	return ""
}

// Provider returns the provider named name.
func (o Orchestrator) Provider(name string) (Provider, bool) {
	for _, p := range o.Providers {
		if p.Name == name {
			return p, true
		}
	}
	return Provider{}, false
}

func checkChannelsOf(src channelSource, carried map[string]string, ids map[int]string, names, groupNames map[string]string) error {
	var errs problems
	for i, c := range src.channels {
		at := fmt.Sprintf("%s: channels[%d]", src.path, i)
		switch {
		case c.ID < 1:
			errs.report("%s: id must be a positive integer", at)
		case !channelNamePattern.MatchString(c.Name):
			errs.report("%s: name %q must be lowercase letters, digits, '-' or '_', at most 32", at, c.Name)
		case reservedChannelNames[c.Name]:
			errs.report("%s: name %q is reserved", at, c.Name)
		}
		if prev, dup := ids[c.ID]; dup {
			errs.report("%s: id %d is already channel %s", at, c.ID, prev)
		}
		if prev, dup := names[c.Name]; dup {
			errs.report("%s: name %q is already used at %s", at, c.Name, prev)
		}
		ids[c.ID], names[c.Name] = fmt.Sprintf("%q at %s", c.Name, at), at
		// On one provider, a conversation is one channel's, and an owner has at
		// most one private channel, so an inbound is placed in one channel
		// (ADR-0058 point 2).
		if _, ok := carried[c.Provider]; !ok {
			errs.report("%s: provider %q is not configured", at, c.Provider)
		}
		// A sender was bound under a channel's name before it was bound under
		// its provider's; a channel with another provider's name would make
		// the one name mean both.
		if _, ok := carried[c.Name]; ok && c.Name != c.Provider {
			errs.report("%s: name %q is a provider's, and the channel is carried on %q; a channel may share a name only with its own provider", at, c.Name, c.Provider)
		}
		key := c.Provider + "\x00" + c.Target
		if c.Target == TargetPrivate {
			key += "\x00" + c.Owner
		}
		if was, dup := carried[key]; dup {
			what := fmt.Sprintf("target %q", c.Target)
			if c.Target == TargetPrivate {
				what = fmt.Sprintf("%s's private conversation", c.Owner)
			}
			errs.report("%s: %s on provider %q is already channel %q", at, what, c.Provider, was)
		}
		carried[key] = c.Name
		errs.add(checkGroups(at, c.Groups, groupNames))
		errs.add(checkTarget(at, c))
	}
	return errors.Join(errs...)
}

// checkTarget validates a channel's owner and its one conversation. A group or
// a named topic the target is not would never be served or shown, so listing
// one is refused rather than left dead.
func checkTarget(at string, c Channel) error {
	if !channelNamePattern.MatchString(c.Owner) {
		return fmt.Errorf("%s: owner %q must name a subject: lowercase letters, digits, '-' or '_', at most 32", at, c.Owner)
	}
	group, topic, isGroup := c.TargetGroup()
	switch {
	case c.Target == "":
		return fmt.Errorf("%s: target is required: %q, a group's id, or \"<group id>/<topic id>\"", at, TargetPrivate)
	case c.Target != strings.TrimSpace(c.Target):
		return fmt.Errorf("%s: target %q must have no surrounding space", at, c.Target)
	case !isGroup && len(c.Groups) > 0:
		return fmt.Errorf("%s: a channel whose target is %q lists no groups", at, TargetPrivate)
	case !isGroup:
		return nil
	case group == "" || strings.Contains(c.Target, "/") && (topic == "" || strings.Contains(topic, "/")):
		return fmt.Errorf("%s: target %q must be a group's id, or \"<group id>/<topic id>\"", at, c.Target)
	case len(c.Groups) != 1 || c.Groups[0].ID != group:
		return fmt.Errorf("%s: target %q needs its group, and only it, under groups", at, c.Target)
	}
	for _, t := range c.Groups[0].Topics {
		if t.ID != topic {
			return fmt.Errorf("%s: topic %q is not the target, so it is never served: remove it", at, t.ID)
		}
	}
	return nil
}

// checkGroups validates one channel's groups. names holds the group names already
// used on the node, by where they were used; a group's name is added to it.
func checkGroups(at string, gs []Group, names map[string]string) error {
	var errs problems
	seen := map[string]bool{}
	for i, g := range gs {
		gat := fmt.Sprintf("%s.groups[%d]", at, i)
		switch {
		case strings.TrimSpace(g.ID) == "" || g.ID != strings.TrimSpace(g.ID):
			errs.report("%s: id is required, with no surrounding space", gat)
		case strings.Contains(g.ID, "/"):
			errs.report("%s: id %q must not contain '/', which a channel's target puts between a group and its topic", gat, g.ID)
		case !channelNamePattern.MatchString(g.Name):
			errs.report("%s: name %q must be lowercase letters, digits, '-' or '_', at most 32", gat, g.Name)
		case g.Members != MembersOperators:
			errs.report("%s: members must be %q", gat, MembersOperators)
		case seen[g.ID]:
			errs.report("%s: id %q is already listed", gat, g.ID)
		}
		if prev, dup := names[g.Name]; dup {
			errs.report("%s: name %q is already %s", gat, g.Name, prev)
		}
		seen[g.ID], names[g.Name] = true, gat
		errs.add(checkTopics(gat, g.Topics, names))
	}
	return errors.Join(errs...)
}

// checkTopics validates one group's named topics. names holds the group and topic
// names already used on the node; a topic's name is added to it.
func checkTopics(at string, ts []Topic, names map[string]string) error {
	var errs problems
	seen := map[string]bool{}
	for i, t := range ts {
		tat := fmt.Sprintf("%s.topics[%d]", at, i)
		switch {
		case strings.TrimSpace(t.ID) == "" || t.ID != strings.TrimSpace(t.ID) || strings.Contains(t.ID, "/"):
			errs.report("%s: id is required, with no surrounding space and no '/'", tat)
		case !channelNamePattern.MatchString(t.Name):
			errs.report("%s: name %q must be lowercase letters, digits, '-' or '_', at most 32", tat, t.Name)
		case seen[t.ID]:
			errs.report("%s: id %q is already listed", tat, t.ID)
		}
		if prev, dup := names[t.Name]; dup {
			errs.report("%s: name %q is already %s", tat, t.Name, prev)
		}
		seen[t.ID], names[t.Name] = true, tat
	}
	return errors.Join(errs...)
}

func checkUpstreams(path string, us []MCPUpstream) error {
	var errs problems
	names := map[string]bool{}
	for i, u := range us {
		at := fmt.Sprintf("%s: mcp_upstreams[%d]", path, i)
		if !upstreamNamePattern.MatchString(u.Name) {
			errs.report("%s: name %q must be lowercase letters, digits or '-', at most 32", at, u.Name)
		}
		if names[u.Name] {
			errs.report("%s: name %q is already used", at, u.Name)
		}
		if u.Name == action.ExecTool {
			errs.report("%s: name %q is pao's own exec tool's", at, u.Name)
		}
		names[u.Name] = true
		if u.View && slices.ContainsFunc(us[:i], func(o MCPUpstream) bool { return o.View }) {
			errs.report("%s: view is already marked on another server; at most one shows agents' sessions", at)
		}
		if err := checkUpstreamWay(u); err != nil {
			errs.report("%s: %w", at, err)
		}
		if len(u.Tools) == 0 {
			errs.report("%s: tools must name at least one of the server's tools", at)
		}
		for tool, t := range u.Tools {
			if !toolNamePattern.MatchString(tool) || len(ToolName(u.Name, tool)) > MaxToolName {
				errs.report("%s: tool %q must be letters, digits, '_' or '-', and %q at most %d long", at, tool, ToolName(u.Name, tool), MaxToolName)
			}
			if t.Risk != "" && !t.Risk.Valid() {
				errs.report("%s: tool %q: unknown risk %q", at, tool, t.Risk)
			}
			for _, tag := range t.Tags {
				if tag == "" || strings.ContainsAny(tag, " \t\n") {
					errs.report("%s: tool %q has an empty tag or one with spaces", at, tool)
				}
			}
		}
	}
	return errors.Join(errs...)
}

func (ld Loader) checkAccounts(path string, as []Account) error {
	var errs problems
	var owner string
	names := map[string]bool{}
	for i, a := range as {
		at := fmt.Sprintf("%s: accounts[%d]", path, i)
		if !namePattern.MatchString(a.Name) {
			errs.report("%s: name %q must be lowercase letters, digits, '-' or '_'", at, a.Name)
		}
		if names[a.Name] {
			errs.report("%s: name %q is already used", at, a.Name)
		}
		names[a.Name] = true
		if a.LoginOwner != "" {
			if !namePattern.MatchString(a.LoginOwner) || a.WorkspaceID == "" {
				errs.report("%s: login_owner requires a PAO user name and workspace_id", at)
			}
			if owner != "" && owner != a.LoginOwner {
				errs.report("%s: the service login can have only one login_owner", at)
			}
			owner = a.LoginOwner
		}
		switch {
		case a.Metered == nil:
			errs.report("%s: metered must be set: true for an account with a budget, false to declare it unmetered", at)
		case !*a.Metered && (a.Reader != "" || a.Credentials != ""):
			errs.report("%s: reader and credentials are for a metered account, and this one is unmetered", at)
		case a.WorkspaceID != "" && (!backend.ValidWorkspaceID(a.WorkspaceID) || (*a.Metered && ld.Drivers().Meters()[a.Reader].Transcript == nil) || a.Login != nil || a.Credentials != ""):
			errs.report("%s: workspace_id requires a lowercase UUID, a workspace reader if metered and no credentials or login token", at)
		case ld.Drivers().Meters()[a.Reader].Transcript != nil && a.WorkspaceID == "":
			errs.report("%s: %s requires workspace_id", at, a.Reader)
		case *a.Metered && !slices.Contains(ld.Drivers().MeterNames(), a.Reader):
			errs.report("%s: reader %q is not one of %s", at, a.Reader, strings.Join(ld.Drivers().MeterNames(), ", "))
		case *a.Metered && ld.Drivers().Meters()[a.Reader].Credentials && a.Credentials == "":
			errs.report("%s: the %s reader needs credentials, the path of the login's credentials file", at, a.Reader)
		}
	}
	return errors.Join(errs...)
}

func checkSecrets(path string, ss []Secret) error {
	var errs problems
	names := map[string]bool{}
	for i, s := range ss {
		at := fmt.Sprintf("%s: secrets[%d]", path, i)
		if !namePattern.MatchString(s.Name) {
			errs.report("%s: name %q must be lowercase letters, digits, '-' or '_'", at, s.Name)
		}
		if names[s.Name] {
			errs.report("%s: name %q is already used", at, s.Name)
		}
		names[s.Name] = true
		switch {
		case (s.Env == "") == (s.File == ""):
			errs.report("%s: give exactly one of env and file", at)
		case s.Env != "" && !envNamePattern.MatchString(s.Env):
			errs.report("%s: env must name an environment variable", at)
		}
		if in := s.Inject; in != nil {
			if len(in.Hosts) == 0 {
				errs.report("%s: inject.hosts names no host", at)
			}
			for _, h := range in.Hosts {
				if err := proxy.CheckHost(h); err != nil {
					errs.report("%s: inject.hosts: %w", at, err)
				}
			}
			if err := proxy.CheckEnv(in.Env); err != nil {
				errs.report("%s: inject.env: %w", at, err)
			}
		}
		for _, t := range s.Tags {
			if !namePattern.MatchString(t) {
				errs.report("%s: tags: tag %q must be lowercase letters, digits, '-' or '_'", at, t)
			}
		}
	}
	var rules []core.InjectRule
	for _, s := range ss {
		if s.Inject != nil {
			rules = append(rules, core.InjectRule{Secret: s.Name, Env: s.Inject.Env, Tags: s.Tags})
		}
	}
	if err := proxy.CheckShared(rules); err != nil {
		errs.report("%s: secrets: %w", path, err)
	}
	return errors.Join(errs...)
}

// Temp is the settings of the agents started from profiles.
type Temp struct {
	// UnusedAfter is how long after spawning an agent that never received a
	// message is flagged unused. Default 10m.
	UnusedAfter time.Duration `yaml:"unused_after"`
	// IdleAfter is how long a used agent may be quiet before it is flagged
	// idle. Default 30m. The flags only show; nothing is killed on them.
	IdleAfter time.Duration `yaml:"idle_after"`
}

// Tasks are the settings of how tasks are run.
type Tasks struct {
	// WaitWarnAfter sets how long dispatch waits before warning the owner.
	WaitWarnAfter time.Duration `yaml:"wait_warn_after"`
	MaxAttempts   int           `yaml:"max_attempts"`
	// UnresponsiveAfter is how long a task assignee may go with no question
	// waiting, no call running, and nothing written or sent to it, before
	// its task is given back (ADR-0126 point 5).
	// Default 30m.
	UnresponsiveAfter time.Duration `yaml:"unresponsive_after"`
}

// DefaultUnresponsiveAfter is tasks.unresponsive_after when none is set.
const DefaultUnresponsiveAfter = 30 * time.Minute

// DefaultMaxAttempts is the shared task failure limit when omitted.
const DefaultMaxAttempts = 3

// DefaultWaitWarnAfter applies when tasks.wait_warn_after is omitted.
const DefaultWaitWarnAfter = 15 * time.Minute

// Gate is the approval gate's settings.
type Gate struct {
	// AutoAllow lists the risk levels that need no question. Default [read].
	AutoAllow []string `yaml:"auto_allow"`
	// Ask is ask_timeout as written: how long the operator is waited for on
	// every question, after which it is denied (ADR-0105 point 4). Default
	// 10m; 0 waits UnboundedAsk, as long as a backend's gate hook can be made
	// to wait, since a hook the backend gives up on lets the call through.
	Ask Wait `yaml:"ask_timeout"`
	// AskTimeout is Ask resolved: what the gate waits.
	AskTimeout time.Duration `yaml:"-"`
	// Exec caps the commands pao runs through its exec tool (ADR-0064 point
	// 6).
	Exec ExecCaps `yaml:"exec"`
	// Groups are the node's danger groups by name (ADR-0106): each replaces
	// pao's shipped group of its name, or adds one.
	Groups map[string]DangerGroup `yaml:"groups"`
	// Levels is the older setting (ADR-0105): what it names is yellow or red,
	// on top of the groups.
	Levels Levels `yaml:"levels"`
	// AutoFloor is the oldest (ADR-0104 point 3): what it names is red, on
	// top of the groups.
	AutoFloor LevelSet `yaml:"auto_floor"`
}

// DangerGroup is a kind of danger and the level of what it names (ADR-0106
// point 1).
type DangerGroup struct {
	// Level is green, yellow or red. A group naming nothing needs none.
	Level string `yaml:"level"`
	// Description says in plain words what allowing what the group names
	// does; the question for a yellow or red action shows it (ADR-0114 point
	// 5). A red group that names anything needs one.
	Description string `yaml:"description"`
	// Tools are tools, by the name the agent's backend gives them or a
	// pattern on it.
	Tools []string `yaml:"tools"`
	// Commands are programs a shell command runs, by name or by a pattern on
	// the name ("mkfs.*").
	Commands []string `yaml:"commands"`
	// Flagged are programs named only when they run with certain options.
	Flagged []FlaggedCommand `yaml:"flagged"`
	// Matches are tools named only for the calls whose input a regular
	// expression matches (ADR-0114 point 6).
	Matches []ToolMatch `yaml:"matches"`
}

// ToolMatch is a tool and a regular expression over a call's canonical input,
// its arguments as JSON with sorted keys.
type ToolMatch struct {
	Tool  string `yaml:"tool"`
	Match string `yaml:"match"`
}

// ErrUndescribedRed is a red group that names something and says nothing of
// what allowing it does (ADR-0114 point 5).
var ErrUndescribedRed = errors.New("a red group needs a description: what allowing what it names does, in plain words (ADR-0114)")

// names reports whether the group names anything.
func (d DangerGroup) names() bool {
	return len(d.Tools) > 0 || len(d.Commands) > 0 || len(d.Flagged) > 0 || len(d.Matches) > 0
}

// group is d as the gate reads it, named name.
func (d DangerGroup) group(name string, toolAction func(string) string) gate.Group {
	level, _ := gate.ParseLevel(d.Level)
	gr := gate.Group{Name: name, Level: level, Description: d.Description, Commands: d.Commands}
	for _, t := range d.Tools {
		gr.Tools = append(gr.Tools, toolAction(t))
	}
	for _, f := range d.Flagged {
		gr.Flagged = append(gr.Flagged, gate.Flagged{Command: f.Command, Flags: f.Flags})
	}
	for _, m := range d.Matches {
		// checked at load
		gm, _ := gate.NewMatch(toolAction(m.Tool), m.Match)
		gr.Matches = append(gr.Matches, gm)
	}
	return gr
}

// FlaggedCommand is a program and the options it must carry to be named:
// each entry of Flags is one option in its spellings, [-r, -R, --recursive],
// and every entry must be present.
type FlaggedCommand struct {
	Command string     `yaml:"command"`
	Flags   [][]string `yaml:"flags"`
}

// check refuses a level that is none of the three, a level missing on a group
// that names something, and a member that is not well formed.
func (d DangerGroup) check() error {
	if d.Level == "" && d.names() {
		return fmt.Errorf("level is required: green, yellow or red")
	}
	if _, ok := gate.ParseLevel(d.Level); !ok && d.Level != "" {
		return fmt.Errorf("level %q must be green, yellow or red", d.Level)
	}
	if d.Level == "red" && d.names() && strings.TrimSpace(d.Description) == "" {
		return ErrUndescribedRed
	}
	for i, m := range d.Matches {
		if m.Tool == "" {
			return fmt.Errorf("matches[%d] names no tool", i)
		}
		if _, err := gate.NewMatch(m.Tool, m.Match); err != nil {
			return fmt.Errorf("matches[%d]: %w", i, err)
		}
	}
	if err := (LevelSet{Tools: d.Tools, Commands: d.Commands}).check(); err != nil {
		return err
	}
	for i, f := range d.Flagged {
		if f.Command == "" || strings.ContainsAny(f.Command, " \t/*?[") {
			return fmt.Errorf("flagged[%d].command %q must be a program's name", i, f.Command)
		}
		if len(f.Flags) == 0 {
			return fmt.Errorf("flagged[%d].flags is empty", i)
		}
		for j, spellings := range f.Flags {
			if len(spellings) == 0 {
				return fmt.Errorf("flagged[%d].flags[%d] is empty", i, j)
			}
			for _, o := range spellings {
				if !optionPattern.MatchString(o) {
					return fmt.Errorf("flagged[%d].flags[%d] %q must be an option, -x or --name", i, j, o)
				}
			}
		}
	}
	return nil
}

// optionPattern is a one-letter option or a long one.
var optionPattern = regexp.MustCompile(`^(-[A-Za-z0-9]|--[A-Za-z0-9][A-Za-z0-9-]*)$`)

// DangerGroups are pao's shipped groups with the node's merged onto them, and
// what the older settings name as groups of their own on top, so a node that
// still sets them is classified no lower than before (ADR-0106).
func (g Gate) DangerGroups() []gate.Group {
	names := make([]string, 0, len(g.Groups))
	for n := range g.Groups {
		names = append(names, n)
	}
	sort.Strings(names)
	configured := make([]gate.Group, 0, len(names)+3)
	for _, n := range names {
		// a node group names a tool as the gate does
		configured = append(configured, g.Groups[n].group(n, func(t string) string { return t }))
	}
	for _, old := range []struct {
		name, description string
		level             gate.Level
		set               LevelSet
	}{
		{"gate.auto_floor", "Named dangerous by the node's older auto_floor setting.", gate.Red, g.AutoFloor},
		{"gate.levels.red", "Named dangerous by the node's older levels.red setting.", gate.Red, g.Levels.Red},
		{"gate.levels.yellow", "", gate.Yellow, g.Levels.Yellow},
	} {
		if len(old.set.Tools) > 0 || len(old.set.Commands) > 0 {
			configured = append(configured, gate.Group{Name: old.name, Level: old.level, Description: old.description, Tools: old.set.Tools, Commands: old.set.Commands})
		}
	}
	return gate.WithGroups(configured)
}

// Wait is a duration that knows whether it was written.
type Wait struct {
	D   time.Duration
	Set bool
}

// UnmarshalYAML reads a duration ("15m"), and marks it written.
func (w *Wait) UnmarshalYAML(n *yaml.Node) error {
	var d time.Duration
	if err := n.Decode(&d); err != nil {
		return err
	}
	w.D, w.Set = d, true
	return nil
}

// Levels are what the node names yellow and red in the older setting.
type Levels struct {
	Yellow LevelSet `yaml:"yellow"`
	Red    LevelSet `yaml:"red"`
}

// LevelSet is one level's members, beyond pao's own.
type LevelSet struct {
	// Tools are tools, by the name the agent's backend gives them.
	Tools []string `yaml:"tools"`
	// Commands are programs a shell command runs, by name or by a pattern on
	// the name ("mkfs.*").
	Commands []string `yaml:"commands"`
}

// check refuses an empty tool or a command that is not a program's name or a
// pattern on one.
func (s LevelSet) check() error {
	for i, t := range s.Tools {
		if strings.TrimSpace(t) == "" {
			return fmt.Errorf("tools[%d] is empty", i)
		}
		if _, err := filepath.Match(t, ""); err != nil {
			return fmt.Errorf("tools[%d] %q is not a valid pattern", i, t)
		}
	}
	for i, c := range s.Commands {
		if _, err := filepath.Match(c, ""); strings.TrimSpace(c) == "" || strings.ContainsAny(c, " \t/") || err != nil {
			return fmt.Errorf("commands[%d] %q must be a program's name or a pattern on one", i, c)
		}
	}
	return nil
}

// ExecCaps caps an exec run; zero takes the default. A run past a cap is
// ended, and the agent is told which.
type ExecCaps struct {
	// Timeout caps a run's wall-clock time. Default 10m.
	Timeout time.Duration `yaml:"timeout"`
	// MaxOutput caps a run's output, stdout and stderr together, in bytes.
	// Default 1 MiB.
	MaxOutput int `yaml:"max_output"`
	// Concurrent caps how many runs are under way at once on the node; one
	// past it is refused, not queued. Default 4.
	Concurrent int `yaml:"concurrent"`
}

// DefaultAskTimeout is the gate's default time to wait for the operator
// (ADR-0105 point 4).
const DefaultAskTimeout = gate.DefaultAskTimeout

// UnboundedAsk is how long the gate waits for the operator when ask_timeout is
// 0: a day. A backend gives its gate hook a finite time and lets the call
// through when the hook does not answer, so the wait is long, never endless.
const UnboundedAsk = 24 * time.Hour

// Defaults for when an agent is flagged.
const (
	DefaultUnusedAfter = 10 * time.Minute
	DefaultIdleAfter   = 30 * time.Minute
)

// Defaults for the optional orchestrator settings.
const (
	DefaultListen        = "127.0.0.1:7744"
	DefaultTmuxSocket    = "pao"
	DefaultMessageWindow = 500
	DefaultLevel         = 1
	DefaultNotifyLabel   = "(automated-notification)"
	// MaxNotifyLabel is the longest notify_label.
	MaxNotifyLabel = 64
)

// Config is the loaded and validated result.
type Config struct {
	Profiles     *ProfileSet `json:"-" yaml:"-"`
	TriggerFiles map[string][]byte
	// ManagedRoutes is the startup snapshot for a node using the managed file.
	ManagedRoutes *ManagedRoutes
	Orchestrator  Orchestrator
	// People are the people of the configuration folder (people/<name>/), with
	// their channels, routes and remembered allows; none when the node is not
	// on the folder layout.
	People []Person
	// Access are the grants beyond ownership, from access.yaml.
	Access []AccessGrant
}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// CheckTagName refuses what is not a tag's name: lowercase letters, digits,
// '-' or '_', as a configured tag is.
func CheckTagName(t string) error {
	if !namePattern.MatchString(t) {
		return fmt.Errorf("tag %q must be lowercase letters, digits, '-' or '_'", t)
	}
	return nil
}

// Load reads the orchestrator config at path and every profile in its
// profiles directory.
func Load(path string) (*Config, error) { return Loader{}.Load(path) }

func (ld Loader) Load(path string) (*Config, error) { return ld.load(path, nil) }

// load reads the configuration. A non-nil override stands in for the managed
// file's content, to check a change before it is written.
func (ld Loader) load(path string, override *Managed) (*Config, error) {
	return (Schema{Loader: ld}).loadFolder(path, override)
}

func (schema Schema) loadFolder(path string, override *Managed) (*Config, error) {
	ld := schema.Loader
	var errs problems
	o := Orchestrator{Tasks: Tasks{MaxAttempts: DefaultMaxAttempts}}
	errs.add(ld.decode(path, &o))
	if o.Node == "" {
		errs.report("%s: node is required", path)
	}
	if o.ProfilesDir == "" {
		errs.report("%s: profiles_dir is required", path)
	}
	if o.Logs.HookWindow != 0 && o.Logs.HookWindow < time.Second {
		errs.report("%s: logs.hook_window must be at least 1s or zero for the default", path)
	}
	switch {
	case o.Logs.MaxSizeMB < 0 || o.Logs.MaxSizeMB > MaxLogMaxSizeMB:
		errs.report("%s: logs.max_size_mb must be 1 to %d, or 0 or left out for the default, %d", path, MaxLogMaxSizeMB, DefaultLogMaxSizeMB)
	case o.Logs.Keep < 0 || o.Logs.Keep > MaxLogKeep:
		errs.report("%s: logs.keep must be 1 to %d, or 0 or left out for the default, %d", path, MaxLogKeep, DefaultLogKeep)
	}
	if o.StateDir == "" {
		errs.report("%s: state_dir is required", path)
	}
	if o.TokenEnv == "" {
		errs.report("%s: token_env is required", path)
	}
	if o.Owner != "" && !channelNamePattern.MatchString(o.Owner) {
		errs.report("%s: owner %q must name a person: lowercase letters, digits, '-' or '_', at most 32", path, o.Owner)
	}
	if o.UI.OperatorSessionTTL == 0 {
		o.UI.OperatorSessionTTL = 12 * time.Hour
	} else if o.UI.OperatorSessionTTL < time.Second {
		errs.report("%s: ui.operator_session_ttl must be at least 1s", path)
	}
	if o.Listen == "" {
		o.Listen = DefaultListen
	}
	if err := checkLoopback(o.Listen); err != nil {
		errs.report("%s: listen: %w", path, err)
	}
	for _, e := range o.UI.check(o.Listen) {
		errs.report("%s: %s", path, e)
	}
	if o.TmuxSocket == "" {
		o.TmuxSocket = DefaultTmuxSocket
	}
	if _, _, err := QuietMinutes(o.NoticeQuietHours); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if o.MessageWindow == 0 {
		o.MessageWindow = DefaultMessageWindow
	}
	if o.MessageWindow < 1 {
		errs.report("%s: message_window must be at least 1", path)
	}
	if o.Level == 0 {
		o.Level = DefaultLevel
	}
	if o.Level < 1 {
		errs.report("%s: level must be at least 1", path)
	}
	if o.MessagePrefix == "" {
		o.MessagePrefix = core.PrefixOff
	}
	if !slices.Contains(core.Prefixes, o.MessagePrefix) {
		errs.report("%s: message_prefix %q must be one of %s", path, o.MessagePrefix, strings.Join(core.Prefixes, ", "))
	}
	if o.NotifyLabel == "" {
		o.NotifyLabel = DefaultNotifyLabel
	}
	if len(o.NotifyLabel) > MaxNotifyLabel || strings.ContainsAny(o.NotifyLabel, "\r\n") || strings.TrimSpace(o.NotifyLabel) != o.NotifyLabel {
		errs.report("%s: notify_label must be one line of at most %d bytes, with no space around it", path, MaxNotifyLabel)
	}
	for _, t := range o.UnattendedTags {
		if !namePattern.MatchString(t) {
			errs.report("%s: unattended_tags: tag %q must be lowercase letters, digits, '-' or '_'", path, t)
		}
	}
	if err := validateHosts(o.Hosts, ThisNode(), o); err != nil {
		errs.report("%s: hosts: %w", path, err)
	}
	if err := validateSSH(o); err != nil {
		errs.report("%s: ssh: %w", path, err)
	}
	if len(o.Gate.AutoAllow) == 0 {
		o.Gate.AutoAllow = []string{"read"}
	}
	for _, r := range o.Gate.AutoAllow {
		if !gate.Risk(r).Valid() {
			errs.report("%s: gate.auto_allow: unknown risk %q", path, r)
		}
	}
	for _, set := range []struct {
		name string
		set  LevelSet
	}{{"gate.auto_floor", o.Gate.AutoFloor}, {"gate.levels.yellow", o.Gate.Levels.Yellow}, {"gate.levels.red", o.Gate.Levels.Red}} {
		if err := set.set.check(); err != nil {
			errs.report("%s: %s.%w", path, set.name, err)
		}
	}
	for name, d := range o.Gate.Groups {
		if !namePattern.MatchString(name) {
			errs.report("%s: gate.groups: group %q must be lowercase letters, digits, '-' or '_'", path, name)
		}
		if err := d.check(); err != nil {
			errs.report("%s: gate.groups.%s: %w", path, name, err)
		}
	}
	if o.Temp.UnusedAfter == 0 {
		o.Temp.UnusedAfter = DefaultUnusedAfter
	}
	if o.Temp.IdleAfter == 0 {
		o.Temp.IdleAfter = DefaultIdleAfter
	}
	if o.Tasks.WaitWarnAfter == 0 {
		o.Tasks.WaitWarnAfter = DefaultWaitWarnAfter
	}
	if o.Tasks.WaitWarnAfter < 0 {
		errs.report("%s: tasks.wait_warn_after must be positive", path)
	}
	if o.Tasks.MaxAttempts < 1 {
		errs.report("%s: tasks.max_attempts must be at least 1", path)
	}
	if o.Tasks.UnresponsiveAfter == 0 {
		o.Tasks.UnresponsiveAfter = DefaultUnresponsiveAfter
	}
	if o.Tasks.UnresponsiveAfter < time.Minute {
		errs.report("%s: tasks.unresponsive_after must be at least 1m", path)
	}
	if o.Temp.UnusedAfter < 0 || o.Temp.IdleAfter < 0 {
		errs.report("%s: temp.unused_after and temp.idle_after must be positive", path)
	}
	switch {
	case !o.Gate.Ask.Set:
		o.Gate.AskTimeout = DefaultAskTimeout
	case o.Gate.Ask.D == 0:
		o.Gate.AskTimeout = UnboundedAsk
	default:
		o.Gate.AskTimeout = o.Gate.Ask.D
	}
	if err := checkTools(o.ProfileDefaults.Tools); err != nil {
		errs.report("%s: profile_defaults.tools: %w", path, err)
	}
	if o.Gate.AskTimeout < 0 || o.Gate.AskTimeout > UnboundedAsk {
		errs.report("%s: gate.ask_timeout must be 0, or positive and at most %s", path, UnboundedAsk)
	}
	if c := o.Gate.Exec; c.Timeout < 0 || c.MaxOutput < 0 || c.Concurrent < 0 {
		errs.report("%s: gate.exec caps must be positive", path)
	}
	if !filepath.IsAbs(o.StateDir) {
		o.StateDir = filepath.Join(filepath.Dir(path), o.StateDir)
	}
	if o.Metrics.TokenFile != "" && !filepath.IsAbs(o.Metrics.TokenFile) {
		o.Metrics.TokenFile = filepath.Join(filepath.Dir(path), o.Metrics.TokenFile)
	}

	skillsRoot, rootErr := filepath.Abs(filepath.Dir(path))
	if rootErr != nil {
		return nil, errors.Join(append(errs, rootErr)...)
	}
	if o.Skills == "" {
		dir := filepath.Join(skillsRoot, "skills")
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			o.Skills = dir
		}
	} else if !filepath.IsAbs(o.Skills) {
		o.Skills = filepath.Join(skillsRoot, o.Skills)
	}
	src := source{root: filepath.Dir(path), overlay: ld.overlay}
	var (
		fold     folder
		folderOn bool
		err      error
	)
	if !ld.ignoreFolder {
		fold, folderOn, err = src.readFolder()
		errs.add(err)
	}
	// On the folder layout the channels are the people's, and managed.yaml is
	// left as the original a downgrade reads.
	if folderOn && override == nil && o.Managed != ManagedOff {
		override = &Managed{}
	}
	managed, err := readManaged(path, &o, override)
	errs.add(err)
	errs.add(checkProviders(path, o.Providers))
	sources := []channelSource{{path, o.Channels}, {o.Managed, managed.Channels}}
	o.managedChannels = map[string]bool{}
	for _, c := range managed.Channels {
		o.managedChannels[c.Name] = true
	}
	for i := range fold.people {
		p := &fold.people[i]
		at := filepath.Join(src.root, PeopleDir, p.Name, channelsFile)
		for j := range p.Channels {
			switch c := &p.Channels[j]; {
			case c.Owner == "":
				c.Owner = p.Name
			case c.Owner != p.Name:
				errs.report("%s: channels[%d]: owner %q is not %s, whose channel file this is", at, j, c.Owner, p.Name)
			}
			o.managedChannels[p.Channels[j].Name] = true
		}
		sources = append(sources, channelSource{at, p.Channels})
		managed.Channels = append(managed.Channels, p.Channels...)
	}
	errs.add(checkChannels(o.Providers, sources...))
	o.Channels = append(o.Channels, managed.Channels...)
	for _, u := range o.MCPUpstreams {
		for t, conf := range u.Tools {
			if len(conf.Tags) > 0 {
				errs.report("%s: mcp_upstreams %q tool %q: %w", path, u.Name, t, ErrLegacyToolTags)
			}
		}
	}
	errs.add(checkUpstreams(path, o.MCPUpstreams))
	if err := checkBundles(o); err != nil {
		errs.report("%s: %w", path, err)
	}
	giveToolsTheirTags(&o)
	errs.add(ld.checkAccounts(path, o.Accounts))
	for i := range o.Accounts {
		if c := o.Accounts[i].Credentials; c != "" && !filepath.IsAbs(c) {
			o.Accounts[i].Credentials = filepath.Join(filepath.Dir(path), c)
		}
	}
	errs.add(checkPriorities(path, &o.Priorities))
	errs.add(ld.checkLogins(path, o))
	errs.add(checkSecrets(path, o.Secrets))
	if err := checkSpeech(o); err != nil {
		errs.report("%s: %w", path, err)
	}
	switch {
	case o.InboxDays < 0:
		errs.report("%s: inbox_days must be positive", path)
	case o.InboxDays == 0:
		o.InboxDays = DefaultInboxDays
	}
	if o.UIUploadMaxMB < 0 || o.UIUploadMaxMB > 1<<30 {
		errs.report("%s: ui_upload_max_mb must be 1 to 1073741824", path)
	} else if o.UIUploadMaxMB == 0 {
		o.UIUploadMaxMB = DefaultUIUploadMaxMB
	}
	switch {
	case o.InboxMaxMB < 0 || o.InboxMaxMB > MaxInboxMaxMB:
		errs.report("%s: inbox_max_mb must be 1 to %d", path, MaxInboxMaxMB)
	case o.InboxMaxMB == 0:
		o.InboxMaxMB = DefaultInboxMaxMB
	}
	if err := checkOutboundFiles(&o); err != nil {
		errs.report("%s: %w", path, err)
	}
	errs.add(checkUpstreamSecrets(path, o.MCPUpstreams, o.Secrets))
	for i := range o.Secrets {
		o.Secrets[i].resolveFile(path)
	}
	if err := o.checkMCPBindable(); err != nil {
		errs.report("%s: mcp_bindable: %w", path, err)
	}
	errs.add(checkProviderCredentials(path, o))
	if o.Budget.Poll == 0 {
		o.Budget.Poll = DefaultBudgetPoll
	}
	if o.Budget.Poll < 0 {
		errs.report("%s: budget.poll must be positive", path)
	}
	if o.Budget.MaxStale == 0 {
		o.Budget.MaxStale = max(DefaultBudgetMaxStale, o.Budget.Poll)
	}
	if o.Budget.MaxStale < o.Budget.Poll {
		errs.report("%s: budget.max_stale must be at least budget.poll", path)
	}
	if o.Budget.Recheck == 0 {
		o.Budget.Recheck = min(DefaultBudgetRecheck, o.Budget.Poll)
	}
	if o.Budget.Recheck < 0 || o.Budget.Recheck > o.Budget.Poll {
		errs.report("%s: budget.recheck must be positive and at most budget.poll", path)
	}
	if o.Budget.NotifyAfter == 0 {
		o.Budget.NotifyAfter = DefaultBudgetNotify
	}
	if o.Budget.NotifyAfter < 0 {
		errs.report("%s: budget.notify_after must be positive", path)
	}
	if o.SelfUpdate.Every == 0 {
		o.SelfUpdate.Every = DefaultSelfUpdateEvery
	}
	if o.SelfUpdate.Every < MinSelfUpdateEvery {
		errs.report("%s: self_update.every must be at least %s", path, MinSelfUpdateEvery)
	}
	if p := o.SelfUpdate.Pin; p != "" && !update.ValidTag(p) {
		errs.report("%s: self_update.pin %q is not a pao release tag (pao-vMAJOR.MINOR.PATCH)", path, p)
	}

	dir := o.ProfilesDir
	if dir != "" && !filepath.IsAbs(dir) {
		dir = filepath.Join(filepath.Dir(path), dir)
	}
	errs.add(checkNoAgentFiles(path, o))
	if o.AutoRestart.Agents.Kind != 0 {
		errs.report("%s: auto_restart.agents is withdrawn: it switched automatic resume per configured agent, and agents are no longer configured (ADR-0146); remove it and set auto_restart.profiles by the profile agents start from", path)
	}
	o.ProfilesDir = dir
	if problems := o.skillSourceProblems(); len(problems) > 0 {
		if ld.startupProblems == nil {
			for _, problem := range problems {
				errs.report("%s: %w", path, problem)
			}
		} else {
			*ld.startupProblems = problems
		}
	}
	errs.add(checkMounts(path, &o))
	errs.add(checkNodeTags(path, o))
	errs.add(ld.checkLaunchTags(path, o))
	errs.add(checkTagRequires(path, o))
	cfg := &Config{Orchestrator: o}
	cfg.TriggerFiles, err = src.triggerFiles()
	errs.add(err)
	cfg.Profiles, err = ld.LoadProfiles(o)
	errs.add(err)
	if cfg.Profiles == nil {
		cfg.Profiles = &ProfileSet{}
	}
	errs.add(cfg.Profiles.Err())
	errs.add(checkBindings(path, &cfg.Orchestrator))
	if folderOn {
		provs := map[string]bool{}
		for _, p := range o.Providers {
			provs[p.Name] = true
		}
		errs.add(checkFolder(src.root, fold, cfg.Orchestrator, provs))
		errs.add(checkRoutes(src.root, fold))
		cfg.People = fold.people
		cfg.Access = fold.grants
	} else if o.Managed != "" {
		cfg.ManagedRoutes = &managed.Routes
	}
	errs.add(schema.CheckAdapters(path, cfg))
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return cfg, nil
}

// checkNoAgentFiles refuses what configured an agent: the agents_dir setting,
// and an agent file in the agents directory beside the config (ADR-0146 point
// 2). Nothing is read from them or converted.
func checkNoAgentFiles(path string, o Orchestrator) error {
	const why = "agent files are withdrawn: every agent is started from a profile, from the Agents page, a task, a channel, the CLI or pao's MCP (ADR-0146)"
	if o.AgentsDir.Kind != 0 {
		return fmt.Errorf("%s: agents_dir is set: %s; remove agents_dir and the agent files in that directory", path, why)
	}
	// The directory is read as named: its path is not a pattern, and an error
	// reading it other than its absence is not taken for an empty directory.
	dir := filepath.Join(filepath.Dir(path), "agents")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".yaml" {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	if len(files) > 0 {
		sort.Strings(files)
		return fmt.Errorf("%s: %s; remove %s", path, why, strings.Join(files, ", "))
	}
	return nil
}

// checkBindings refuses a standing binding in the configuration: a binding
// names an agent, and configuration names none (ADR-0146 point 3).
func checkBindings(path string, o *Orchestrator) error {
	if len(o.Bindings) > 0 {
		return fmt.Errorf("%s: bindings: a standing binding names an agent, and configuration names no agent (ADR-0146); remove bindings and bind a running agent's output from chat, the CLI or the UI", path)
	}
	return nil
}

// BindingKnown is what a binding is checked against: the node's agents, the
// names of its channels and admitted groups, and its level.
type BindingKnown struct {
	Agent    func(name string) bool
	Groups   map[string]bool
	Channels map[string]bool
	Level    int
}

// CheckBinding validates one binding and fills in its defaults: the stream
// stdout and a stdout binding's level the node's. Whether a subject exists is not known to the config, so a
// private destination's subject is not checked here.
func CheckBinding(b *Binding, k BindingKnown) error {
	if b.Stream == "" {
		b.Stream = StreamStdout
	}
	stderrSet := b.Stream == StreamStderr && (b.Level != 0 || b.Prefix != "")
	if b.Level == 0 && b.Stream == StreamStdout {
		b.Level = BindingLevel(k.Level)
	}
	d, err := ParseDestination(b.To)
	switch {
	case !k.Agent(b.Agent):
		return fmt.Errorf("no agent %q is on this node", b.Agent)
	case b.Stream != StreamStdout && b.Stream != StreamStderr:
		return fmt.Errorf("stream must be %q or %q", StreamStdout, StreamStderr)
	case stderrSet:
		return fmt.Errorf("a %s binding takes no level and no prefix", StreamStderr)
	case err != nil:
		return err
	case d.Kind == DestGroup && !k.Groups[d.Name]:
		return fmt.Errorf("no admitted group is named %q", d.Name)
	case d.Kind == DestPrivate && d.Channel != "" && !k.Channels[d.Channel]:
		return fmt.Errorf("no channel is named %q", d.Channel)
	case d.Kind == DestChannel && !reservedChannelNames[d.Name]:
		return fmt.Errorf("channel %q has several conversations: name one as %s:<name> or %s:<subject>", d.Name, DestGroup, DestPrivate)
	case b.Stream == StreamStdout && b.Level < 1:
		return fmt.Errorf("level must be at least 1")
	case utf8.RuneCountInString(b.Prefix) > MaxPrefix:
		return fmt.Errorf("prefix is longer than %d characters", MaxPrefix)
	case strings.ContainsAny(b.Prefix, "\r\n"):
		return fmt.Errorf("prefix is one line")
	}
	return nil
}

// DestinationOwner is the person a binding's destination belongs to: the owner
// of the channel an admitted group or a named topic is in, the subject whose
// private conversation it is, or the node's owner for the node's own channel.
// ok is false where the destination belongs to no one this node knows.
func DestinationOwner(d Destination, chs []Channel, nodeOwner string) (owner string, ok bool) {
	switch d.Kind {
	case DestGroup:
		for _, c := range chs {
			for _, g := range c.Groups {
				if slices.Contains(g.Names(), d.Name) {
					return c.Owner, c.Owner != ""
				}
			}
		}
	case DestPrivate:
		return d.Name, d.Name != ""
	case DestChannel:
		if reservedChannelNames[d.Name] {
			return nodeOwner, nodeOwner != ""
		}
	}
	return "", false
}

// CheckBindingOwner checks that a binding names an agent of the person its
// destination belongs to: a destination follows only its owner's own agents.
// user is the agent's user.
func CheckBindingOwner(b Binding, user string, chs []Channel, nodeOwner string) error {
	d, err := ParseDestination(b.To)
	if err != nil {
		return err
	}
	owner, ok := DestinationOwner(d, chs, nodeOwner)
	switch {
	case !ok && d.Kind == DestChannel:
		return fmt.Errorf("%s belongs to the node's owner, and the node has none: set owner in the config", d)
	case !ok:
		return fmt.Errorf("%s belongs to no one", d)
	case user != owner:
		return fmt.Errorf("%s is %s's and agent %q is %s's: a destination follows only its owner's own agents", d, owner, b.Agent, user)
	}
	return nil
}

// Key identifies a checked binding: no agent is bound twice to one destination on
// one stream.
func (b Binding) Key() string { return b.Agent + "\x00" + b.Stream + "\x00" + b.To }

// check fills in the user surface's defaults and reports what is wrong with
// it (ADR-0162). A non-loopback listener requires trusted proxies.
func (u *UI) check(listen string) []string {
	var out []string
	if u.UserCodeTTL == 0 {
		u.UserCodeTTL = DefaultUserCodeTTL
	} else if u.UserCodeTTL < time.Second {
		out = append(out, "ui.user_code_ttl must be at least 1s")
	}
	if u.UserSessionTTL == 0 {
		u.UserSessionTTL = DefaultUserSessionTTL
	} else if u.UserSessionTTL < time.Second {
		out = append(out, "ui.user_session_ttl must be at least 1s")
	}
	u.UserClientHeader = strings.TrimSpace(u.UserClientHeader)
	if u.UserListen == "" {
		if len(u.UserOrigins)+len(u.UserTrustedProxies) > 0 || u.UserClientHeader != "" {
			out = append(out, "user origins and proxy settings need ui.user_listen")
		}
		return out
	}
	if _, _, err := net.SplitHostPort(u.UserListen); err != nil {
		return append(out, fmt.Sprintf("ui.user_listen: %v", err))
	}
	if sameAddress(u.UserListen, listen) {
		out = append(out, "ui.user_listen must not be the listen address: the admin API is served there")
	}
	seenOrigins := make(map[string]bool)
	for _, origin := range u.UserOrigins {
		if seenOrigins[origin] {
			out = append(out, fmt.Sprintf("ui.user_origins: duplicate origin %q", origin))
		}
		seenOrigins[origin] = true
		if !validUserOrigin(origin) {
			out = append(out, fmt.Sprintf("ui.user_origins: %q must be an HTTP(S) origin (scheme://host[:port])", origin))
		} else if canonical := canonicalUserOrigin(origin); canonical != origin {
			out = append(out, fmt.Sprintf("ui.user_origins: replace %q with %q", origin, canonical))
		}
	}
	u.UserProxyPrefixes = nil
	for _, raw := range u.UserTrustedProxies {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			ip, e := netip.ParseAddr(raw)
			if e != nil || ip.Zone() != "" {
				out = append(out, fmt.Sprintf("ui.user_trusted_proxies: %q must be an IP or CIDR", raw))
				continue
			}
			prefix = netip.PrefixFrom(ip, ip.BitLen())
		}
		if prefix.Addr().Is4In6() && prefix.Bits() < 96 {
			out = append(out, fmt.Sprintf("ui.user_trusted_proxies: mapped IPv4 prefix %q needs at least 96 bits", raw))
			continue
		}
		u.UserProxyPrefixes = append(u.UserProxyPrefixes, prefix)
	}
	if u.UserClientHeader != "" && !headerName.MatchString(u.UserClientHeader) {
		out = append(out, fmt.Sprintf("ui.user_client_header %q is not a header name", u.UserClientHeader))
	}
	if len(u.UserTrustedProxies) == 0 {
		if u.UserClientHeader != "" {
			out = append(out, "ui.user_client_header requires ui.user_trusted_proxies")
		}
		if err := checkLoopback(u.UserListen); err != nil {
			out = append(out, fmt.Sprintf("ui.user_listen: %v: set ui.user_trusted_proxies for a TLS proxy", err))
		}
	}
	return out
}

var originLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func validUserOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || raw != u.Scheme+"://"+u.Host || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return false
		}
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(host)
		return err == nil && ip.Is6() && ip.Zone() == ""
	}
	if len(host) > 254 {
		return false
	}
	for label := range strings.SplitSeq(strings.TrimSuffix(host, "."), ".") {
		if !originLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// canonicalUserOrigin formats a validated origin for exact matching.
func canonicalUserOrigin(raw string) string {
	u, _ := url.Parse(raw)
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil && ip.Is6() {
		if ip.Is4In6() {
			// Browsers serialize mapped addresses as hexadecimal IPv6 groups.
			v := ip.As4()
			host = fmt.Sprintf("[::ffff:%x:%x]", uint16(v[0])<<8|uint16(v[1]), uint16(v[2])<<8|uint16(v[3]))
		} else {
			host = "[" + ip.String() + "]"
		}
	}
	if port := u.Port(); port != "" {
		n, _ := strconv.Atoi(port)
		defaultPort := u.Scheme == "https" && n == 443 || u.Scheme == "http" && n == 80
		if !defaultPort {
			host += ":" + strconv.Itoa(n)
		}
	}
	return u.Scheme + "://" + host
}

// sameAddress reports whether two listen addresses would take the same port:
// the same port, on the same host written either way (localhost is
// 127.0.0.1), or on any host where one of them listens on every address.
// Port 0 is any free port, so it is the same as none.
func sameAddress(a, b string) bool {
	ah, ap, errA := net.SplitHostPort(a)
	bh, bp, errB := net.SplitHostPort(b)
	if errA != nil || errB != nil || ap != bp || ap == "0" {
		return false
	}
	norm := func(h string) string {
		if h == "localhost" {
			return "127.0.0.1"
		}
		if ip := net.ParseIP(h); ip != nil {
			if ip.IsUnspecified() {
				return ""
			}
			return ip.String()
		}
		return h
	}
	ah, bh = norm(ah), norm(bh)
	return ah == bh || ah == "" || bh == ""
}

// headerName is an HTTP header's name as a proxy sets one.
var headerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)

// The user surface's default durations (ADR-0162).
const (
	DefaultUserCodeTTL    = 10 * time.Minute
	DefaultUserSessionTTL = 12 * time.Hour
)

// checkLoopback accepts only a host:port whose host is a loopback address.
func checkLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("%q is not a loopback address", host)
	}
	return nil
}

// ValidateProfile reports whether p is a complete, valid agent profile.
func ValidateProfile(p core.Profile) error { return Loader{}.ValidateProfile(p) }

func (ld Loader) ValidateProfile(p core.Profile) error { return ld.validate(p) }

func (ld Loader) validate(p core.Profile) error {
	if err := checkPrompts(p); err != nil {
		return err
	}
	if !namePattern.MatchString(p.Name) {
		return fmt.Errorf("name %q must be lowercase letters, digits, '-' or '_'", p.Name)
	}
	if slices.Contains(core.ReservedNames, p.Name) {
		return fmt.Errorf("name %q is reserved: pao speaks as it", p.Name)
	}
	if slices.Contains(core.CommandWords, p.Name) {
		return fmt.Errorf("name %q is reserved: it is a pao command word", p.Name)
	}
	if p.User != "" && !channelNamePattern.MatchString(p.User) {
		return fmt.Errorf("user %q must name a subject: lowercase letters, digits, '-' or '_', at most 32", p.User)
	}
	if p.MessagePrefix != "" && !slices.Contains(core.Prefixes, p.MessagePrefix) {
		return fmt.Errorf("message_prefix %q must be one of %s", p.MessagePrefix, strings.Join(core.Prefixes, ", "))
	}
	if err := core.CheckMode(p.Mode); err != nil {
		return err
	}
	if p.Backend == "" {
		return errors.New("backend is required")
	}
	if p.Startup.Command == "" {
		return errors.New("startup.command is required")
	}
	if _, err := regexp.Compile(p.Startup.ReadyPattern); err != nil {
		return fmt.Errorf("startup.ready_pattern: %w", err)
	}
	if p.Startup.ReadyTimeout <= 0 {
		return errors.New("startup.ready_timeout must be positive")
	}
	if p.Transcript.Format == "" {
		return errors.New("transcript.format is required")
	}
	if p.Transcript.Path == "" {
		return errors.New("transcript.path is required")
	}
	if err := p.Levels.Validate(); err != nil {
		return fmt.Errorf("levels: %w", err)
	}
	if err := checkTools(p.Tools); err != nil {
		return fmt.Errorf("tools: %w", err)
	}
	for _, t := range p.Tags {
		if !namePattern.MatchString(t) {
			return fmt.Errorf("tag %q must be lowercase letters, digits, '-' or '_'", t)
		}
	}
	if err := p.Budget.Validate(); err != nil {
		return fmt.Errorf("budget: %w", err)
	}
	for _, h := range p.Egress.Pass {
		if err := proxy.CheckHost(h); err != nil {
			return fmt.Errorf("egress.pass: %w", err)
		}
	}
	if err := ld.checkCompact(p); err != nil {
		return err
	}
	if err := checkInstructions(p); err != nil {
		return err
	}
	return ld.Drivers().Check(p)
}

// DecodeFile decodes the YAML file at path into into. Unknown keys are an
// error, so a typo is not silently ignored.
func DecodeFile(path string, into any) error { return decodeFile(path, into) }

func decodeFile(path string, into any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(into); err != nil {
		return fmt.Errorf("%s: %s", path, staleHint(strings.TrimSpace(err.Error())))
	}
	return nil
}

// ProfileDefaults are the settings every agent profile takes unless it gives
// its own.
type ProfileDefaults struct {
	// Tools says which of the backend's own tools an agent is given unless its
	// profile gives a tools form of its own, which then replaces this one.
	Tools core.Tools `yaml:"tools"`
}

// checkTools refuses a form that is two at once, and a tool name that is
// empty, has space at either end or holds a control character: none of those
// names a tool. A kept tool is named bare: a rule such as Bash(git *) turns a
// tool off only in part, so it cannot say what is left on.
func checkTools(t core.Tools) error {
	if t.Keep != nil && (t.Disable != nil || t.All) {
		return errors.New("tools: give keep or disable, not both")
	}
	if t.Disable != nil {
		if err := toolNames("disable", *t.Disable); err != nil {
			return err
		}
	}
	if t.Keep != nil {
		if err := toolNames("keep", *t.Keep); err != nil {
			return err
		}
		for _, name := range *t.Keep {
			if strings.ContainsAny(name, "()") {
				return fmt.Errorf("keep: %q is a rule, not a tool name: keep names whole tools", name)
			}
		}
	}
	return nil
}

func toolNames(field string, names []string) error {
	seen := map[string]bool{}
	for _, name := range names {
		if name == "" || strings.TrimSpace(name) != name || strings.ContainsFunc(name, unicode.IsControl) {
			return fmt.Errorf("%s: %q is not a tool name", field, name)
		}
		if seen[name] {
			return fmt.Errorf("%s: %q is listed twice", field, name)
		}
		seen[name] = true
	}
	return nil
}

// headerNamePattern is an HTTP header name (RFC 9110 token).
var headerNamePattern = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")

// checkUpstreamWay checks how pao reaches a server and how it gives it its
// credential.
// loopbackURL reports whether raw names this host's loopback.
func loopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func checkUpstreamWay(u MCPUpstream) error {
	switch {
	case u.URL != "" && len(u.Command) > 0:
		return errors.New("give url or command, not both")
	case u.URL == "" && len(u.Command) == 0:
		return errors.New("give url or command")
	case u.CredentialEnv != "" && u.Secret != "":
		return errors.New("give credential_env or secret, not both")
	case u.OAuth != nil && (u.CredentialEnv != "" || u.Secret != ""):
		return errors.New("give oauth, secret or credential_env, only one")
	case u.OAuth != nil && u.URL == "":
		return errors.New("oauth is for an HTTP server; a local server takes its secret in secret_env")
	}
	if u.OAuth != nil {
		if err := checkUpstreamOAuth(*u.OAuth); err != nil {
			return fmt.Errorf("oauth: %w", err)
		}
	}
	if f := u.Forms; f != nil && (f.Allow == "" || f.Deny == "" || f.Allow == f.Deny) {
		return errors.New("forms must name the server's answer to allow one call and its answer to refuse it, two different ones")
	}
	if u.Secret != "" && !namePattern.MatchString(u.Secret) {
		return fmt.Errorf("secret %q is not a secret's name", u.Secret)
	}
	if u.URL != "" {
		if pu, err := url.Parse(u.URL); err != nil || (pu.Scheme != "https" && pu.Scheme != "http") || pu.Host == "" {
			return errors.New("url must be an http or https URL")
		}
		if u.CredentialEnv != "" && !envNamePattern.MatchString(u.CredentialEnv) {
			return errors.New("credential_env must name an environment variable")
		}
		if u.SecretEnv != "" {
			return errors.New("secret_env is for a local server; an HTTP server takes its secret in a header")
		}
		if u.Header != "" && (u.Secret == "" || !headerNamePattern.MatchString(u.Header)) {
			return errors.New("header must be a header name, and is given only with secret")
		}
		if slices.ContainsFunc([]string{"Pao-Agent", "Pao-Retire"}, func(h string) bool { return strings.EqualFold(h, u.Header) }) {
			return fmt.Errorf("header %s is the one pao names an agent in", u.Header)
		}
		if u.PerAgent && u.Secret == "" && u.CredentialEnv == "" && u.OAuth == nil && !loopbackURL(u.URL) {
			return errors.New("per_agent needs a server only pao can use: give it a secret, credential_env or oauth, or reach it on this host's loopback (ADR-0100 point 6)")
		}
		if u.View && !u.PerAgent {
			return errors.New("view is for a per_agent server: it shows one agent's session")
		}
		return nil
	}
	if u.View {
		return errors.New("view is for a per_agent server: it shows one agent's session")
	}
	if u.PerAgent {
		return errors.New("per_agent is for an HTTP server; a local server has no session per agent")
	}
	if u.Command[0] == "" {
		return errors.New("command must name a program")
	}
	switch {
	case u.CredentialEnv != "":
		return errors.New("credential_env is for an HTTP server; give a local server secret and secret_env")
	case u.Header != "":
		return errors.New("header is for an HTTP server; a local server takes its secret in secret_env")
	case (u.Secret == "") != (u.SecretEnv == ""):
		return errors.New("a local server's secret needs secret_env, and secret_env needs secret")
	case u.SecretEnv != "" && !envNamePattern.MatchString(u.SecretEnv):
		return errors.New("secret_env must name an environment variable")
	case slices.Contains([]string{"PATH", "HOME", "LANG"}, u.SecretEnv):
		return fmt.Errorf("secret_env %s is a variable pao sets itself", u.SecretEnv)
	}
	return nil
}

// checkUpstreamOAuth checks an upstream's OAuth credential on its own; the
// secrets it names are checked against the node's in checkUpstreamSecrets.
func checkUpstreamOAuth(o UpstreamOAuth) error {
	for _, e := range []struct{ field, url string }{{"auth_url", o.AuthURL}, {"token_url", o.TokenURL}} {
		pu, err := url.Parse(e.url)
		if err != nil || pu.Host == "" || (pu.Scheme != "https" && (pu.Scheme != "http" || !loopbackURL(e.url))) {
			return fmt.Errorf("%s must be an https URL", e.field)
		}
	}
	switch {
	case o.ClientID == "":
		return errors.New("client_id must be given")
	case !namePattern.MatchString(o.ClientSecret):
		return errors.New("client_secret must name one of the node's secrets")
	case !namePattern.MatchString(o.RefreshToken):
		return errors.New("refresh_token must name one of the node's secrets")
	case o.ClientSecret == o.RefreshToken:
		return errors.New("client_secret and refresh_token must be two secrets")
	case len(o.Scopes) == 0 || slices.ContainsFunc(o.Scopes, func(s string) bool { return s == "" || strings.ContainsAny(s, " \t\n") }):
		return errors.New("scopes must name at least one scope, each without spaces")
	}
	if o.RedirectURL != "" {
		pu, err := url.Parse(o.RedirectURL)
		if err != nil || pu.Scheme != "http" || !loopbackURL(o.RedirectURL) {
			return errors.New("redirect_url must be an http address on this host's loopback")
		}
	}
	return nil
}

// upstreamSecrets are the names of the node's secrets u's credential is made of.
func upstreamSecrets(u MCPUpstream) []string {
	if u.Secret != "" {
		return []string{u.Secret}
	}
	return u.OAuth.Secrets()
}

// checkUpstreamSecrets checks each server's secrets against the node's
// secrets: each exists, is not put into calls through the egress proxy, and
// belongs to one server alone (ADR-0053 point 1). An OAuth refresh token is
// held in a file, since pao writes it (ADR-0102 point 3).
func checkUpstreamSecrets(path string, us []MCPUpstream, ss []Secret) error {
	bound := map[string]string{}
	for i, u := range us {
		at := fmt.Sprintf("%s: mcp_upstreams[%d]", path, i)
		for _, name := range upstreamSecrets(u) {
			i := slices.IndexFunc(ss, func(s Secret) bool { return s.Name == name })
			if i < 0 {
				return fmt.Errorf("%s: no secret named %q is configured", at, name)
			}
			if ss[i].Inject != nil {
				return fmt.Errorf("%s: secret %q is injected through the egress proxy; a server's secret is its own", at, name)
			}
			if other, ok := bound[name]; ok {
				return fmt.Errorf("%s: secret %q is already the credential of server %q", at, name, other)
			}
			bound[name] = u.Name
		}
		if u.OAuth != nil {
			if i := slices.IndexFunc(ss, func(s Secret) bool { return s.Name == u.OAuth.RefreshToken }); i >= 0 && ss[i].File == "" {
				return fmt.Errorf("%s: oauth refresh_token %q must be a secret held in a file: pao writes it", at, u.OAuth.RefreshToken)
			}
		}
	}
	return nil
}

// BoundToUpstream includes the operator's reservation before first use and
// between bindings. Neither tasks nor agents may use a reserved credential
// (ADR-0053 point 1, ADR-0102 point 1, ADR-0138 point 3).
func (o Orchestrator) BoundToUpstream(name string) bool {
	if slices.Contains(o.MCPBindable.Secrets, name) {
		return true
	}
	return name != "" && slices.ContainsFunc(o.MCPUpstreams, func(u MCPUpstream) bool { return slices.Contains(upstreamSecrets(u), name) })
}

// ParseProfile reads a profile from its YAML text and checks it as loading the
// configuration does: the profile itself, its backend with the node's default
// tools applied, and its account. The management UI checks a profile it is
// about to write with it, so a profile it saves is one the node would load.
func ParseProfile(b []byte, o Orchestrator) (core.Profile, error) {
	var p core.Profile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil {
		return core.Profile{}, errors.New(strings.TrimSpace(err.Error()))
	}
	p = o.withWorkspace(p)
	if err := (Loader{}).checkProfile(p, o); err != nil {
		return core.Profile{}, err
	}
	return p, nil
}

// checkProfile checks an agent's resolved profile as loading the configuration
// does: the profile itself, its backend with the node's default tools applied,
// and its account.
func (ld Loader) checkProfile(p core.Profile, o Orchestrator) error {
	if err := ld.validate(p); err != nil {
		return err
	}
	if err := ld.CheckBackend(p, o); err != nil {
		return err
	}
	if err := o.CheckSkillsDelivered(p); err != nil {
		return err
	}
	return o.CheckAccount(p.Account)
}

// ToolsNote says which built-in tools p's tools form would turn off but its
// backend keeps on, as the node launches p, because pao's own tools are
// reached through them (ADR-0119 point 4); "" when there are none. what names
// p, as `agent "a"`.
func ToolsNote(what string, p core.Profile, o Orchestrator) string {
	return Loader{}.ToolsNote(what, p, o)
}

func (ld Loader) ToolsNote(what string, p core.Profile, o Orchestrator) string {
	a, ok := ld.Drivers()[p.Backend].(backend.ToolDisabler)
	if !ok {
		return ""
	}
	_, kept := backend.ToolsOff(p.WithToolDefaults(o.ProfileDefaults.Tools), a)
	if len(kept) == 0 {
		return ""
	}
	return fmt.Sprintf("%s: its tools setting would turn off %s, which pao's own tools are reached through; pao keeps %s on", what, strings.Join(kept, ", "), strings.Join(kept, ", "))
}

// CheckBackend checks p against its backend as the node launches it, with the
// node's default tools applied: a backend that cannot turn them off is refused
// when p is accepted, not when an agent first starts from it.
func CheckBackend(p core.Profile, o Orchestrator) error { return Loader{}.CheckBackend(p, o) }

func (ld Loader) CheckBackend(p core.Profile, o Orchestrator) error {
	if err := ld.Drivers().Check(o.withWorkspace(p).WithToolDefaults(o.ProfileDefaults.Tools)); err != nil {
		return fmt.Errorf("with profile_defaults: %w", err)
	}
	folder, err := o.MemoryFolder(p.Tags)
	if err != nil {
		return err
	}
	if folder != "" {
		return ld.Drivers().CheckMemoryMount(p)
	}
	return nil
}

// checkLogins checks each account's login (ADR-0111): its reader can take one,
// its secret is configured and the account's alone, not injected or named by
// tags of its own, and its issue day is a day not in the future.
func (ld Loader) checkLogins(path string, o Orchestrator) error {
	owner := map[string]string{}
	for i, a := range o.Accounts {
		if a.Login == nil {
			continue
		}
		at := fmt.Sprintf("%s: accounts[%d].login", path, i)
		l := a.Login
		m := ld.Drivers().Meters()[a.Reader]
		switch {
		case a.Metered == nil || !*a.Metered || m.Login == nil:
			return fmt.Errorf("%s: the %q reader takes no login: only a metered account whose backend takes its login at pao's proxy has one", at, a.Reader)
		case l.Secret == "":
			return fmt.Errorf("%s: secret must name the node secret holding the token", at)
		case l.Deliver != LoginDirect && l.Deliver != LoginProxy:
			return fmt.Errorf("%s: deliver must be %s (the agent is given the token, pao stays out of the provider connection) or %s (the agent holds a placeholder, pao fills the token in at its proxy): there is no default", at, LoginDirect, LoginProxy)
		case owner[l.Secret] != "":
			return fmt.Errorf("%s: secret %q is already account %q's login", at, l.Secret, owner[l.Secret])
		}
		owner[l.Secret] = a.Name
		s, ok := o.Secret(l.Secret)
		switch {
		case !ok:
			return fmt.Errorf("%s: secret %q is not a configured secret", at, l.Secret)
		case s.Inject != nil:
			return fmt.Errorf("%s: secret %q sets its own inject: an account's login goes only where its backend's login goes", at, l.Secret)
		case len(s.Tags) > 0:
			return fmt.Errorf("%s: secret %q sets tags: an account's login is never named by a task", at, l.Secret)
		case o.BoundToUpstream(l.Secret) || o.BoundToProvider(l.Secret) || o.BoundToGrant(l.Secret) || o.BoundToSSH(l.Secret) || o.BoundToSpeech(l.Secret):
			return fmt.Errorf("%s: secret %q is already held by something else", at, l.Secret)
		}
		day, err := time.Parse(LoginIssuedLayout, l.Issued)
		if err != nil {
			return fmt.Errorf("%s: issued must be the day the token was issued, YYYY-MM-DD", at)
		}
		if day.After(time.Now()) {
			return fmt.Errorf("%s: issued %s is in the future", at, l.Issued)
		}
	}
	return nil
}

// LoadForStartup returns skill source problems for the node log once logging is installed.
func LoadForStartup(path string) (*Config, []error, error) {
	var problems []error
	cfg, err := (Loader{startupProblems: &problems}).Load(path)
	return cfg, problems, err
}

// Loader checks configuration against a node's backend adapters.
// Its zero value uses the compiled adapters for standalone commands.
type Loader struct {
	startupProblems *[]error
	Backends        backend.Table
	// overlay stands in for files of the folder, to check a change before it is
	// written (a nil content is a file the change removes).
	overlay map[string][]byte
	// ignoreFolder reads the node as the old state files hold it, as an import
	// does.
	ignoreFolder bool
	// Own, when set, carries each write pao makes on its own to the managed
	// file (ADR-0055): it is given the file, the content written, a commit
	// message naming the change, and the write itself, which it runs once,
	// so a git-sourced folder commits and pushes the write (ADR-0140). The
	// error it returns is the write's.
	Own func(file string, content []byte, message string, write func() error) error
}

// decode reads path, or what the overlay says it is.
func (ld Loader) decode(path string, into any) error {
	if b, ok := ld.overlay[path]; ok {
		return decodeStrict(path, b, into)
	}
	return decodeFile(path, into)
}

func (ld Loader) Drivers() backend.Table {
	if ld.Backends == nil {
		return builtin.Table()
	}
	return ld.Backends
}

func (ld Loader) WeeklyOnly(a Account) bool { return ld.Drivers().Meters()[a.Reader].WeeklyOnly }

// Metrics configures GET /metrics (ADR-0156).
type Metrics struct {
	// TokenFile is a file holding the metrics token: a bearer token that
	// opens GET /metrics and no other route, so a scraper need not hold the
	// operator's token. pao reads it at start; the token itself never lives in
	// a config file. A relative path is resolved against the directory of the
	// orchestrator config. Unset, only the operator's token and the UI session
	// reach the metrics.
	TokenFile string `yaml:"token_file"`
}

// Logs is how pao rotates its logs, as logrotate would (package rotate): past
// MaxSizeMB a log becomes <name>.1, the older ones shift up, and the oldest
// beyond Keep is deleted.
type Logs struct {
	// HookWindow sets the log hook polling interval. Zero selects 10s.
	// The minimum is 1s. Changing it requires root-tier approval.
	HookWindow time.Duration `yaml:"hook_window,omitempty"`
	// MaxSizeMB is the size, in megabytes, a log rotates past. Default 10,
	// at most MaxLogMaxSizeMB.
	MaxSizeMB int `yaml:"max_size_mb"`
	// Keep is how many rotated files are kept beside the live one. Default
	// 5, at most MaxLogKeep.
	Keep int `yaml:"keep"`
}

// The logs settings' defaults and limits.
const (
	DefaultLogMaxSizeMB = 10
	MaxLogMaxSizeMB     = 1024
	DefaultLogKeep      = 5
	MaxLogKeep          = rotate.MaxKeep
)

// MaxSize is the rotation's size limit in bytes.
func (l Logs) MaxSize() int64 {
	return int64(cmp.Or(l.MaxSizeMB, DefaultLogMaxSizeMB)) << 20
}

// Kept is how many rotated files are kept.
func (l Logs) Kept() int { return cmp.Or(l.Keep, DefaultLogKeep) }

// QuietMinutes returns local start and end minutes, both zero when disabled.
func QuietMinutes(hours string) (int, int, error) {
	if hours == "" {
		return 0, 0, nil
	}
	a, b, _ := strings.Cut(hours, "-")
	start, e1 := time.Parse("15:04", a)
	end, e2 := time.Parse("15:04", b)
	if e1 != nil || e2 != nil || start.Equal(end) || len(hours) != 11 {
		return 0, 0, fmt.Errorf("notice_quiet_hours needs distinct HH:MM-HH:MM endpoints")
	}
	return start.Hour()*60 + start.Minute(), end.Hour()*60 + end.Minute(), nil
}
