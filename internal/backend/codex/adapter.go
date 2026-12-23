// Package codex runs the interactive Codex CLI under pao's terminal driver.
package codex

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const Name = "codex"

// Adapter uses a Responses provider with an environment-supplied key.
// The test endpoint is private to the package. Profiles cannot redirect keys.
type Adapter struct{ endpoint string }

var (
	_ backend.Adapter         = Adapter{}
	_ backend.Readiness       = Adapter{}
	_ backend.Transcripter    = Adapter{}
	_ backend.ContextReporter = Adapter{}
	_ backend.Hooker          = Adapter{}
	_ backend.Keeper          = Adapter{}
	_ backend.Egresser        = Adapter{}
)

func (Adapter) BindsWorkspace()                         {}
func (Adapter) TranscriptReader() core.TranscriptReader { return Reader{} }
func (Adapter) TranscriptFormat() string                { return Name }
func (Adapter) ContextReader() core.ContextReader       { return Reader{} }
func (Adapter) KeptDirs() []string                      { return []string{".codex"} }
func (Adapter) PassHosts(p core.Profile) []string {
	if subscription(p) {
		return []string{"chatgpt.com", "auth.openai.com"}
	}
	return []string{"api.openai.com"}
}

// A private CODEX_HOME keeps native memory separate. Do not promise isolation
// of project or ancestor settings, instructions, MCP servers or skills.
func (Adapter) Isolates() []backend.Category { return []backend.Category{backend.Memory} }

func (Adapter) TranscriptDir(home, wd string) string {
	return filepath.Join(home, ".pao.codex", fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.Clean(wd)))))
}

// Accept only an interactive launch. A prompt, resume selector or config
// override could change the transcript binding or the effective policy.
const chatLogin = " -c forced_login_method=chatgpt"

func subscription(p core.Profile) bool {
	return strings.HasPrefix(p.Startup.Command, "codex"+chatLogin)
}

const (
	memoryOption    = " --enable memories"
	editOption      = " --sandbox workspace-write"
	shellOption     = " --enable shell_tool"
	readShellOption = " --sandbox read-only" + shellOption
	startupUsage    = "codex [-c forced_login_method=chatgpt] [--model MODEL] [--enable memories] [--sandbox workspace-write [--enable shell_tool] | --sandbox read-only --enable shell_tool]"
)

func shellEnabled(p core.Profile) bool {
	return strings.HasSuffix(p.Startup.Command, shellOption)
}

func edits(p core.Profile) bool {
	return strings.HasSuffix(strings.TrimSuffix(p.Startup.Command, shellOption), editOption)
}

var startup = regexp.MustCompile(`^codex(` + regexp.QuoteMeta(chatLogin) + `)?( (--model|-m) [a-zA-Z0-9][a-zA-Z0-9._-]*)?(` + regexp.QuoteMeta(memoryOption) + `)?(` +
	regexp.QuoteMeta(editOption) + `(` + regexp.QuoteMeta(shellOption) + `)?|` + regexp.QuoteMeta(readShellOption) + `)?$`)
var serverName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func (Adapter) Owned(command string) []string {
	if !startup.MatchString(command) {
		return []string{"arguments other than " + startupUsage}
	}
	return nil
}

const loginFailed = ".pao-login-failed"

func workspaceOption(p core.Profile) string {
	if p.WorkspaceID == "" {
		return ""
	}
	return " -c forced_chatgpt_workspace_id=" + p.WorkspaceID
}

func loginError(p core.Profile) error {
	home, err := loginHome(p)
	if err != nil {
		return err
	}
	return fmt.Errorf("ChatGPT login missing or failed for %s. Sign in again with CODEX_HOME=%s codex -c cli_auth_credentials_store=file%s login --device-auth", p.Name, backend.ShellQuote(home), workspaceOption(p))
}

// LaunchError survives a pane that exits before the first capture. Never
// forward the native status output, which can include account details.
func (a Adapter) LaunchError(p core.Profile, cause error) error {
	if !subscription(p) || a.CheckProfile(p) != nil {
		return cause
	}
	if failedLogin(filepath.Join(p.Transcript.Path, "live")) {
		return fmt.Errorf("%v: %w", loginError(p), cause)
	}
	return cause
}

