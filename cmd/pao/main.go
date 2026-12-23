// Command pao is the node daemon and its operator CLI. It stays thin: parse
// flags, wire collaborators, run. Behaviour lives in internal/.
package main

import (
	"fmt"
	"io"
	"maps"
	"os"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/alecthomas/kong"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/daemon"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

// CLI is the root command tree.
type CLI struct {
	Version  VersionCmd  `cmd:"" help:"Print the build version."`
	Config   ConfigCmd   `cmd:"" help:"Inspect pao configuration."`
	Run      RunCmd      `cmd:"" help:"Run the node daemon."`
	Chat     ChatCmd     `cmd:"" help:"Talk to agents through the node's local channel."`
	Message  MessageCmd  `cmd:"" help:"Send one message to an agent as the operator, without waiting for its answer."`
	Mesh     MeshCmd     `cmd:"" help:"This node's place in a mesh: its key and the nodes it trusts."`
	Recipes  RecipesCmd  `cmd:"" help:"Recipes that temporary agents are spawned from."`
	Spawn    SpawnCmd    `cmd:"" help:"Start a temporary agent from a recipe."`
	Kill     KillCmd     `cmd:"" help:"Tear a temporary agent down, harvesting its outputs first."`
	Collect  CollectCmd  `cmd:"" help:"Harvest a stopped agent you launched, without ending it."`
	Agents   AgentsCmd   `cmd:"" help:"List the temporary agents and their status flags; with --all the configured agents too."`
	Stream   StreamCmd   `cmd:"" help:"Bind an agent's output to a channel, or clear the binding."`
	Bindings StandingCmd `cmd:"" help:"Standing bindings: which destinations follow an agent's output or stderr."`
	Watch    WatchCmd    `cmd:"" help:"Follow an agent's output on demand, here or on another node."`
	Attach   AttachCmd   `cmd:"" help:"Attach to an agent's terminal on this node; detach to leave it running."`
	View     ViewCmd     `cmd:"" help:"Pause, resume or backtrack the view of an agent's output."`
	Log      LogCmd      `cmd:"" help:"Pause or resume an agent's log channel."`
	Agent    AgentCmd    `cmd:"" help:"Start, stop or restart a configured agent."`
	Governor GovernorCmd `cmd:"" help:"The governor, which turns a request in plain words into one command to commit."`
	Access   AccessCmd   `cmd:"" help:"The access matrix: which agents each subject may reach."`
	Identity IdentityCmd `cmd:"" help:"Human subjects and the sender ids bound to them."`
	Channel  ChannelCmd  `cmd:"" help:"The node's chat channels and their default agents."`
	Inbound  InboundCmd  `cmd:"" help:"Inbounds the node received but did not act on."`
	Harvests HarvestsCmd `cmd:"" help:"Outputs harvested from killed temporary agents."`
	Budget   BudgetCmd   `cmd:"" help:"Each account's budget as the running node last read it, and the operator's budget overrides."`
	Tasks    TasksCmd    `cmd:"" help:"Tasks: the units of work pao dispatches to agents."`
	Triggers TriggersCmd `cmd:"" help:"Triggers: what fires a task, on a schedule or by hand."`
	Hook     HookCmd     `cmd:"" help:"The backend's pre-tool-call hook: ask the node's gate about an action."`
	Upstream UpstreamCmd `cmd:"" help:"Upstream MCP servers: authorize one whose credential is an OAuth refresh token."`

	EgressExec    EgressExecCmd    `cmd:"" name:"egress-exec" hidden:"" help:"Run a command whose only way out is the egress proxy (the daemon's, not for typing)."`
	EgressConnect EgressConnectCmd `cmd:"" name:"egress-connect" hidden:"" help:"Carry ssh through a confined agent's proxy (its ssh configuration's, not for typing)."`
	Statusline    StatuslineCmd    `cmd:"" hidden:"" help:"The status line pao installs on an agent: report its account's limits to the node (the backend's, not for typing)."`
}

// ConfigCmd groups the configuration commands.
type ConfigCmd struct {
	Check   ConfigCheckCmd   `cmd:"" help:"Validate the orchestrator config, every template and agent it references and every channel's adapter options."`
	Migrate ConfigMigrateCmd `cmd:"" help:"Convert an older configuration: split each old profile into a template and an agent (ADR-0065), and turn the tags' deny and ask rules into danger groups (ADR-0114), keeping each original beside it."`
}

// ConfigMigrateCmd converts old profiles into templates and agents, once.
type ConfigMigrateCmd struct {
	Path   string   `arg:"" type:"existingfile" help:"Path to the orchestrator config file."`
	Confer []string `name:"confer" placeholder:"AGENT:TAG" help:"Confirm that an agent or recipe carrying a tag should now have that tag's tools (repeatable)."`
}

// Run implements config migrate.
func (c ConfigMigrateCmd) Run() error {
	done, err := config.Migrate(c.Path, c.Confer...)
	for _, m := range done {
		line := fmt.Sprintf("%s -> template %s, agent %s (original kept as %s)", m.Profile, m.Template, m.Agent, m.Kept)
		switch {
		case m.Recipe != "":
			line = fmt.Sprintf("recipe %s converted (original kept as %s)", m.Recipe, m.Kept)
		case len(m.Tags) > 0:
			line = fmt.Sprintf("%s: tags %s added, each from a tool-tag grant it held (original kept as %s)", m.Agent, strings.Join(m.Tags, ", "), m.Kept)
		case m.Groups:
			line = fmt.Sprintf("%s: the tags' deny and ask rules became red danger groups, and every red group has a description (original kept as %s)", m.Config, m.Kept)
		case m.Config != "":
			line = fmt.Sprintf("%s: the tools' tags moved into tags: (original kept as %s)", m.Config, m.Kept)
		}
		if _, werr := fmt.Fprintln(os.Stdout, line); werr != nil {
			return werr
		}
	}
	if err != nil {
		return err
	}
	if len(done) == 0 {
		_, err = fmt.Fprintln(os.Stdout, "nothing to migrate: every profile is already a template, and every recipe already converted")
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, "check the result with: pao config check "+c.Path)
	return err
}

// ConfigCheckCmd loads and validates a config without starting anything.
type ConfigCheckCmd struct {
	Path string `arg:"" type:"existingfile" help:"Path to the orchestrator config file."`
}

// Run implements config check.
func (c ConfigCheckCmd) Run() error { return c.run(os.Stdout) }

func (c ConfigCheckCmd) run(w io.Writer) error {
	cfg, err := config.Load(c.Path)
	if err != nil {
		return err
	}
	if err := builtin.CheckChannels(c.Path, cfg.Orchestrator); err != nil {
		return err
	}
	if err := checkSkills(cfg); err != nil {
		return err
	}
	notes, err := daemon.CheckRecipes(cfg.Orchestrator)
	if err != nil {
		return err
	}
	if err := daemon.CheckInjected(cfg); err != nil {
		return err
	}
	notes = append(notes, cfg.Orchestrator.Priorities.Notes()...)
	templates, err := config.LoadTemplates(cfg.Orchestrator.ProfilesDir)
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(templates)) {
		if n := config.ToolsNote(fmt.Sprintf("template %q", name), templates[name], cfg.Orchestrator); n != "" {
			notes = append(notes, n)
		}
	}
	if _, err := fmt.Fprintf(w, "ok: node %q, %d agent profile(s)\n", cfg.Orchestrator.Node, len(cfg.Profiles)); err != nil {
		return err
	}
	for _, n := range notes {
		if _, err := fmt.Fprintln(w, "note: "+n); err != nil {
			return err
		}
	}
	if m := cfg.Orchestrator.ManagedPath(); m != "" {
		n := 0
		for _, ch := range cfg.Orchestrator.Channels {
			if cfg.Orchestrator.ManagedChannel(ch.Name) {
				n++
			}
		}
		// The file pao writes is named, so it is never a surprise (ADR-0055).
		_, err = fmt.Fprintf(w, "managed by pao: %s, %d channel(s)\n", m, n)
	}
	return err
}

