package claudecode

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/shell"
)

// Name is the backend name a profile gives to run Claude Code.
const Name = "claude-code"

// Adapter is the Claude Code backend adapter (ADR-0025). It shuts out every
// category with Claude Code's own options:
//
//   - instructions: claudeMdExcludes for the instruction files in each directory
//     above the working directory and in the user's own configuration;
//   - mcp: --strict-mcp-config, so only the configuration pao gives is read;
//   - skills: the user's skills and commands folders hidden in a confined
//     agent's namespace (see HomeHides), the user setting source left out with
//     settings, and CLAUDE_CODE_SYNC_SKILLS off, for skills synced from the
//     account (ADR-0117 point 2). Slash commands stay on: the built-ins are how
//     pao compacts an agent, and the profile's own skills load (points 1 and 4);
//   - settings: --setting-sources project,local, so the user's settings file is
//     not read, and CLAUDE_CODE_SYNC_PLUGINS off, for plugins synced from the
//     account;
//   - memory: autoMemoryEnabled false.
//
// Claude Code reads the user's own MCP servers (in the user's configuration
// file) and the user's own skills through the same setting source as the
// user's settings. So inheriting mcp alone opens the account's connectors, and
// inheriting skills alone the skills synced from the account; the user's own
// MCP servers and skills open only when settings is inherited too. Isolating
// settings shuts them out with it: more is shut out than the profile asked,
// never less. Inheriting settings but not skills leaves only the hidden
// folders to keep the user's skills out, so such a profile runs confined or
// not at all (ADR-0117 point 3).
//
// It always gives pao's MCP configuration and pao's gate hook. The hook is
// given through --settings, which Claude Code applies whatever the setting
// sources, so shutting out the user's settings never removes the gate.
type Adapter struct{}

var _ backend.Adapter = Adapter{}

var _ backend.ToolDisabler = Adapter{}

// owned are the options and environment variables the adapter sets, or that
// change what Claude Code loads (--bare and --safe-mode also drop the hook that
// is pao's gate). --disable-slash-commands is no longer set (ADR-0117 point
// 1) but stays owned: a profile that set it would turn off the compact
// command pao types into the agent's pane.
var owned = []string{"--strict-mcp-config", "--mcp-config", "--disable-slash-commands", "--setting-sources", "--settings", "--tools", "--bare", "--safe-mode", envSyncPlugins, envSyncSkills}

// Claude Code's switches for loading plugins and skills synced from the user's
// account. Whether they keep synced ones out has not been seen: no account they
// were tried on had any. They are set as a defensive default.
const (
	envSyncPlugins = "CLAUDE_CODE_SYNC_PLUGINS"
	envSyncSkills  = "CLAUDE_CODE_SYNC_SKILLS"
)

var ownedPattern = func() []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(owned))
	for i, o := range owned {
		out[i] = regexp.MustCompile(`(^|[^-\w])` + regexp.QuoteMeta(o) + `($|[^-\w])`)
	}
	return out
}()

// The question Claude Code asks on starting in a working directory it has not
// been told to trust, answered by where its cursor is: moved from the No option
// to the Yes option next to it, then confirmed. Claude Code records the yes for
// that directory alone.
//
// Its wording changes between versions ("Is this a project you created or one
// you trust?", "Trust this folder?"), so it is known by its shape: a question
// line about trust, then a menu of a Yes option and a No option on adjacent
// lines, numbered or not, in either order. Each prompt names the cursor state
// its key applies in, so the keys reach yes from either starting position,
// Enter is only ever sent with the cursor on yes, and a key the dialog did not
// take yet is sent again while the state stays shown.
const (
	trustQuestion = `(?i:trust)[^\n]*\?`
	trustYes      = `(?:\d+\.\s*)?Yes\b`
	trustNo       = `(?:\d+\.\s*)?No\b`
	trustTries    = 10
)