func (a Adapter) Command(p core.Profile, l backend.Launch) (backend.Start, error) {
	return a.command(p, l, "", "")
}

// A worker socket is supplied only by the managed launch owner, never
// by an agent profile. Ordinary configured sessions keep the local TUI.
func (a Adapter) command(p core.Profile, l backend.Launch, socket, lease string) (backend.Start, error) {
	var zero backend.Start
	if !startup.MatchString(p.Startup.Command) {
		return zero, errors.New("expected " + startupUsage)
	}
	if p.Provisioned || l.Login {
		return zero, errors.New("codex does not support provisioned settings isolation or account login injection")
	}
	// Only the profile can authorize background model requests. A tag
	// chooses storage and cannot enable memory on its own.
	enabled := strings.Contains(p.Startup.Command, memoryOption)
	if enabled && socket != "" {
		return zero, errors.New("managed Codex workers do not support native memory")
	}
	if !enabled && l.Memory != "" {
		return zero, errors.New("codex memory mounts require --enable memories in the startup command")
	}
	// Render the option in the managed config for both login methods.
	p.Startup.Command = strings.Replace(p.Startup.Command, memoryOption, "", 1)
	if err := checkMemoryTarget(p, l); err != nil {
		return zero, err
	}
	if l.Memory != "" {
		if err := checkMemorySource(l.MemorySource); err != nil {
			return zero, err
		}
	}
	overrides, err := toolOverrides(p)
	if err != nil {
		return zero, err
	}
	if l.Hook == "" {
		return zero, backend.ErrNoHook
	}
	if !serverName.MatchString(l.MCPServer) {
		return zero, errors.New("invalid MCP server name")
	}
	if p.Name == "" || !filepath.IsAbs(l.Home) || !filepath.IsAbs(p.Workdir) || strings.ContainsAny(p.Workdir, "\n\r\x00") ||
		p.Transcript.Format != Name || p.Transcript.Path != a.TranscriptDir(l.Home, p.Workdir) {
		return zero, errors.New("codex requires an absolute home and workdir and its own transcript directory")
	}
	if socket != "" || lease != "" {
		for _, path := range []string{socket, lease} {
			if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\n\r\x00") {
				return zero, errors.New("managed Codex requires a private socket and lease directory with clean absolute paths")
			}
		}
		if !subscription(p) || !p.AssignedHome || !p.Mode.Confined() || !edits(p) || !shellEnabled(p) || l.MCPURL == "" {
			return zero, errors.New("managed Codex requires a confined assigned home, ChatGPT, MCP and a writable shell profile")
		}
	}
	if err := a.BindTranscript(p); err != nil {
		return zero, err
	}
	cli := "codex"
	nativePath, err := homeExecutable(l.Home)
	if err != nil {
		return zero, err
	}
	if socket != "" && nativePath == "" {
		nativePath, err = sandboxBinary()
		if err != nil {
			return zero, err
		}
	}
	if nativePath != "" {
		cli = backend.ShellQuote(nativePath)
	}
	provider := `model_provider = "pao"`
	// The native --sandbox preset would override our narrower permission profile.
	launch := cli + strings.TrimSuffix(strings.TrimPrefix(p.Startup.Command, "codex"), editOption+shellOption)
	launch = strings.TrimSuffix(launch, readShellOption)
	if socket != "" {
		// app-server accepts model and approval policy as configuration,
		// while the foreground TUI has dedicated command-line flags.
		launch = cli + chatLogin
		args := strings.TrimSuffix(strings.TrimPrefix(p.Startup.Command, "codex"+chatLogin), editOption+shellOption)
		if fields := strings.Fields(args); len(fields) == 2 {
			launch += " -c " + backend.ShellQuote(fmt.Sprintf("model=%q", fields[1]))
		}
	}
	prepare := `: "${OPENAI_API_KEY:?missing provider key}"`
	if subscription(p) {
		home := filepath.Join(p.Transcript.Path, "live")
		if err := os.MkdirAll(home, 0700); err != nil {
			return zero, err
		}
		if err := os.Remove(filepath.Join(home, loginFailed)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return zero, err
		}
		if err := checkProfileLogin(p, true); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return zero, err
			}
			return zero, loginError(p)
		}
		// Codex owns the login and rotating refresh token. Keep the provider
		// selection on the command line above any project settings.
		provider = `model_provider = "openai"
forced_login_method = "chatgpt"
cli_auth_credentials_store = "file"`
		native := " -c model_provider=openai -c cli_auth_credentials_store=file" + workspaceOption(p)
		if p.WorkspaceID != "" {
			provider += fmt.Sprintf("\nforced_chatgpt_workspace_id = %q", p.WorkspaceID)
		}
		launch += native
		if p.LoginOwner != "" {
			// Each interactive CLI must use its own PAO hook, environment and MCP settings.
			launch += " --no-daemon"
		}
		prepare = "unset OPENAI_API_KEY CODEX_API_KEY OPENAI_BASE_URL CODEX_ACCESS_TOKEN && { " + cli + chatLogin + native + ` login status >/dev/null 2>&1 || {
  status=$?
  mkdir "$CODEX_HOME/` + loginFailed + `"
  exit "$status"
}
}`
	} else {
		endpoint := a.endpoint
		if endpoint == "" {
			endpoint = "https://api.openai.com/v1"
		}
		provider += fmt.Sprintf(`
[model_providers.pao]
name = "pao"
base_url = %q
env_key = "OPENAI_API_KEY"
wire_api = "responses"`, endpoint)
	}
	// Only the operator's own workdir can be trusted here (ADR-0033).
	sandbox, approval := `sandbox_mode = "read-only"`, "on-request"
	mcpApproval := ""
	if edits(p) || shellEnabled(p) {
		// Codex cannot prompt in never mode. Delegate only the node's MCP
		// server to pao. It filters discovery and rechecks access and the
		// gate at call time, including after a tag change (ADR-0024).
		mcpApproval = `,default_tools_approval_mode=\"approve\"`
		approval = "never"
		if socket == "" {
			launch += " --ask-for-approval never"
		} else {
			launch += " -c approval_policy=never"
		}
		launch += " -c features.hooks=true"
		if shellEnabled(p) {
			profile, access := "pao-read", "read"
			if edits(p) {
				profile, access = "pao", "write"
			}
			sandbox = fmt.Sprintf("default_permissions = %q", profile)
			binary := nativePath
			if binary == "" {
				binary, err = sandboxBinary()
			}
			if err != nil {
				return zero, err
			}
			provider += fmt.Sprintf(`
[permissions.%[1]s.filesystem]
":minimal" = "read"
%[2]q = "read"
%[3]q = %[4]q
[permissions.%[1]s.network]
enabled = false`, profile, binary, p.Workdir, access)
			launch += " -c default_permissions=" + profile + " -c features.shell_tool=true -c features.unified_exec_tty=false" +
				" -c features.shell_snapshot=false -c features.shell_snapshot_v2=false" +
				" -c allow_login_shell=false -c shell_environment_policy.inherit=core"
		} else {
			sandbox = `sandbox_mode = "workspace-write"`
			if !strings.Contains(overrides, "features.shell_tool=false") {
				launch += " -c features.shell_tool=false"
			}
			launch += " -c 'sandbox_workspace_write.writable_roots=[]' -c sandbox_workspace_write.exclude_slash_tmp=true" +
				" -c sandbox_workspace_write.exclude_tmpdir_env_var=true"
		}
	}
	scope := ""
	memory := "memories = false"
	if enabled {
		scope = memoryScope(p, l)
		state := filepath.Join(p.Transcript.Path, "live", "memory-state")
		sandbox += fmt.Sprintf("\nsqlite_home = %q", state)
		memory = `memories = true
[memories]
version = "v1"
dual_write = false
generate_memories = true
use_memories = true
dedicated_tools = false`
		if l.Memory != "" {
			prepare = "mkdir -p -- " + backend.ShellQuote(l.Memory) + " && " + prepare
		}
	}
	config := fmt.Sprintf(`check_for_update_on_startup = false
%s
approval_policy = %q
web_search = "disabled"
%s
[features]
shell_tool = %t
%s
[projects.%q]
trust_level = "trusted"
`, sandbox, approval, provider, shellEnabled(p), memory, p.Workdir)
	if overrides != "" {
		config = toolMarker + overrides + "\n" + config
		launch += overrides
	}
	hooks, err := gateDefinition(p, l)
	if err != nil {
		return zero, err
	}
	if err := os.MkdirAll(filepath.Join(p.Transcript.Path, "live"), 0700); err != nil {
		return zero, err
	}
	if err := prepareMemory(p.Transcript.Path, scope, l); err != nil {
		return zero, err
	}
	home, err := refreshHome(p.Transcript.Path, []byte(config), hooks)
	if err != nil {
		return zero, err
	}
	// Keep the gate and credential checks identical with either source of
	// MCP settings. The bearer itself is supplied only at execution time.
	preflight := fmt.Sprintf(`%s && : "${%s:?missing agent token}" "${%s:?missing MCP URL}"`, prepare, backend.EnvAgentToken, backend.EnvMCPURL)
	base := preflight + " &&\nexec " + launch + " --strict-config --no-alt-screen"
	cmd := base + fmt.Sprintf(` -c "mcp_servers.%s={url=\"$%s\",bearer_token_env_var=\"%s\",required=true%s}"`, l.MCPServer, backend.EnvMCPURL, backend.EnvAgentToken, mcpApproval)
	start := backend.Start{Command: cmd, Env: []string{"CODEX_HOME=" + home}}
	if p.AssignedHome && l.MCPURL != "" {
		local := fmt.Sprintf(`[mcp_servers.%s]
url = %q
bearer_token_env_var = %q
required = true
`, l.MCPServer, l.MCPURL, backend.EnvAgentToken)
		if mcpApproval != "" {
			local += "default_tools_approval_mode = \"approve\"\n"
		}
		// Codex also discovers project skills outside its config directory.
		start.Project = &backend.ProjectSettings{
			Dir: ".codex", Files: map[string][]byte{"config.toml": []byte(local)},
			RecipeMasks: []string{".agents"}, Command: base,
		}
	}
	if socket != "" {
		// The managed server requires the mounted project settings.
		start.Command = "exit 1"
		start.Project.Command = workerPane(preflight, cli, launch, socket, lease)
	}
	return start, nil
}

