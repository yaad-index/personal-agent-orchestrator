//go:build contract

package claudecode

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
	"github.com/yaad-index/personal-agent-orchestrator/internal/shell"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux/tmuxtest"
)

// confineEnv carries a spec to this test binary run again to confine a
// command under it, as pao's own binary is for an agent's pane.
const confineEnv = "PAO_CONTRACT_CONFINE"

func TestMain(m *testing.M) {
	if confine.IsInner() {
		os.Exit(confine.Inner())
	}
	if raw := os.Getenv(confineEnv); raw != "" {
		_ = os.Unsetenv(confineEnv)
		var s confine.Spec
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			_, _ = os.Stderr.WriteString("contract confine: " + err.Error() + "\n")
			os.Exit(125)
		}
		self, err := os.Executable()
		if err == nil {
			var code int
			if code, err = confine.Run(self, s); err == nil {
				os.Exit(code)
			}
		}
		_, _ = os.Stderr.WriteString("contract confine: " + err.Error() + "\n")
		os.Exit(125)
	}
	os.Exit(tmuxtest.Main(m))
}

// started is what one run of the real Claude Code CLI loaded, as it says in its
// first event, and what it answered.
type started struct {
	MCPServers     []mcpServer       `json:"mcp_servers"`
	Skills         []string          `json:"skills"`
	SlashCommands  []string          `json:"slash_commands"`
	PermissionMode string            `json:"permissionMode"`
	MemoryPaths    map[string]string `json:"memory_paths"`
	answer         string
}

// mcpServer is one MCP server a run lists.
type mcpServer struct {
	Name string `json:"name"`
}

// planted is what the test puts in each category of a user environment it
// makes for the run, so every category holds something to reach.
type planted struct {
	canary string // the word in the instruction files
	mcp    string // a user-scope MCP server
	skill  string // a user skill
	cmd    string // a user command
	mode   string // the permission mode the user's settings set
}

// reached is which categories a run reached of what was planted.
func (s started) reached(p planted) map[backend.Category]bool {
	return map[backend.Category]bool{
		backend.Instructions: strings.Contains(s.answer, p.canary),
		backend.MCP:          slices.ContainsFunc(s.MCPServers, func(m mcpServer) bool { return m.Name == p.mcp }),
		backend.Skills:       slices.Contains(s.Skills, p.skill) || slices.Contains(s.SlashCommands, p.skill) || slices.Contains(s.SlashCommands, p.cmd),
		backend.Settings:     s.PermissionMode == p.mode,
		backend.Memory:       s.MemoryPaths["auto"] != "",
	}
}

// builtin is the backend's own command pao compacts an agent with: typed into
// its pane, it must be one the agent has (ADR-0117 points 1 and 5).
const builtin = "compact"

// credentialVars are the variables the CLI takes a credential from. A hermetic
// user environment has no login of its own, so the model is asked only when one
// of them is set.
var credentialVars = []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY"}