var (
	trustDown = backend.Prompt{
		About:   "trust the working directory (down to yes)",
		Pattern: regexp.MustCompile(`(?ms)` + trustQuestion + `.*^\s*❯\s*` + trustNo + `[^\n]*\n\s*` + trustYes),
		Keys:    []string{"Down"},
		Tries:   trustTries,
	}
	trustUp = backend.Prompt{
		About:   "trust the working directory (up to yes)",
		Pattern: regexp.MustCompile(`(?ms)` + trustQuestion + `.*^\s*` + trustYes + `[^\n]*\n\s*❯\s*` + trustNo),
		Keys:    []string{"Up"},
		Tries:   trustTries,
	}
	trustConfirm = backend.Prompt{
		About: "trust the working directory (confirm)",
		Pattern: regexp.MustCompile(`(?ms)` + trustQuestion + `.*(?:^\s*❯\s*` + trustYes + `[^\n]*\n\s*` + trustNo +
			`|^\s*` + trustNo + `[^\n]*\n\s*❯\s*` + trustYes + `)`),
		Keys:  []string{"Enter"},
		Tries: trustTries,
	}
)

var _ backend.Prompter = Adapter{}

// Prompts implements backend.Prompter: the question whether to trust the working
// directory. It is safe to answer for a provisioned profile too, since Command
// shuts out every setting source in a provisioned directory.
// APIHost is the host Claude Code reaches its model at. Behind the egress
// plane it is passed for every agent on this backend.
const APIHost = "api.anthropic.com"

// PassHosts returns the host the backend must reach to run at all.
func (Adapter) PassHosts(core.Profile) []string { return []string{APIHost} }

func (Adapter) Prompts(core.Profile) []backend.Prompt {
	return []backend.Prompt{trustDown, trustUp, trustConfirm}
}

// Isolates implements backend.Adapter: Claude Code can shut out every category.
func (Adapter) Isolates() []backend.Category { return backend.Categories }

// Owned implements backend.Adapter. It looks for each option as a word anywhere
// in the command, so an option inside a quoted argument is reported too: a
// refusal it did not need is visible, a merge it missed is not.
func (Adapter) Owned(command string) []string {
	var out []string
	for i, re := range ownedPattern {
		if re.MatchString(command) {
			out = append(out, owned[i])
		}
	}
	return out
}

