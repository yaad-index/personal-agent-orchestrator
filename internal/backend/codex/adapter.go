// Package codex runs the interactive Codex CLI under pao's terminal driver.
// Registration and operator profiles are separate from the adapter (#574).
package codex

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const Name = "codex"

// Adapter uses a Responses provider with an environment-supplied key.
// The test endpoint is private to the package. Profiles cannot redirect keys.
type Adapter struct{ endpoint string }

var (
	_ backend.Adapter         = Adapter{}
	_ backend.Transcripter    = Adapter{}
	_ backend.ContextReporter = Adapter{}
	_ backend.Hooker          = Adapter{}
	_ backend.Keeper          = Adapter{}
	_ backend.Egresser        = Adapter{}
)

func (Adapter) TranscriptReader() core.TranscriptReader { return Reader{} }
func (Adapter) TranscriptFormat() string                { return Name }
func (Adapter) ContextReader() core.ContextReader       { return Reader{} }
func (Adapter) KeptDirs() []string                      { return []string{".codex"} }
func (Adapter) PassHosts(core.Profile) []string         { return []string{"api.openai.com"} }

// A private CODEX_HOME keeps native memory separate. Do not promise isolation
// of project or ancestor settings, instructions, MCP servers or skills.
func (Adapter) Isolates() []backend.Category { return []backend.Category{backend.Memory} }

func (Adapter) TranscriptDir(home, wd string) string {
	return filepath.Join(home, ".pao.codex", fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.Clean(wd)))))
}

// Accept only an interactive launch. A prompt, resume selector or config
// override could change the transcript binding or the effective policy.
var startup = regexp.MustCompile(`^codex( (--model|-m) [a-zA-Z0-9][a-zA-Z0-9._-]*)?$`)
var serverName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func (Adapter) Owned(command string) []string {
	if !startup.MatchString(command) {
		return []string{"arguments other than codex [--model MODEL]"}
	}
	return nil
}

func (a Adapter) Command(p core.Profile, l backend.Launch) (backend.Start, error) {
	var zero backend.Start
	if !startup.MatchString(p.Startup.Command) {
		return zero, errors.New("expected codex [--model MODEL]")
	}
	if p.Provisioned || l.Login || l.Memory != "" || len(p.DisabledTools()) != 0 {
		return zero, errors.New("codex does not support provisioned settings isolation, account login injection, memory mounts or tool exclusions")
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
	endpoint := a.endpoint
	if endpoint == "" {
		endpoint = "https://api.openai.com/v1"
	}
	// Only the operator's own workdir can be trusted here (ADR-0033).
	config := fmt.Sprintf(`model_provider = "pao"
check_for_update_on_startup = false
sandbox_mode = "read-only"
approval_policy = "on-request"
web_search = "disabled"
[features]
shell_tool = false
memories = false
[model_providers.pao]
name = "pao"
base_url = %q
env_key = "OPENAI_API_KEY"
wire_api = "responses"
[projects.%q]
trust_level = "trusted"
`, endpoint, p.Workdir)
	hook := map[string]any{
		"type":    "command",
		"command": l.Hook + " || exit 2",
		"timeout": max(1, int(l.HookTimeout/time.Second)),
	}
	hooks, err := json.Marshal(map[string]any{
		"hooks": map[string]any{
			"PreToolUse": []any{map[string]any{"matcher": ".*", "hooks": []any{hook}}},
		},
	})
	if err != nil {
		return zero, err
	}
	home, err := prepare(p.Transcript.Path, p.Name, []byte(config), hooks)
	if err != nil {
		return zero, err
	}
	// The MCP URL is supplied by the node at execution time. Only variable
	// names go in config.toml. No provider or agent tokens go in argv.
	cmd := fmt.Sprintf(`: "${OPENAI_API_KEY:?missing provider key}" "${%s:?missing agent token}" "${%s:?missing MCP URL}" &&
exec %s --strict-config --no-alt-screen -c "mcp_servers.%s={url=\"$%s\",bearer_token_env_var=\"%s\",required=true}"`,
		backend.EnvAgentToken, backend.EnvMCPURL, p.Startup.Command, l.MCPServer, backend.EnvMCPURL, backend.EnvAgentToken)
	return backend.Start{Command: cmd, Env: []string{"CODEX_HOME=" + home}}, nil
}

// prepare publishes a fresh private home for each launch. Daemon adoption
// reopens the existing binding without running this function again.
func prepare(dir, agent string, config, hooks []byte) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	// TranscriptDir is derived from the workdir. Two agents sharing it must
	// never replace one another's active pointer.
	owner := filepath.Join(dir, "owner")
	f, err := os.OpenFile(owner, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	switch {
	case err == nil:
		_, writeErr := f.WriteString(agent)
		if err := errors.Join(writeErr, f.Close()); err != nil {
			return "", err
		}
	case errors.Is(err, os.ErrExist):
		data, err := os.ReadFile(owner)
		if err != nil {
			return "", err
		}
		if string(data) != agent {
			return "", errors.New("codex workspace belongs to a different agent")
		}
	default:
		return "", err
	}
	home, err := os.MkdirTemp(dir, "run-")
	if err != nil {
		return "", err
	}
	for name, data := range map[string][]byte{"config.toml": config, "hooks.json": hooks, "binding": []byte(filepath.Base(home))} {
		if err := os.WriteFile(filepath.Join(home, name), data, 0600); err != nil {
			return "", err
		}
	}
	if err := os.Rename(filepath.Join(home, "binding"), filepath.Join(dir, "current")); err != nil {
		return "", err
	}
	return home, nil
}
