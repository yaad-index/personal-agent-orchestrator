package local

import (
	"github.com/yaad-index/personal-agent-orchestrator/internal/action"

	"context"
	"net/http"
	"time"
)

// QuestionJSON is an approval question waiting for the operator's answer
// (ADR-0004). It is answered at POST /v1/decisions.
type QuestionJSON struct {
	ID    string    `json:"id"`
	Agent string    `json:"agent"`
	Tool  string    `json:"tool"`
	Text  string    `json:"text"`
	Asked time.Time `json:"asked"`
	// Binaries are the programs an "always" may remember more widely than
	// exactly (ADR-0091); none when it may not.
	Binaries []string `json:"binaries,omitempty"`
}

// LaunchProfileJSON is a profile an agent can be spawned from (ADR-0006).
type LaunchProfileJSON struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Backend      string `json:"backend"`
	Model        string `json:"model,omitempty"`
	Account      string `json:"account,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	ShareLogin   bool   `json:"share_login,omitempty"`
	// BuiltinTools is what an agent spawned from it has of its backend's own
	// tools; absent for a backend pao has no list of.
	BuiltinTools *BuiltinToolsJSON `json:"builtin_tools,omitempty"`
}

// LaunchProfileFailureJSON is a profile file the node left out of its launchProfiles, and why.
type LaunchProfileFailureJSON struct {
	File  string `json:"file"`
	Error string `json:"error"`
}

// TagJSON distinguishes the registry from current agent and grant references.
type TagJSON struct {
	Name       string `json:"name"`
	Registered bool   `json:"registered"`
	// Held is whether the operator holds it: a task or trigger the operator
	// owns may carry it. The operator holds every tag (ADR-0068 point 4).
	Held bool `json:"held"`
	// Carried reports current agent assignments.
	Carried bool `json:"carried"`
}

// BundleJSON is a tag as a capability bundle (ADR-0065): the tools it
// carries and its danger groups (ADR-0114), and what here carries it. A tag nothing defines is
// listed too, with no tools: it is empty.
type BundleJSON struct {
	Name string `json:"name"`
	// SecretNames lists only the configured names granted by this tag.
	SecretNames []string `json:"secret_names,omitempty"`
	// EnvNames lists the keys of the session variables configured on the tag.
	EnvNames []string `json:"env_names,omitempty"`
	// Declared says the tag is defined in the configuration's tag registry.
	Declared bool     `json:"declared"`
	Tools    []string `json:"tools"`
	// Groups are the tag's danger groups, by name.
	Groups []TagGroupJSON `json:"groups"`
	// Agents carry the tag; Tasks are the open tasks that require it.
	Agents []string `json:"agents"`

	Tasks []TaskRefJSON `json:"tasks"`
	// ToolInfo says where each of Tools comes from and how the gate reads a
	// call of it, in the same order.
	ToolInfo []ToolInfoJSON `json:"tool_info"`
	// Skills are the skills the tag carries (ADR-0070), as the node's source
	// describes them. SkillsError is why that source could not be read, when
	// it could not.
	Skills      []SkillRefJSON `json:"skills"`
	SkillsError string         `json:"skills_error,omitempty"`
	// Unattended says a task carrying only such tags may run under standing
	// authorization (unattended_tags).
	Unattended bool `json:"unattended"`
	// Granted are the access grants that name the tag, besides the
	// operator's: each lets its subject reach what of a kind carries it.
	Granted []TagGrantJSON `json:"granted"`
	// Users are the people who carry the tag (ADR-0068 point 2), so may give
	// it. The operator holds every tag.
	Users []string `json:"users"`
	// Exec is the tag's exec block (ADR-0074 point 2), when it has one: the
	// hosts carrying it reaches with the exec tool, and the commands it
	// admits and refuses there.
	Exec *ExecJSON `json:"exec,omitempty"`
	// Mounts are the folders the tag mounts into the confined agents that
	// carry it (ADR-0112), in the order the configuration names them.
	Mounts []MountJSON `json:"mounts"`
	// Secrets are the secrets the tag gives, each with where an injected one
	// is filled in and the variable the agent is given its placeholder in.
	// Never a value nor where the node reads it from.
	Secrets []SecretGrantJSON `json:"secrets"`
	// SSH are the destinations the tag makes eligible for signing with the
	// node key (ADR-0104 point 5), each address[:port].
	SSH []string `json:"ssh"`
	// LaunchTools are the backend's built-in tools the tag adds to an agent's
	// launch (#914).
	LaunchTools []string `json:"launch_tools"`
	// Mode is the permission mode the tag carries (ADR-0094); empty for none.
	Mode string `json:"mode,omitempty"`
	// Sandbox is the backend sandbox mode the tag sets (#914); empty for none.
	Sandbox string `json:"sandbox,omitempty"`
	// Loopback says the tag lets a confined shell bind local listeners.
	Loopback bool `json:"loopback,omitempty"`
	// TaskAdmin says the tag is a task-admin tag (ADR-0071).
	TaskAdmin bool `json:"task_admin,omitempty"`
	// Requires are the tags an agent carrying this one must carry too
	// (#613), as configured; RequiredBy are the tags that require it.
	Requires   []string `json:"requires"`
	RequiredBy []string `json:"required_by"`
	// Node is the node management level the tag gives (ADR-0137): "admin",
	// "root", or empty for neither.
	Node string `json:"node,omitempty"`
}

// SecretGrantJSON is a secret a tag gives: its name and, for an injected one,
// the hosts its value is filled in for and the variable that holds the
// agent's placeholder.
type SecretGrantJSON struct {
	Name        string   `json:"name"`
	InjectHosts []string `json:"inject_hosts,omitempty"`
	InjectEnv   string   `json:"inject_env,omitempty"`
}

// MountJSON is a folder a tag mounts: its path, its mode ("ro" or "rw"),
// whether more than one agent may hold it read-write at once, and the memory
// folder within it, if the tag names one (ADR-0116).
type MountJSON struct {
	Folder     string `json:"folder"`
	Mode       string `json:"mode"`
	Concurrent bool   `json:"concurrent,omitempty"`
	// At is where in each agent's home the folder is mounted, relative to
	// the home (ADR-0121 point 5).
	At string `json:"at"`
	// Memory is the memory folder's path, relative to the home of each agent
	// carrying the tag; empty where the mount holds none.
	Memory string `json:"memory,omitempty"`
}

// ExecJSON is a tag's command scope: its hosts, each user@address, and the
// rules that admit and refuse a command on every one of them.
type ExecJSON struct {
	Hosts []string       `json:"hosts"`
	Allow []action.Allow `json:"allow"`
	Deny  []action.Deny  `json:"deny"`
}

// TagGrantJSON is a grant naming a tag: its subject reaches the agents or
// tools (Kind) that carry the tag.
type TagGrantJSON struct {
	Subject string `json:"subject"`
	Kind    string `json:"kind"`
}

// ToolInfoJSON is one tool of a bundle: the MCP server it comes from, or that
// it is pao's exec tool, and the risk the gate reads a call of it
// at ("" for unclassified, so asked).
type ToolInfoJSON struct {
	Name    string `json:"name"`
	Server  string `json:"server,omitempty"`
	Command bool   `json:"command,omitempty"`
	Risk    string `json:"risk,omitempty"`
}

// SkillRefJSON is a skill a tag carries. Missing says the node's source does
// not list it; a user's own source may still.
type SkillRefJSON struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Missing     bool   `json:"missing,omitempty"`
}

// TagGroupJSON is one of a tag's danger groups (ADR-0114): its level, what
// allowing what it names does, and what it names. It binds what it names for
// every caller, not only the agents carrying the tag.
type TagGroupJSON struct {
	Name        string `json:"name"`
	Level       string `json:"level"`
	Description string `json:"description,omitempty"`
	// Tools are the tag's tools it names, each by its pao-side name.
	Tools []string `json:"tools"`
	// Matches are the tag's tools it names only for calls whose input
	// matches.
	Matches []ToolMatchJSON `json:"matches"`
	// Commands are the programs it names, by name or a pattern on one; a
	// program named only with certain options is spelled with them.
	Commands []string `json:"commands"`
}

// ToolMatchJSON is a tool and a regular expression over a call's input.
type ToolMatchJSON struct {
	Tool  string `json:"tool"`
	Match string `json:"match"`
}

// TaskRefJSON names a task.
type TaskRefJSON struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// ChannelJSON is one of the node's channels, by name and kind, with the
// groups and named topics it serves by name: what a destination or a default
// names, as group:<name>. It never
// carries a credential, the variable that holds one, an adapter option or a
// group's platform id.
type ChannelJSON struct {
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	Groups []string `json:"groups"`
}

// WithQuestions serves the approval questions waiting on this node at
// GET /v1/questions, oldest first.
func WithQuestions(list func() []QuestionJSON) Option { return func(s *Server) { s.questions = list } }

// WithChannels serves the node's channels at GET /v1/channels.
func WithChannels(list []ChannelJSON) Option { return func(s *Server) { s.channels = list } }

// WithLaunchProfiles serves the launchProfiles an agent can be spawned from at
// GET /v1/launch-profiles.
func WithLaunchProfiles(list func() ([]LaunchProfileJSON, error)) Option {
	return func(s *Server) { s.launchProfiles = list }
}

// WithLaunchProfileFailures serves the profile files the node left out at
// GET /v1/launch-profile-failures.
func WithLaunchProfileFailures(list func() ([]LaunchProfileFailureJSON, error)) Option {
	return func(s *Server) { s.launchProfileFailures = list }
}

// WithTags serves the tags the node knows at GET /v1/tags, for the UI to offer
// in place of free text.
func WithTags(list func() ([]TagJSON, error)) Option {
	return func(s *Server) { s.tags = list }
}

// WithBundles serves the tags as bundles at GET /v1/bundles, for the UI's
// Tags page.
func WithBundles(list func(ctx context.Context) ([]BundleJSON, error)) Option {
	return func(s *Server) { s.bundles = list }
}

func (s *Server) registerOperate(mux *http.ServeMux) {
	if s.questions != nil {
		mux.HandleFunc("GET /v1/questions", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, s.questions())
		}))
	}
	if s.channels != nil {
		mux.HandleFunc("GET /v1/channels", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, s.channels)
		}))
	}
	if s.launchProfiles != nil {
		mux.HandleFunc("GET /v1/launch-profiles", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			list, err := s.launchProfiles()
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, list)
		}))
	}
	if s.launchProfileFailures != nil {
		mux.HandleFunc("GET /v1/launch-profile-failures", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			list, err := s.launchProfileFailures()
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, list)
		}))
	}
	if s.tags != nil {
		mux.HandleFunc("GET /v1/tags", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			list, err := s.tags()
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, list)
		}))
	}
	if s.bundles != nil {
		mux.HandleFunc("GET /v1/bundles", s.auth(func(w http.ResponseWriter, r *http.Request) {
			list, err := s.bundles(r.Context())
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, list)
		}))
	}
}

// Tags lists the tags the node knows.
func (c *Client) Tags(ctx context.Context) ([]TagJSON, error) {
	var out []TagJSON
	err := c.do(ctx, http.MethodGet, "/v1/tags", nil, http.StatusOK, &out)
	return out, err
}

// Questions lists the approval questions waiting on the node.
func (c *Client) Questions(ctx context.Context) ([]QuestionJSON, error) {
	var out []QuestionJSON
	err := c.do(ctx, http.MethodGet, "/v1/questions", nil, http.StatusOK, &out)
	return out, err
}

// LaunchProfiles lists the launchProfiles an agent can be spawned from.
func (c *Client) LaunchProfiles(ctx context.Context) ([]LaunchProfileJSON, error) {
	var out []LaunchProfileJSON
	err := c.do(ctx, http.MethodGet, "/v1/launch-profiles", nil, http.StatusOK, &out)
	return out, err
}

// LaunchProfileFailures lists the profile files the node left out of its launchProfiles.
func (c *Client) LaunchProfileFailures(ctx context.Context) ([]LaunchProfileFailureJSON, error) {
	var out []LaunchProfileFailureJSON
	err := c.do(ctx, http.MethodGet, "/v1/launch-profile-failures", nil, http.StatusOK, &out)
	return out, err
}

// Channels lists the node's channels.
func (c *Client) Channels(ctx context.Context) ([]ChannelJSON, error) {
	var out []ChannelJSON
	err := c.do(ctx, http.MethodGet, "/v1/channels", nil, http.StatusOK, &out)
	return out, err
}

// Bundles lists the tags as bundles.
func (c *Client) Bundles(ctx context.Context) ([]BundleJSON, error) {
	var out []BundleJSON
	err := c.do(ctx, http.MethodGet, "/v1/bundles", nil, http.StatusOK, &out)
	return out, err
}