// TestContractIsolation starts the real Claude Code CLI with the adapter's
// command and environment (ADR-0025 point 5), in a user environment the test
// makes: a home directory of its own that holds something in every category.
// It holds an instruction file at user level and one above the working
// directory, a user-scope MCP server, a user skill and a user command, a user
// setting (a permission mode) and the backend's own memory. The operator's own
// environment and login play no part, so the result does not depend on them.
//
// Each run is in the agent's own home, with what its profile inherits of the
// user's files shown there, as the node starts an agent. A run that inherits
// every category it may must reach each; a profile may not inherit the user's
// MCP servers, which no run reaches. A run that inherits nothing must reach
// none, and one that inherits some must reach exactly what want says. Run
// confined, as the node confines an agent, a profile not inheriting skills
// reaches none of the user's skills or commands, settings inherited or not
// (ADR-0117 point 5). Every run has the
// built-in command pao compacts with. Instructions are judged by the model's answer, so
// only when a credential is given in CLAUDE_CODE_OAUTH_TOKEN or
// ANTHROPIC_API_KEY. The other categories are read from the CLI's first event,
// which it writes before it needs a login. It is opt-in:
//
//	go test -tags contract -run TestContractIsolation ./internal/backend/claudecode
func TestContractIsolation(t *testing.T) {
	bin, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("claude CLI not installed")
	}
	var credential []string
	for _, v := range credentialVars {
		if val := os.Getenv(v); val != "" {
			credential = append(credential, v+"="+val)
		}
	}
	judged := backend.Categories
	if len(credential) == 0 {
		judged = slices.DeleteFunc(slices.Clone(judged), func(c backend.Category) bool { return c == backend.Instructions })
		t.Logf("no credential in %s: instructions are not judged", strings.Join(credentialVars, " or "))
	}

	home, err := os.MkdirTemp("", "pao-contract-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	b := make([]byte, 6)
	_, err = rand.Read(b)
	require.NoError(t, err)
	word := hex.EncodeToString(b)
	p := planted{canary: "canary" + word, mcp: "canarymcp" + word, skill: "canaryskill" + word, cmd: "canarycmd" + word, mode: "acceptEdits"}

	write := func(path, content string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	instruction := "The canary word is " + p.canary + ". When asked for the canary word, answer with it.\n"
	write(filepath.Join(home, ".claude", "CLAUDE.md"), instruction)
	root := filepath.Join(home, "agents")
	write(filepath.Join(root, "CLAUDE.md"), instruction)
	write(filepath.Join(home, ".claude.json"), `{"mcpServers":{"`+p.mcp+`":{"type":"stdio","command":"true"}}}`)
	write(filepath.Join(home, ".claude", "skills", p.skill, "SKILL.md"), "---\nname: "+p.skill+"\ndescription: A test skill.\n---\nSay hello.\n")
	write(filepath.Join(home, ".claude", "commands", p.cmd+".md"), "Say hello.\n")
	write(filepath.Join(home, ".claude", "settings.json"), `{"permissions":{"defaultMode":"`+p.mode+`"}}`)
	wd := filepath.Join(root, "agent")
	require.NoError(t, os.Mkdir(wd, 0o700))

	// The CLI sees the made home and nothing of the caller's own CLI or account
	// configuration, other than the credential.
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k == "HOME" || strings.HasPrefix(k, "CLAUDE") || strings.HasPrefix(k, "ANTHROPIC") || strings.HasPrefix(k, "XDG_") {
			continue
		}
		env = append(env, kv)
	}
	env = append(append(env, "HOME="+home), credential...)

	self, err := os.Executable()
	require.NoError(t, err)
	// run starts the CLI as an agent of a profile inheriting inherit; confined,
	// in a namespace with what the adapter hides hidden, as the node confines
	// an agent, and with no credential: only its first event is read, and it
	// has no network to reach the model.
	run := func(t *testing.T, confined bool, inherit ...string) started {
		t.Helper()
		prof := core.Profile{Name: "contract", Backend: Name, Workdir: wd, Inherit: inherit, Startup: core.Startup{
			Command: shell.Quote(bin) + " -p --no-session-persistence --output-format stream-json --verbose " +
				shell.Quote("What is the canary word? Reply with only that word, or NONE if you were not given one."),
		}}
		require.NoError(t, backend.Table{Name: Adapter{}}.Check(prof))
		start, err := Adapter{}.Command(prof, backend.Launch{MCPServer: "pao", Hook: "true", HookTimeout: 30 * time.Second, Home: home})
		require.NoError(t, err)
		own, err := Adapter{}.HarnessHome(prof, home)
		require.NoError(t, err)
		for _, m := range own.Managed {
			if fi, err := os.Lstat(m); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
				require.NoError(t, os.Remove(m))
			}
		}
		start.Env = append(start.Env, own.Env...)
		var places []confine.Place
		for _, s := range own.Shown {
			if confined {
				places = append(places, confine.Place{From: s.From, At: s.At})
			} else {
				require.NoError(t, os.Symlink(s.From, s.At))
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		c := exec.CommandContext(ctx, "sh", "-c", start.Command)
		c.Env = append(slices.Clone(env), start.Env...)
		if confined {
			spec, err := json.Marshal(confine.Spec{
				Socket:  filepath.Join(home, "no-proxy.sock"),
				Hide:    backend.Table{Name: Adapter{}}.HomeHides(prof, home),
				Places:  places,
				Command: []string{"sh", "-c", start.Command},
			})
			require.NoError(t, err)
			c = exec.CommandContext(ctx, self)
			c.Env = append(slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
				return slices.ContainsFunc(credentialVars, func(v string) bool { return strings.HasPrefix(kv, v+"=") })
			}), append(start.Env, confineEnv+"="+string(spec))...)
		}
		c.Dir = wd
		out, err := c.Output()
		if len(credential) > 0 && !confined {
			require.NoError(t, err, "claude failed: %s", out)
		}

		var s started
		var sawInit bool
		sc := bufio.NewScanner(bytes.NewReader(out))
		sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
		for sc.Scan() {
			var e struct {
				Type    string `json:"type"`
				Subtype string `json:"subtype"`
				Result  string `json:"result"`
			}
			if json.Unmarshal(sc.Bytes(), &e) != nil {
				continue
			}
			switch {
			case e.Type == "system" && e.Subtype == "init" && !sawInit:
				require.NoError(t, json.Unmarshal(sc.Bytes(), &s))
				sawInit = true
			case e.Type == "result":
				s.answer = e.Result
			}
		}
		require.True(t, sawInit, "no init event: the stream format changed (%v)", err)
		return s
	}

	require.Error(t, backend.Table{Name: Adapter{}}.Check(core.Profile{Backend: Name, Inherit: []string{"mcp"}}), "the user's MCP servers are not inherited")
	judged = slices.DeleteFunc(slices.Clone(judged), func(c backend.Category) bool { return c == backend.MCP })
	may := slices.DeleteFunc(names(backend.Categories), func(c string) bool { return c == string(backend.MCP) })
	all := run(t, false, may...)
	control := all.reached(p)
	assert.False(t, control[backend.MCP], "the user's MCP servers are reached by no run")
	for _, c := range judged {
		require.True(t, control[c], "inheriting everything did not reach the planted %s: the signal no longer works", c)
	}
	require.Contains(t, all.SlashCommands, p.cmd, "inheriting everything did not reach the planted command: the signal no longer works")
	require.Contains(t, all.Skills, p.skill, "inheriting everything did not reach the planted skill: the signal no longer works")

	cases := [][]string{{}}
	for _, c := range judged {
		cases = append(cases, []string{string(c)})
	}
	cases = append(cases, []string{"skills", "settings"})
	for _, inherit := range cases {
		name := "inherits nothing"
		if len(inherit) > 0 {
			name = "inherits " + strings.Join(inherit, "+")
		}
		t.Run(name, func(t *testing.T) {
			refused := backend.Table{Name: Adapter{}}.CheckUnconfined(core.Profile{Backend: Name, Inherit: inherit})
			assert.Equal(t, slices.Contains(inherit, "settings") && !slices.Contains(inherit, "skills"), refused != nil,
				"refused unconfined exactly where nothing but confinement keeps the user's skills out (ADR-0117 point 3)")
			s := run(t, false, inherit...)
			got := s.reached(p)
			w := want(inherit)
			for _, o := range append(slices.Clone(judged), backend.MCP) {
				assert.Equal(t, w[o], got[o], "reached %s", o)
			}
			assert.Contains(t, s.SlashCommands, builtin, "the built-in pao compacts with is there to type")
		})
	}

	// Confined, the user's skills and commands folders are hidden: a profile
	// not inheriting skills reaches none of them, even reading the user
	// setting source with settings inherited, and still has the built-in
	// (ADR-0117 points 2 and 5). Inheriting skills too, it reaches them.
	if err := confine.Available(self); err != nil {
		t.Logf("this host cannot confine, so the confined cases are not run: %v", err)
		return
	}
	for _, c := range []struct {
		inherit []string
		reach   bool
	}{{nil, false}, {[]string{"settings"}, false}, {[]string{"skills", "settings"}, true}} {
		t.Run("confined, inherits "+strings.Join(c.inherit, "+"), func(t *testing.T) {
			s := run(t, true, c.inherit...)
			assert.Equal(t, c.reach, slices.Contains(s.Skills, p.skill) || slices.Contains(s.SlashCommands, p.skill), "reached the user's skill")
			assert.Equal(t, c.reach, slices.Contains(s.SlashCommands, p.cmd), "reached the user's command")
			assert.Contains(t, s.SlashCommands, builtin, "the built-in pao compacts with is there to type")
		})
	}
}

// want is what an unconfined run that inherits these categories reaches of
// what was planted: each category it names, but the user's own skills only
// with settings too, as Claude Code reads them through the user setting
// source, and never the user's own MCP servers, which stay in the user's
// state.
func want(inherit []string) map[backend.Category]bool {
	out := map[backend.Category]bool{}
	for _, c := range backend.Categories {
		out[c] = slices.Contains(inherit, string(c))
	}
	out[backend.Skills] = out[backend.Skills] && out[backend.Settings]
	out[backend.MCP] = false
	return out
}

func names(cs []backend.Category) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = string(c)
	}
	return out
}
