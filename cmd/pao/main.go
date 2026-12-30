// Command pao is the node daemon and its operator CLI. It stays thin: parse
// flags, wire collaborators, run. Behaviour lives in internal/.
package main

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime/debug"
	"strings"

	"github.com/alecthomas/kong"

	"github.com/yaad-index/personal-agent-orchestrator/internal/daemon"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodelog"
)

// CLI is the root command tree.
type CLI struct {
	NodeLog  NodeLogCmd  `cmd:"" help:"Read recent node events from state, even offline."`
	Version  VersionCmd  `cmd:"" help:"Print the build version."`
	Config   ConfigCmd   `cmd:"" help:"Inspect pao configuration."`
	Run      RunCmd      `cmd:"" help:"Run the node daemon."`
	Chat     ChatCmd     `cmd:"" help:"Talk to agents through the node's local channel."`
	Message  MessageCmd  `cmd:"" help:"Send one message to an agent as the operator, without waiting for its answer."`
	Spawn    SpawnCmd    `cmd:"" help:"Start an agent from a profile."`
	Kill     KillCmd     `cmd:"" help:"Tear an agent down, harvesting its outputs first."`
	Collect  CollectCmd  `cmd:"" help:"Harvest a stopped agent you launched, without ending it."`
	Agents   AgentsCmd   `cmd:"" help:"List the agents and their status flags."`
	Stream   StreamCmd   `cmd:"" help:"Bind an agent's output to a channel, or clear the binding."`
	Bindings StandingCmd `cmd:"" help:"Standing bindings: which destinations follow an agent's output or stderr."`
	Watch    WatchCmd    `cmd:"" help:"Follow an agent's output on demand."`
	Attach   AttachCmd   `cmd:"" help:"Attach to an agent's terminal on this node; detach to leave it running."`
	View     ViewCmd     `cmd:"" help:"Pause, resume or backtrack the view of an agent's output."`
	Agent    AgentCmd    `cmd:"" help:"Start, stop or restart an agent."`
	Reload   ReloadCmd   `cmd:"" help:"Read the configuration again and put it in effect without a restart; refused whole when it changes a setting only a restart takes."`
	Mounts   MountsCmd   `cmd:"" help:"The folders tags mount into agents: list them with the changes waiting for a restart, or clean up what no live agent owns."`
	Access   AccessCmd   `cmd:"" help:"The access matrix: which agents each subject may reach."`
	Identity IdentityCmd `cmd:"" help:"Human subjects and the sender ids bound to them."`
	Channel  ChannelCmd  `cmd:"" help:"The node's chat channels and their default agents."`
	Inbound  InboundCmd  `cmd:"" help:"Inbounds the node received but did not act on."`
	Harvests HarvestsCmd `cmd:"" help:"Outputs harvested from killed agents."`
	Budget   BudgetCmd   `cmd:"" help:"Each account's budget as the running node last read it."`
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
	Check    ConfigCheckCmd    `cmd:"" help:"Validate the orchestrator config, every profile it references and every channel's adapter options. Refuses agent files, which are withdrawn."`
	Sync     ConfigSyncCmd     `cmd:"" help:"Update a configuration folder that is a git working tree from its remote, validating the new commit first."`
	Rollback ConfigRollbackCmd `cmd:"" help:"Move a configuration folder that is a git working tree back to an older ref, validating it first."`
	Upgrade  ConfigUpgradeCmd  `cmd:"" hidden:"" help:"Apply this build's upgrades to a configuration file an earlier build ran (an update's, not for typing)."`

	MigrateProfiles  ConfigMigrateProfilesCmd  `cmd:"" name:"migrate-profiles" help:"Convert legacy launch definitions to profiles and update tasks, triggers and harvests. Preview unless --apply is given."`
	MigrateWorkflows ConfigMigrateWorkflowsCmd `cmd:"" name:"migrate-workflows" help:"Reduce profiles that carry a workflow to provider-model pairs, moving instructions to skills and tools and sandbox to tags. Preview unless --apply is given."`
}

// ConfigCheckCmd loads and validates a config without starting anything.
type ConfigCheckCmd struct {
	Path string `arg:"" type:"existingfile" help:"Path to the orchestrator config file."`
}

// Run implements config check.
func (c ConfigCheckCmd) Run() error { return c.run(os.Stdout) }

func (c ConfigCheckCmd) run(w io.Writer) error {
	cfg, notes, err := daemon.CheckConfig(c.Path)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "ok: node %q\n", cfg.Orchestrator.Node); err != nil {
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
	nodelog.Install("")
	ctx := kong.Parse(&CLI{},
		kong.Name("pao"),
		kong.Description("personal-agent-orchestrator: routes input to coding-agent harnesses."),
	)
	err := ctx.Run()
	if err != nil && strings.HasPrefix(ctx.Command(), "run ") {
		// Configuration and transport errors may include input values.
		slog.Error("node failed to run. Check the configuration with pao config check")
		os.Exit(1)
	}
	ctx.FatalIfErrorf(err)
}
