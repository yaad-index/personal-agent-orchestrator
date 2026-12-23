package codex

import (
	"encoding/json"
	"path/filepath"
	"reflect"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
)

// workerConfig describes a managed writable subscription worker with only the
// launcher-provided MCP server. Ordinary configured sessions may also
// have operator-provided servers and do not use this check.
type workerConfig struct {
	server, url, binary string
}

func (want workerConfig) matches(raw json.RawMessage, work string) bool {
	if !serverName.MatchString(want.server) || want.url == "" || !filepath.IsAbs(want.binary) || !filepath.IsAbs(work) || work == want.binary {
		return false
	}
	var response struct {
		Config struct {
			Provider    string                    `json:"model_provider"`
			Login       string                    `json:"forced_login_method"`
			Store       string                    `json:"cli_auth_credentials_store"`
			MCP         map[string]map[string]any `json:"mcp_servers"`
			Plugins     map[string]json.RawMessage
			Approval    string `json:"approval_policy"`
			Default     string `json:"default_permissions"`
			Permissions map[string]map[string]any
			LoginShell  *bool                      `json:"allow_login_shell"`
			Shell       map[string]any             `json:"shell_environment_policy"`
			Providers   map[string]json.RawMessage `json:"model_providers"`
			Search      string                     `json:"web_search"`
			Features    map[string]any
		}
	}
	if json.Unmarshal(raw, &response) != nil {
		return false
	}
	c := response.Config
	if c.Provider != "openai" || c.Login != "chatgpt" || c.Store != "file" || c.Plugins == nil || len(c.Plugins) != 0 || len(c.MCP) != 1 {
		return false
	}
	dropUnset(c.Shell)
	if len(c.Providers) != 0 || c.Search != "disabled" || !reflect.DeepEqual(c.Shell, map[string]any{"inherit": "core"}) {
		return false
	}
	if c.Approval != "never" || c.Default != "pao" || len(c.Permissions) != 1 || c.LoginShell == nil || *c.LoginShell {
		return false
	}
	if c.Features["hooks"] != true || c.Features["shell_tool"] != true || c.Features["shell_snapshot"] != false ||
		c.Features["shell_snapshot_v2"] != false || c.Features["unified_exec_tty"] != false || c.Features["memories"] != false {
		return false
	}
	profile := c.Permissions["pao"]
	dropUnset(profile)
	if !reflect.DeepEqual(profile, map[string]any{
		"filesystem": map[string]any{":minimal": "read", want.binary: "read", work: "write"},
		"network":    map[string]any{"enabled": false},
	}) {
		return false
	}
	// The pinned CLI emits null for absent options. Reject any additional
	// effective setting, including header helpers and per-tool overrides.
	server := c.MCP[want.server]
	dropUnset(server)
	return reflect.DeepEqual(server, map[string]any{
		"url": want.url, "bearer_token_env_var": backend.EnvAgentToken,
		"environment_id": "local", "enabled": true, "required": true,
		"default_tools_approval_mode": "approve",
	})
}

// config/read represents unset fields as null throughout permission tables.
func dropUnset(table map[string]any) {
	for key, value := range table {
		if value == nil {
			delete(table, key)
		} else if sub, ok := value.(map[string]any); ok {
			dropUnset(sub)
		}
	}
}
