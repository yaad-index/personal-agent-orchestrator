package codex

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var fixtureWorkerConfig = workerConfig{binary: "/opt/codex", server: "pao", url: "http://127.0.0.1:7433/mcp"}

const fixtureConfigResponse = `{"config":{
	"model_provider":"openai","forced_login_method":"chatgpt","cli_auth_credentials_store":"file",
	"approval_policy":"never","default_permissions":"pao","allow_login_shell":false,
	"shell_environment_policy":{"inherit":"core"},"web_search":"disabled","model_providers":{},
	"features":{"hooks":true,"shell_tool":true,"shell_snapshot":false,"shell_snapshot_v2":false,"memories":false,"unified_exec_tty":false},
	"permissions":{"pao":{"filesystem":{":minimal":"read","/opt/codex":"read","/work":"write","glob_scan_max_depth":null},"network":{"enabled":false}}},
	"plugins":{},"mcp_servers":{"pao":{"url":"http://127.0.0.1:7433/mcp",
	"bearer_token_env_var":"PAO_AGENT_TOKEN","environment_id":"local","enabled":true,
	"required":true,"default_tools_approval_mode":"approve","http_headers":null}}}}`

func TestWorkerConfig(t *testing.T) {
	require.True(t, fixtureWorkerConfig.matches([]byte(fixtureConfigResponse), "/work"))
	require.False(t, (workerConfig{}).matches([]byte(fixtureConfigResponse), "/work"))
	for _, tc := range []struct{ name, from, to string }{
		{"other workdir", "/work", "/other"},
		{"extra root", `"/work":"write"`, `"/work":"write","/tmp":"write"`},
		{"network", `"enabled":false`, `"enabled":true`},
		{"socket", `"network":{`, `"network":{"dangerously_allow_all_unix_sockets":true,`},
		{"shell snapshot", `"shell_snapshot":false`, `"shell_snapshot":true`},
		{"shell environment", "core", "all"},
		{"shell override", `"inherit":"core"`, `"inherit":"core","set":{"EXTRA":"value"}`},
		{"custom provider", `"model_providers":{}`, `"model_providers":{"other":{}}`},
		{"web search", `"web_search":"disabled"`, `"web_search":"live"`},
		{"login shell", `"allow_login_shell":false`, `"allow_login_shell":true`},
		{"other profile", `"default_permissions":"pao"`, `"default_permissions":"other"`},
		{"provider", "openai", "other"},
		{"login", "chatgpt", "api"},
		{"store", "file", "keyring"},
		{"plugin", `"plugins":{}`, `"plugins":{"other":{}}`},
		{"extra server", `"mcp_servers":{`, `"mcp_servers":{"other":{},`},
		{"different endpoint", "7433", "7434"},
		{"different token", "PAO_AGENT_TOKEN", "OTHER_TOKEN"},
		{"remote", "local", "other"},
		{"disabled", `"enabled":true`, `"enabled":false`},
		{"optional", `"required":true`, `"required":false`},
		{"approval", "approve", "prompt"},
		{"headers", `"http_headers":null`, `"http_headers":{"Authorization":"other"}`},
		{"helper", `"http_headers":null`, `"http_headers_helper":"other"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := strings.Replace(fixtureConfigResponse, tc.from, tc.to, 1)
			require.NotEqual(t, fixtureConfigResponse, changed)
			require.False(t, fixtureWorkerConfig.matches([]byte(changed), "/work"))
		})
	}
}