// Command implements backend.Adapter. The adapter's options follow the
// profile's command, which is the program and its own options.
func (Adapter) Command(p core.Profile, l backend.Launch) (backend.Start, error) {
	inherits, err := backend.Inherits(p)
	if err != nil {
		return backend.Start{}, err
	}
	if l.Hook == "" {
		return backend.Start{}, backend.ErrNoHook
	}
	if l.MCPServer == "" {
		return backend.Start{}, errors.New("no name for pao's MCP server")
	}
	settings := map[string]any{"hooks": hooks(l.Hook, int(l.HookTimeout.Seconds()))}
	if l.StatusLine != "" {
		// Given through --settings, pao's status line stands above any the
		// working directory's own settings give, and leaves the operator's own
		// settings as they are (ADR-0110 point 2).
		settings["statusLine"] = statusLine(l.StatusLine)
	}
	on, keeps := backend.ToolsOn(p, Adapter{})
	if off, _ := backend.ToolsOff(p, Adapter{}); len(off) > 0 && !keeps {
		// Claude Code takes a denied tool out of the agent's tool list, and a
		// deny wins over any allow, so nothing the profile loads can give it back.
		settings["permissions"] = map[string]any{"deny": off}
	}
	if !inherits[backend.Instructions] {
		if l.Home == "" {
			return backend.Start{}, errors.New("no home directory to shut out the user's instructions from")
		}
		settings["claudeMdExcludes"] = Excludes(l.Home, p.Workdir)
	}
	switch {
	case l.Memory != "":
		// The memory folder its tags give it is where its auto-memory is read
		// and written, the user's own memory not among it (ADR-0116 point 2).
		settings["autoMemoryEnabled"] = true
		settings["autoMemoryDirectory"] = l.Memory
	case !inherits[backend.Memory]:
		settings["autoMemoryEnabled"] = false
	}
	sb, err := json.Marshal(settings)
	if err != nil {
		return backend.Start{}, err
	}

	var args []string
	var env []string
	if !inherits[backend.MCP] {
		args = append(args, "--strict-mcp-config")
	}
	args = append(args, "--mcp-config", MCPConfig(l.MCPServer))
	if !inherits[backend.Skills] {
		// The user's own skills are kept out by what loads, not by turning
		// slash commands off (ADR-0117 points 1 and 2): see HomeHides.
		env = append(env, envSyncSkills+"=0")
	}
	switch {
	case p.Provisioned && inherits[backend.Settings]:
		// A provisioned directory's settings are its source's, not the operator's
		// (ADR-0033 point 1): only the user's own, which the profile inherits.
		args = append(args, "--setting-sources", "user")
	case p.Provisioned:
		// No setting source at all: neither the user's nor any in the directory.
		args = append(args, "--setting-sources", "")
		env = append(env, envSyncPlugins+"=0")
	case !inherits[backend.Settings]:
		args = append(args, "--setting-sources", "project,local")
		env = append(env, envSyncPlugins+"=0")
	}
	args = append(args, "--settings", string(sb))
	if keeps {
		// Claude Code starts with only the built-in tools --tools names
		// (ADR-0119 point 2).
		args = append(args, "--tools", strings.Join(on, ","))
	}

	if p.ResumeID != "" {
		id, err := (Adapter{}).ResumeSession(p, l)
		if err != nil {
			return backend.Start{}, err
		}
		if id != p.ResumeID {
			return backend.Start{}, errors.New("recorded session changed")
		}
		args = append(args, "--resume", id)
	}
	var b strings.Builder
	if l.Login {
		// The shell the pane runs drops them before anything the profile
		// starts: none can outrank the injected login (ADR-0111 point 5).
		b.WriteString("unset " + strings.Join(loginScrub, " ") + "; ")
	}
	b.WriteString(strings.TrimRight(p.Startup.Command, " \t"))
	for _, a := range args {
		b.WriteByte(' ')
		b.WriteString(shell.Quote(a))
	}
	return backend.Start{Command: b.String(), Env: env}, nil
}

// MCPConfig is the MCP configuration that points an agent at its node's MCP
// server under the name server. It carries no secret: Claude Code fills in the
// address and the agent's token from the environment the node started it with.
func MCPConfig(server string) string {
	b, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{
		server: map[string]any{
			"type": "http",
			"url":  "${" + backend.EnvMCPURL + "}",
			"headers": map[string]string{
				"Authorization": "Bearer ${" + backend.EnvAgentToken + "}",
			},
		},
	}})
	return string(b)
}

// Excludes are the claudeMdExcludes patterns that shut out every instruction
// file Claude Code would load from outside workdir: those in each directory
// above it, and the user's own. Claude Code matches them against absolute
// paths. Both the working directory as given and with its symbolic links
// resolved are covered, whichever Claude Code sees.
func Excludes(home, workdir string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(dir string, files ...string) {
		for _, f := range files {
			p := globEscape(dir) + "/" + f
			if dir == "/" {
				p = "/" + f
			}
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	for _, home := range variants(home) {
		add(filepath.Join(home, ".claude"), "CLAUDE*.md", "rules/**")
	}
	for _, wd := range variants(workdir) {
		for dir := filepath.Dir(wd); ; dir = filepath.Dir(dir) {
			add(dir, "CLAUDE*.md")
			add(filepath.Join(dir, ".claude"), "CLAUDE*.md", "rules/**")
			if dir == filepath.Dir(dir) {
				break
			}
		}
	}
	return out
}

// variants is dir made absolute and clean, and, if different, with its symbolic
// links resolved.
func variants(dir string) []string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = filepath.Clean(dir)
	}
	out := []string{abs}
	if real, err := filepath.EvalSymlinks(abs); err == nil && real != abs {
		out = append(out, real)
	}
	return out
}

// globEscape escapes the characters a glob pattern gives a meaning, so a
// directory name is matched as itself.
func globEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`\*?[]{}()!+@`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