// checkSkills checks the skills the agents' tags carry against the node's
// source (ADR-0070 point 3). A user's own source is on the subject record,
// which the node holds while it runs, so an agent with a user is checked as
// far as the node's source goes: that it reads as valid.
func checkSkills(cfg *config.Config) error {
	o := cfg.Orchestrator
	for _, p := range cfg.Profiles {
		if p.User == "" {
			if err := o.CheckSkillNames(p, ""); err != nil {
				return err
			}
			continue
		}
		if o.Skills != "" && len(o.SkillsOf(p.Tags)) > 0 {
			if _, err := skills.Load(o.Skills); err != nil {
				return err
			}
		}
	}
	return nil
}

// VersionCmd prints the build's version, commit and build time.
type VersionCmd struct{}

// Run implements the version command.
func (VersionCmd) Run() error {
	_, err := fmt.Fprintln(os.Stdout, versionLine())
	return err
}

// Set at build time by `make build`: -ldflags "-X main.version=... -X
// main.commit=... -X main.date=...". A plain `go build` leaves them empty, and
// the module version and VCS details Go records in the binary stand in.
var version, commit, date string

func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "devel"
}

// versionLine is the version, with the commit and build time where known.
func versionLine() string {
	c, when, dirty := commit, "", false
	if date != "" {
		when = "built " + date
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch {
			case s.Key == "vcs.revision" && c == "":
				c = s.Value
			case s.Key == "vcs.time" && when == "":
				// Go records the commit's time, not the build's.
				when = "committed " + s.Value
			case s.Key == "vcs.modified" && commit == "":
				dirty = s.Value == "true"
			}
		}
	}
	return formatVersion(buildVersion(), c, when, dirty)
}

// formatVersion is v with its commit and when, an already-labelled time.
func formatVersion(v, commit, when string, dirty bool) string {
	var extra []string
	if commit != "" {
		if len(commit) > 12 {
			commit = commit[:12]
		}
		if dirty {
			commit += "-dirty"
		}
		extra = append(extra, "commit "+commit)
	}
	if when != "" {
		extra = append(extra, when)
	}
	if len(extra) == 0 {
		return v
	}
	return v + " (" + strings.Join(extra, ", ") + ")"
}

// startEnv is the environment pao started with. The node takes credentials
// out of its own environment as it starts, so a restart in the same process
// (from the management UI) starts again from this one.
var startEnv = os.Environ()

// lookupStartEnv looks a variable up in startEnv.
func lookupStartEnv(name string) (string, bool) {
	for _, kv := range startEnv {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v, true
		}
	}
	return "", false
}

func main() {
	// pao re-runs itself as the setup step of a confined agent's namespaces
	// (ADR-0049); that step is not a command line to parse.
	if confine.IsInner() {
		os.Exit(confine.Inner())
	}
	ctx := kong.Parse(&CLI{},
		kong.Name("pao"),
		kong.Description("personal-agent-orchestrator: routes input to coding-agent harnesses."),
	)
	ctx.FatalIfErrorf(ctx.Run())
}