// The server and interactive client share one confined process tree.
// Bound the wait even if a failed server stays alive without listening.
func workerPane(preflight, cli, launch, socket, lease string) string {
	uri := backend.ShellQuote(socket)
	server := fmt.Sprintf(`%s &&
test -r /etc/codex/requirements.toml && test ! -w /etc/codex/requirements.toml &&
test ! -w /etc && test ! -e %[2]s && test ! -L %[2]s || exit 1
exec %[3]s app-server --strict-config --listen unix://%[2]s`, preflight, uri, launch)
	return fmt.Sprintf(`unset OPENAI_API_KEY CODEX_API_KEY OPENAI_BASE_URL CODEX_ACCESS_TOKEN
flock -n -F %[1]s sh -c %[3]s >/dev/null &
server=$!
remaining=160
while ! test -S %[2]s; do
  kill -0 "$server" && test "$remaining" -gt 0 || exit 1
  remaining=$((remaining - 1))
  sleep 0.05
done
exec %[4]s --no-alt-screen --remote unix://%[2]s`, backend.ShellQuote(lease), uri, backend.ShellQuote(server), cli)
}

// BindTranscript reserves the workdir before attaching a follower.
func (a Adapter) BindTranscript(p core.Profile) error {
	if err := a.checkSession(p); err != nil {
		return err
	}
	dir, agent := p.Transcript.Path, ownerID(p)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// TranscriptDir is derived from the workdir. Two agents sharing it must
	// never replace one another's active pointer.
	owner := filepath.Join(dir, "owner")
	f, err := os.OpenFile(owner, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	switch {
	case err == nil:
		_, writeErr := f.WriteString(agent)
		if err := errors.Join(writeErr, f.Close()); err != nil {
			return err
		}
	case errors.Is(err, os.ErrExist):
		return checkOwner(p)
	default:
		return err
	}
	return nil
}

// LoginIssue uses file metadata and the last startup check. Only the CLI
// can refresh the session or decide whether its credentials still work.
func (a Adapter) LoginIssue(p core.Profile) string {
	if !subscription(p) || a.CheckProfile(p) != nil {
		return ""
	}
	home := filepath.Join(p.Transcript.Path, "live")
	if _, err := os.Lstat(home); errors.Is(err, os.ErrNotExist) {
		return "Prepare ChatGPT login with pao agent start " + p.Name
	}
	if err := checkProfileLogin(p, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return loginError(p).Error()
		}
		return err.Error()
	}
	if failedLogin(home) {
		return loginError(p).Error()
	}
	return ""
}

