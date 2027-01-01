// Package codex runs the interactive Codex CLI under pao's terminal driver.
package codex

import (
	"crypto/sha256"
	"encoding/json"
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
	_ backend.InputGlypher    = Adapter{}
)

// InputGlyphs implements backend.InputGlypher: Codex starts its idle input
// line at ›.
func (Adapter) InputGlyphs() []string { return []string{"›"} }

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

func (Adapter) TranscriptDir(home string, p core.Profile) string {
	dir := transcriptDir(home, p.Workdir)
	return filepath.Join(filepath.Dir(dir), "launch-"+filepath.Base(dir))
}

func transcriptDir(home, wd string) string {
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

// The sandbox modes a tag may set, least permissive first.
const (
	SandboxReadOnly       = "read-only"
	SandboxWorkspaceWrite = "workspace-write"
)

// SandboxModes implements backend.Sandboxer.
func (Adapter) SandboxModes() []string { return []string{SandboxReadOnly, SandboxWorkspaceWrite} }

// SandboxIn implements backend.Sandboxer.
func (Adapter) SandboxIn(command string) (mode, rest string) {
	switch {
	case strings.HasSuffix(command, readShellOption):
		return SandboxReadOnly, strings.TrimSuffix(command, readShellOption)
	case strings.HasSuffix(command, editOption+shellOption):
		return SandboxWorkspaceWrite, strings.TrimSuffix(command, editOption+shellOption)
	case strings.HasSuffix(command, editOption):
		return SandboxWorkspaceWrite, strings.TrimSuffix(command, editOption)
	}
	return "", command
}

// WithSandbox implements backend.Sandboxer: it replaces the sandbox options at
// the end of command with the ones of mode.
func (a Adapter) WithSandbox(command, mode string) (string, error) {
	_, base := a.SandboxIn(command)
	switch mode {
	case SandboxReadOnly:
		return base + readShellOption, nil
	case SandboxWorkspaceWrite:
		return base + editOption + shellOption, nil
	}
	return "", fmt.Errorf("codex has no sandbox mode %q (modes: %s, %s)", mode, SandboxReadOnly, SandboxWorkspaceWrite)
}

func shellEnabled(p core.Profile) bool {
	return strings.HasSuffix(p.Startup.Command, shellOption)
}

func edits(p core.Profile) bool {
	return strings.HasSuffix(strings.TrimSuffix(p.Startup.Command, shellOption), editOption)
}

var startup = regexp.MustCompile(`^codex(` + regexp.QuoteMeta(chatLogin) + `)?( (--model|-m) [a-zA-Z0-9][a-zA-Z0-9._-]*)?(` + regexp.QuoteMeta(memoryOption) + `)?(` +
	regexp.QuoteMeta(editOption) + `(` + regexp.QuoteMeta(shellOption) + `)?|` + regexp.QuoteMeta(readShellOption) + `)?$`)
var envKey = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]*$`)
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
	var zero backend.Start
	if l.MCPURL == "" {
		return zero, errors.New("profile requires a confined MCP project")
	}
	if !startup.MatchString(p.Startup.Command) {
		return zero, errors.New("expected " + startupUsage)
	}
	if l.Login {
		return zero, errors.New("codex does not support account login injection")
	}
	suffix := ""
	if p.ResumeID != "" {
		id, err := a.ResumeSession(p, l)
		if err != nil {
			return zero, err
		}
		if id != p.ResumeID {
			return zero, errors.New("recorded session changed")
		}
		suffix = " resume " + id
	}
	enabled := memoryEnabled(p, l)
	// Render the option in the managed config for both login methods.
	p.Startup.Command = strings.Replace(p.Startup.Command, memoryOption, "", 1)
	if err := checkMemoryTarget(p, l); err != nil {
		return zero, err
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
		(p.TempDir != "" && (!filepath.IsAbs(p.TempDir) || strings.ContainsAny(p.TempDir, "\n\r\x00"))) ||
		p.Transcript.Format != Name || p.Transcript.Path != a.TranscriptDir(l.Home, p) {
		return zero, errors.New("codex requires an absolute home and workdir and its own transcript directory")
	}
	if err := a.BindTranscript(p); err != nil {
		return zero, err
	}
	cli := "codex"
	nativePath, err := homeExecutable(l.Home)
	if err != nil {
		return zero, err
	}
	if nativePath != "" {
		cli = backend.ShellQuote(nativePath)
	}
	provider := `model_provider = "pao"`
	// The native --sandbox preset would override our narrower permission profile.
	launch := cli + strings.TrimSuffix(strings.TrimPrefix(p.Startup.Command, "codex"), editOption+shellOption)
	launch = strings.TrimSuffix(launch, readShellOption)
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
	// Every agent requires the managed settings and policy mounts before the
	// terminal starts.
	sandbox, approval := `sandbox_mode = "read-only"`, "on-request"
	mcpApproval := ""
	if edits(p) || shellEnabled(p) {
		// Codex cannot prompt in never mode. Delegate only the node's MCP
		// server to pao. It filters discovery and rechecks access and the
		// gate at call time, including after a tag change (ADR-0024).
		mcpApproval = `,default_tools_approval_mode=\"approve\"`
		approval = "never"
		launch += " --ask-for-approval never"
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
%[3]q = %[4]q`, profile, binary, p.Workdir, access)
			// TMPDIR reaches the shell either way (core and the proxy list
			// both carry it), so a shell that may write gets the agent's
			// temp folder too (#1153). A read-only shell stays read-only.
			if edits(p) && p.TempDir != "" {
				provider += fmt.Sprintf("\n%q = \"write\"", p.TempDir)
			}
			network := len(l.ProxyEnv) > 0
			if network {
				for _, file := range l.ProxyFiles {
					provider += fmt.Sprintf("\n%q = \"read\"", file)
				}
				policy, err := shellEnvironment(l.ProxyEnv)
				if err != nil {
					return zero, err
				}
				launch += policy
			} else {
				launch += " -c shell_environment_policy.inherit=core"
			}
			provider += fmt.Sprintf("\n[permissions.%s.network]\nenabled = %t", profile, network)
			// Only the outer network namespace limits listeners to loopback.
			if network && l.Loopback {
				provider += "\nallow_local_binding = true"
			}
			launch += " -c default_permissions=" + profile + " -c features.shell_tool=true -c features.unified_exec_tty=false" +
				" -c features.shell_snapshot=false -c features.shell_snapshot_v2=false" +
				" -c allow_login_shell=false"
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
code_mode_host = true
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
	// A fresh launch archives or excludes earlier rollouts. Resume keeps
	// the active file and the existing exclusion index intact.
	if p.ResumeID == "" {
		if err := prepareMemory(p.Transcript.Path, scope, l); err != nil {
			return zero, err
		}
	}
	home, err := refreshHome(p.Transcript.Path, []byte(config), hooks)
	if err != nil {
		return zero, err
	}
	// Keep the gate and credential checks identical with either source of
	// MCP settings. The bearer itself is supplied only at execution time.
	preflight := fmt.Sprintf(`%s && : "${%s:?missing agent token}" "${%s:?missing MCP URL}"`, prepare, backend.EnvAgentToken, backend.EnvMCPURL)
	base := preflight + " &&\nexec " + launch + " --no-daemon --strict-config --no-alt-screen"
	cmd := base + fmt.Sprintf(` -c "mcp_servers.%s={url=\"$%s\",bearer_token_env_var=\"%s\",required=true%s}"`, l.MCPServer, backend.EnvMCPURL, backend.EnvAgentToken, mcpApproval)
	start := backend.Start{Command: cmd + suffix, Env: []string{"CODEX_HOME=" + home}}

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
		ProvisionedMasks: []string{".agents"}, Command: base + suffix,
	}
	start.Project.Policy, err = managedPolicy(p, l)
	if err != nil {
		return zero, err
	}
	return start, nil
}

// BindTranscript reserves the workdir before attaching a follower.
func (a Adapter) BindTranscript(p core.Profile) error {
	if err := a.checkSession(p); err != nil {
		return err
	}
	// The policy grants write on the temp folder, which a restart that
	// kept the workdir may have lost (#1153).
	if writesTemp(p) {
		if err := os.MkdirAll(p.TempDir, 0o700); err != nil {
			return fmt.Errorf("agent temp folder: %w", err)
		}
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
	if err == nil && filepath.Base(real) == "codex" && inHome(home, real) {
		return withCodeHost(real)
	}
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
	return withCodeHost(binary)
}

// Use only the companion shipped beside this CLI. A PATH lookup could
// select a different release, and a symlink could expose another home file.
func codeHost(binary string) string {
	return filepath.Join(filepath.Dir(binary), "codex-code-mode-host")
}

func withCodeHost(binary string) (string, error) {
	fi, err := os.Lstat(codeHost(binary))
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0111 == 0 {
		return "", fmt.Errorf("install the complete Codex package: expected an executable codex-code-mode-host beside %s", binary)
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

// Codex drops token-like names by default. Allow only the core shell
// variables and the proxy's exact names, never patterns or PAO controls.
func shellEnvironment(proxy []string) (string, error) {
	keys := []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "TERM", "TMPDIR"}
	for _, key := range proxy {
		if !envKey.MatchString(key) || strings.HasPrefix(strings.ToUpper(key), "PAO_") {
			return "", fmt.Errorf("invalid shell proxy variable %q", key)
		}
		keys = append(keys, key)
	}
	names, err := json.Marshal(keys)
	if err != nil {
		return "", err
	}
	return " -c shell_environment_policy.inherit=all -c shell_environment_policy.ignore_default_excludes=true -c " + backend.ShellQuote("shell_environment_policy.include_only="+string(names)), nil
}