func failedLogin(home string) bool {
	fi, err := os.Lstat(filepath.Join(home, loginFailed))
	return err == nil && fi.IsDir()
}

// Linux re-execs the native Codex binary inside the sandbox. The npm
// launcher is a JS wrapper, with the executable in a platform package.
func sandboxBinary() (string, error) {
	path, err := exec.LookPath("codex")
	if err != nil {
		return "", err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if filepath.Base(path) == "codex.js" {
		binary, err := npmBinary(path)
		if err != nil {
			return "", err
		}
		return filepath.EvalSymlinks(binary)
	}
	return path, nil
}

func inHome(home, path string) bool {
	if home == "" {
		return false
	}
	if strings.HasPrefix(path, filepath.Clean(home)+"/") {
		return true
	}
	real, err := filepath.EvalSymlinks(home)
	return err == nil && strings.HasPrefix(path, real+"/")
}

// Confinement restores the npm symlink as a regular file. The launcher
// loses both its JS module context and access to the platform package.
// Use the same native executable for login, the TUI and shell re-entry.
func homeExecutable(home string) (string, error) {
	if runtime.GOOS != "linux" || home == "" {
		return "", nil
	}
	path, err := exec.LookPath("codex")
	if err != nil {
		return "", nil
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil || !strings.HasSuffix(real, "/@openai/codex/bin/codex.js") ||
		(!inHome(home, path) && !inHome(home, real)) {
		return "", nil
	}
	binary, err := npmBinary(real)
	if err != nil {
		return "", err
	}
	// Only bind a regular file at the expected location. Shell-only
	// permission checks outside home can still follow package links.
	canonical, err := filepath.EvalSymlinks(binary)
	info, statErr := os.Stat(binary)
	if err != nil || canonical != binary || statErr != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return "", errors.New("expected a regular native Codex executable without symlinks")
	}
	// A different optional package must never become our entry point.
	target := map[string]string{
		"amd64": "/codex-linux-x64/vendor/x86_64-unknown-linux-musl/bin/codex",
		"arm64": "/codex-linux-arm64/vendor/aarch64-unknown-linux-musl/bin/codex",
	}[runtime.GOARCH]
	if target == "" || !strings.HasSuffix(binary, target) {
		return "", errors.New("unexpected Codex npm platform executable; install the native Linux CLI")
	}
	return binary, nil
}

func npmBinary(launcher string) (string, error) {
	pkg := filepath.Dir(filepath.Dir(launcher))
	for _, root := range []string{filepath.Join(pkg, "node_modules", "@openai"), filepath.Dir(pkg)} {
		matches, err := fs.Glob(os.DirFS(root), "codex-linux-*/vendor/*/bin/codex")
		if err != nil || len(matches) > 1 {
			break
		}
		if len(matches) == 1 {
			return filepath.Join(root, matches[0]), nil
		}
	}
	return "", errors.New("cannot locate a unique native Codex executable in the npm installation")
}
