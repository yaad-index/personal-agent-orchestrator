package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	writeRaw(t, path, body)
}

func writeRaw(t *testing.T, path, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

func setup(t *testing.T, profiles map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n")
	for name, body := range profiles {
		write(t, filepath.Join(dir, "profiles", name), body)
	}
	return filepath.Join(dir, "pao.yaml")
}

const startup = "startup:\n  command: run\n  ready_pattern: ready\n  ready_timeout: 30s\n" + transcript

const transcript = "transcript:\n  format: claude-code\n  path: /tmp/t\n"

// ccTemplate is a template every Claude Code agent can start from.
const ccTemplate = "backend: claude-code\n" + startup

// agentProfile is ccTemplate as an agent started from it runs: named.
const agentProfile = "name: a\n" + ccTemplate

func TestLoadReadsTheTemplatesAndNoAgent(t *testing.T) {
	path := setup(t, map[string]string{"a.yaml": ccTemplate, "b.yaml": ccTemplate + "levels:\n  reasoning: 1\n"})
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "n1", cfg.Orchestrator.Node)
	assert.Equal(t, filepath.Join(filepath.Dir(path), "profiles"), cfg.Orchestrator.ProfilesDir)
	assert.Zero(t, cfg.Orchestrator.AgentsDir.Kind, "no agents directory is resolved: none is read")

	templates := cfg.Profiles.byName
	assert.Len(t, templates, 2)
	assert.Equal(t, 30*time.Second, templates["a"].Startup.ReadyTimeout)
}

func TestAProfilesLevelsOverrideTheDefaults(t *testing.T) {
	p, err := ParseProfile([]byte(agentProfile+"levels:\n  reasoning: 1\n"), Orchestrator{})
	require.NoError(t, err)
	got := p.EffectiveLevels()
	assert.Equal(t, 1, got[core.KindReasoning], "the profile's level wins")
	assert.Equal(t, 1, got[core.KindMessage], "kinds the profile leaves out keep the default")
	assert.Equal(t, 4, got[core.KindOther])
}

// TestAProfileIsRefused gives each case exactly one defect and checks the
// error names it, so a case cannot pass by failing for some other reason.
func TestAProfileIsRefused(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"unknown key":     {"name: a\nbackend: claude-code\nnope: 1\n" + startup, "nope"},
		"bad name":        {"name: Bad Name\nbackend: claude-code\n" + startup, "name"},
		"missing backend": {"name: a\n" + startup, "backend is required"},
		"bad tag":         {"name: a\nbackend: claude-code\ntags: [\"X Y\"]\n" + startup, "tag"},
		"no startup command": {
			"name: a\nbackend: claude-code\nstartup:\n  ready_pattern: r\n  ready_timeout: 1s\n", "startup.command"},
		"invalid ready pattern": {
			"name: a\nbackend: claude-code\nstartup:\n  command: c\n  ready_pattern: \"(\"\n  ready_timeout: 1s\n", "startup.ready_pattern"},
		"no ready timeout": {
			"name: a\nbackend: claude-code\nstartup:\n  command: c\n  ready_pattern: r\n" + transcript, "startup.ready_timeout"},
		"no transcript format": {
			"name: a\nbackend: claude-code\nstartup:\n  command: c\n  ready_pattern: r\n  ready_timeout: 1s\ntranscript:\n  path: /t\n", "transcript.format"},
		"no transcript path": {
			"name: a\nbackend: claude-code\nstartup:\n  command: c\n  ready_pattern: r\n  ready_timeout: 1s\ntranscript:\n  format: f\n", "transcript.path"},
		"unknown level kind":     {agentProfile + "levels:\n  gossip: 1\n", "unknown kind"},
		"level below one":        {agentProfile + "levels:\n  message: 0\n", "at least 1"},
		"inherit not a category": {"name: a\nbackend: claude-code\ninherit: [plugins]\n" + startup, `"plugins" is not a category`},
		"an option the adapter owns": {
			"name: a\nbackend: claude-code\nstartup:\n  command: claude --strict-mcp-config\n  ready_pattern: r\n  ready_timeout: 1s\n" + transcript,
			"sets --strict-mcp-config, which the \"claude-code\" backend adapter sets itself"},
		"a backend that cannot isolate": {"name: a\nbackend: other\ninherit: [mcp]\n" + startup, "cannot shut out instructions, skills, settings, memory"},
		"a withdrawn log channel":       {agentProfile + "log_channel: logs\n", "log_channel"},
		"a withdrawn unconfined":        {agentProfile + "unconfined: true\n", "unconfined"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseProfile([]byte(tc.body), Orchestrator{})
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

// A template is held to its backend when the configuration is loaded, not
// when an agent first starts from it.
func TestATemplateIsRefusedAtLoad(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"unknown key":            {ccTemplate + "nope: 1\n", "nope"},
		"an agent's own setting": {"name: a\n" + ccTemplate, "ADR-0065"},
		"inherit not a category": {"backend: claude-code\ninherit: [plugins]\n" + startup, `"plugins" is not a category`},
		"an option the adapter owns": {
			"backend: claude-code\nstartup:\n  command: claude --strict-mcp-config\n  ready_pattern: r\n  ready_timeout: 1s\n" + transcript,
			"sets --strict-mcp-config, which the \"claude-code\" backend adapter sets itself"},
		"a withdrawn log channel": {ccTemplate + "log_channel: logs\n", "log_channel"},
		"a withdrawn unconfined":  {ccTemplate + "unconfined: true\n", "unconfined"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Load(setup(t, map[string]string{"a.yaml": tc.body}))
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestOrchestratorDefaultsAndResolution(t *testing.T) {
	path := setup(t, map[string]string{"a.yaml": ccTemplate})

	cfg, err := Load(path)
	require.NoError(t, err)
	o := cfg.Orchestrator
	assert.Equal(t, DefaultListen, o.Listen)
	assert.Equal(t, 12*time.Hour, o.UI.OperatorSessionTTL)
	assert.Equal(t, DefaultTmuxSocket, o.TmuxSocket)
	assert.Equal(t, DefaultMessageWindow, o.MessageWindow)
	assert.Equal(t, DefaultLevel, o.Level)
	assert.Equal(t, filepath.Join(filepath.Dir(path), "state"), o.StateDir, "a relative state_dir is resolved against the config")
	assert.Equal(t, "PAO_TOKEN", o.TokenEnv)
	assert.Equal(t, []string{"read"}, o.Gate.AutoAllow)
	assert.Equal(t, DefaultAskTimeout, o.Gate.AskTimeout)
}

func TestTheMetricsTokenFileIsResolvedAgainstTheConfig(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pao.yaml"), "node: n\nprofiles_dir: p\nstate_dir: s\ntoken_env: T\nmetrics:\n  token_file: secrets/metrics\n")
	cfg, err := Load(filepath.Join(dir, "pao.yaml"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "secrets/metrics"), cfg.Orchestrator.Metrics.TokenFile)

	write(t, filepath.Join(dir, "pao.yaml"), "node: n\nprofiles_dir: p\nstate_dir: s\ntoken_env: T\n")
	cfg, err = Load(filepath.Join(dir, "pao.yaml"))
	require.NoError(t, err)
	assert.Empty(t, cfg.Orchestrator.Metrics.TokenFile, "unset, there is no metrics token")
}

func TestGateSettings(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pao.yaml"), "node: n\nprofiles_dir: p\nstate_dir: s\ntoken_env: T\ngate:\n  auto_allow: [read, private]\n  ask_timeout: 90s\n")
	cfg, err := Load(filepath.Join(dir, "pao.yaml"))
	require.NoError(t, err)
	assert.Equal(t, []string{"read", "private"}, cfg.Orchestrator.Gate.AutoAllow)
	assert.Equal(t, 90*time.Second, cfg.Orchestrator.Gate.AskTimeout)
	write(t, filepath.Join(dir, "floor.yaml"), "node: n\nprofiles_dir: p\nstate_dir: s\ntoken_env: T\ngate:\n  auto_floor:\n    tools: [WebSearch]\n    commands: [curl, \"git*\"]\n")
	cfg, err = Load(filepath.Join(dir, "floor.yaml"))
	require.NoError(t, err)
	assert.Equal(t, LevelSet{Tools: []string{"WebSearch"}, Commands: []string{"curl", "git*"}}, cfg.Orchestrator.Gate.AutoFloor)
	write(t, filepath.Join(dir, "levels.yaml"), "node: n\nprofiles_dir: p\nstate_dir: s\ntoken_env: T\ngate:\n  ask_timeout: 0s\n  levels:\n    yellow:\n      tools: [\"pao.notes__*\"]\n      commands: [make]\n    red:\n      tools: [pao.route]\n      commands: [terraform]\n")
	cfg, err = Load(filepath.Join(dir, "levels.yaml"))
	require.NoError(t, err)
	assert.Equal(t, Levels{Yellow: LevelSet{Tools: []string{"pao.notes__*"}, Commands: []string{"make"}}, Red: LevelSet{Tools: []string{"pao.route"}, Commands: []string{"terraform"}}}, cfg.Orchestrator.Gate.Levels)
	assert.Equal(t, UnboundedAsk, cfg.Orchestrator.Gate.AskTimeout, "0 is as long as a hook can wait")

	for name, body := range map[string]string{
		"unknown risk":       "gate:\n  auto_allow: [spicy]\n",
		"negative timeout":   "gate:\n  ask_timeout: -1s\n",
		"floor command path": "gate:\n  auto_floor:\n    commands: [/usr/bin/curl]\n",
		"empty floor tool":   "gate:\n  auto_floor:\n    tools: [\"\"]\n",
		"bad floor pattern":  "gate:\n  auto_floor:\n    commands: [\"mkfs.[\"]\n",
		"red command path":   "gate:\n  levels:\n    red:\n      commands: [/sbin/reboot]\n",
		"bad yellow tool":    "gate:\n  levels:\n    yellow:\n      tools: [\"pao.[\"]\n",
		"timeout over a day": "gate:\n  ask_timeout: 25h\n",
		"group bad name":     "gate:\n  groups:\n    Power:\n      level: red\n      commands: [reboot]\n",
		"group bad level":    "gate:\n  groups:\n    power:\n      level: orange\n      commands: [reboot]\n",
		"group no level":     "gate:\n  groups:\n    power:\n      commands: [reboot]\n",
		"group command path": "gate:\n  groups:\n    power:\n      level: red\n      commands: [/sbin/reboot]\n",
		"flagged glob":       "gate:\n  groups:\n    d:\n      level: red\n      flagged:\n        - command: \"r*\"\n          flags: [[-r]]\n",
		"flagged no flags":   "gate:\n  groups:\n    d:\n      level: red\n      flagged:\n        - command: rm\n",
		"flagged bad option": "gate:\n  groups:\n    d:\n      level: red\n      flagged:\n        - command: rm\n          flags: [[-rf]]\n",
		"flagged no dash":    "gate:\n  groups:\n    d:\n      level: red\n      flagged:\n        - command: rm\n          flags: [[r]]\n",
	} {
		write(t, filepath.Join(dir, "bad.yaml"), "node: n\nprofiles_dir: p\nstate_dir: s\ntoken_env: T\n"+body)
		_, err := Load(filepath.Join(dir, "bad.yaml"))
		assert.Error(t, err, name)
	}
}

func TestOrchestratorRejects(t *testing.T) {
	base := "node: n\nprofiles_dir: p\nstate_dir: s\ntoken_env: T\n"
	cases := map[string]struct{ body, want string }{
		"no state dir":     {"node: n\nprofiles_dir: p\ntoken_env: T\n", "state_dir is required"},
		"no token env":     {"node: n\nprofiles_dir: p\nstate_dir: s\n", "token_env is required"},
		"public listen":    {base + "listen: 0.0.0.0:7744\n", "not a loopback address"},
		"hostname listen":  {base + "listen: example.com:7744\n", "not a loopback address"},
		"listen no port":   {base + "listen: 127.0.0.1\n", "listen"},
		"window below one": {base + "message_window: -1\n", "message_window"},
		"level below one":  {base + "level: -2\n", "level"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, "pao.yaml"), tc.body)
			_, err := Load(filepath.Join(dir, "pao.yaml"))
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.want)
		})
	}

	for _, ok := range []string{"127.0.0.1:1", "[::1]:1", "localhost:1"} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "pao.yaml"), base+"listen: \""+ok+"\"\n")
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "p"), 0o755))
		_, err := Load(filepath.Join(dir, "pao.yaml"))
		assert.NoError(t, err, ok)
	}
}

func TestLoadOrchestratorErrors(t *testing.T) {
	dir := t.TempDir()

	write(t, filepath.Join(dir, "nonode.yaml"), "profiles_dir: p\nstate_dir: s\ntoken_env: T\n")
	_, err := Load(filepath.Join(dir, "nonode.yaml"))
	assert.ErrorContains(t, err, "node is required")

	write(t, filepath.Join(dir, "nodir.yaml"), "node: n\nstate_dir: s\ntoken_env: T\n")
	_, err = Load(filepath.Join(dir, "nodir.yaml"))
	assert.ErrorContains(t, err, "profiles_dir is required")

	_, err = Load(filepath.Join(dir, "absent.yaml"))
	assert.Error(t, err)
}

func TestRemovedLaunchProfileDirectoryIsRejected(t *testing.T) {
	path := setup(t, nil)
	write(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\nrecipes_dir: obsolete\n")
	_, err := Load(path)
	assert.ErrorContains(t, err, "recipes_dir")
}

func TestValidateProfileAndDecodeFileAreTheSameRulesAsLoad(t *testing.T) {
	var p core.Profile
	path := filepath.Join(t.TempDir(), "p.yaml")
	write(t, path, agentProfile)
	require.NoError(t, DecodeFile(path, &p))
	assert.NoError(t, ValidateProfile(p))
	p.Backend = ""
	assert.Error(t, ValidateProfile(p))

	write(t, path, "name: a\nunknown_key: 1\n")
	assert.Error(t, DecodeFile(path, &p), "unknown keys are an error")
}

func TestAProfileNamesItsPassHosts(t *testing.T) {
	var p core.Profile
	path := filepath.Join(t.TempDir(), "p.yaml")
	write(t, path, "name: a\nbackend: claude-code\negress:\n  pass: [api.model.example]\n"+startup)
	require.NoError(t, DecodeFile(path, &p))
	assert.Equal(t, []string{"api.model.example"}, p.Egress.Pass)
	require.NoError(t, ValidateProfile(p))
	for _, bad := range []string{"*.model.example", "api.model.example:443", "API.model.example", "localhost"} {
		p.Egress.Pass = []string{bad}
		assert.Error(t, ValidateProfile(p), bad)
	}
}

func TestTempThresholdsDefaultAndValidate(t *testing.T) {
	path := setup(t, map[string]string{"a.yaml": ccTemplate})
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, DefaultUnusedAfter, cfg.Orchestrator.Temp.UnusedAfter)
	assert.Equal(t, DefaultIdleAfter, cfg.Orchestrator.Temp.IdleAfter)

	base := "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"
	write(t, path, base+"temp:\n  unused_after: 2m\n  idle_after: 1h\n")
	cfg, err = Load(path)
	require.NoError(t, err)
	assert.Equal(t, 2*time.Minute, cfg.Orchestrator.Temp.UnusedAfter)
	assert.Equal(t, time.Hour, cfg.Orchestrator.Temp.IdleAfter)

	write(t, path, base+"temp:\n  idle_after: -1m\n")
	_, err = Load(path)
	assert.Error(t, err)
}

func TestAProfileMayNotBeNamedLikePao(t *testing.T) {
	for _, name := range append(slices.Clone(core.ReservedNames), core.CommandWords...) {
		_, err := ParseProfile([]byte("name: "+name+"\n"+ccTemplate), Orchestrator{})
		require.Error(t, err, name)
		assert.ErrorContains(t, err, "reserved")
	}
}

func channelsConfig(t *testing.T, channels string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+channels)
	write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
	_, err := Load(filepath.Join(dir, "pao.yaml"))
	return filepath.Join(dir, "pao.yaml"), err
}

func TestChannelsAndProvidersAreLoaded(t *testing.T) {
	path, err := channelsConfig(t, "providers:\n  - name: chat\n    kind: bot\n    credential_env: PAO_BOT\n    options:\n      poll: 30\n  - name: alt-chat\n    kind: bot\n    credential_env: PAO_BOT2\nchannels:\n  - id: 1\n    name: chat\n    provider: chat\n    owner: alice\n    target: private\n  - id: 2\n    name: alt-chat\n    provider: alt-chat\n    owner: alice\n    target: private\n")
	require.NoError(t, err)
	cfg, err := Load(path)
	require.NoError(t, err)
	require.Len(t, cfg.Orchestrator.Channels, 2)
	assert.Equal(t, Channel{ID: 1, Name: "chat", Provider: "chat", Owner: "alice", Target: "private"}, cfg.Orchestrator.Channels[0])
	assert.Equal(t, 2, cfg.Orchestrator.Channels[1].ID)
	assert.Equal(t, []Provider{{Name: "chat", Kind: "bot", CredentialEnv: "PAO_BOT", Options: map[string]any{"poll": 30}}, {Name: "alt-chat", Kind: "bot", CredentialEnv: "PAO_BOT2"}}, cfg.Orchestrator.Providers)
}

func TestNoChannelsIsFine(t *testing.T) {
	path, err := channelsConfig(t, "")
	require.NoError(t, err)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Empty(t, cfg.Orchestrator.Channels)
}

func TestChannelsRejects(t *testing.T) {
	provs := "providers:\n  - name: tg\n    kind: bot\n    credential_env: PAO_BOT\n  - name: tg2\n    kind: bot\n    credential_env: PAO_BOT2\n"
	ok := "    provider: tg\n    owner: alice\n    target: private\n"
	ok2 := "    provider: tg2\n    owner: alice\n    target: private\n"
	for name, c := range map[string]struct{ body, want string }{
		"no id":            {"channels:\n  - name: chat\n" + ok, "id must be a positive integer"},
		"zero id":          {"channels:\n  - id: 0\n    name: chat\n" + ok, "id must be a positive integer"},
		"negative id":      {"channels:\n  - id: -3\n    name: chat\n" + ok, "id must be a positive integer"},
		"no name":          {"channels:\n  - id: 1\n" + ok, "name"},
		"bad name":         {"channels:\n  - id: 1\n    name: Chat Room\n" + ok, "name"},
		"long name":        {"channels:\n  - id: 1\n    name: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n" + ok, "name"},
		"reserved name":    {"channels:\n  - id: 1\n    name: local\n" + ok, "reserved"},
		"no provider":      {"channels:\n  - id: 1\n    name: chat\n    owner: alice\n    target: private\n", `provider "" is not configured`},
		"unknown provider": {"channels:\n  - id: 1\n    name: chat\n    provider: nope\n    owner: alice\n    target: private\n", `provider "nope" is not configured`},
		"two private":      {"channels:\n  - id: 1\n    name: a\n" + ok + "  - id: 2\n    name: b\n" + ok, `alice's private conversation on provider "tg" is already channel "a"`},
		"one group twice": {"channels:\n  - id: 1\n    name: a\n    provider: tg\n    owner: alice\n    target: \"-5\"\n    groups:\n      - id: \"-5\"\n        name: g1\n        members: operators\n" +
			"  - id: 2\n    name: b\n    provider: tg\n    owner: bob\n    target: \"-5\"\n    groups:\n      - id: \"-5\"\n        name: g2\n        members: operators\n", `target "-5" on provider "tg" is already channel "a"`},
		"its own kind":       {"channels:\n  - id: 1\n    name: chat\n    kind: bot\n" + ok, "kind"},
		"its own credential": {"channels:\n  - id: 1\n    name: chat\n    credential_env: PAO_BOT\n" + ok, "credential_env"},
		"duplicate id":       {"channels:\n  - id: 1\n    name: a\n" + ok + "  - id: 1\n    name: b\n" + ok2, "id 1 is already channel"},
		"duplicate name":     {"channels:\n  - id: 1\n    name: a\n" + ok + "  - id: 2\n    name: a\n" + ok2, "name \"a\" is already used"},
		"unknown field":      {"channels:\n  - id: 1\n    name: chat\n    token: x\n" + ok, "token"},
	} {
		_, err := channelsConfig(t, provs+c.body)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
}

func TestAProviderCarriesManyChannelsEachItsOwnConversation(t *testing.T) {
	provs := "providers:\n  - name: tg\n    kind: bot\n    credential_env: PAO_BOT\n"
	group := func(id, name, target string) string {
		return "    target: \"" + target + "\"\n    groups:\n      - id: \"" + id + "\"\n        name: " + name + "\n        members: operators\n"
	}
	_, err := channelsConfig(t, provs+"channels:\n"+
		"  - id: 1\n    name: dm-alice\n    provider: tg\n    owner: alice\n    target: private\n"+
		"  - id: 2\n    name: dm-bob\n    provider: tg\n    owner: bob\n    target: private\n"+
		"  - id: 3\n    name: team\n    provider: tg\n    owner: alice\n"+group("-5", "team", "-5")+
		"  - id: 4\n    name: games\n    provider: tg\n    owner: alice\n"+group("-6", "games-group", "-6/42")+
		"  - id: 5\n    name: news\n    provider: tg\n    owner: bob\n"+group("-6", "news-group", "-6/7"))
	require.NoError(t, err, "one private channel per owner, and each group or topic once, on one provider")
}

func TestProvidersRejects(t *testing.T) {
	ch := "channels:\n  - id: 1\n    name: chat\n    provider: tg\n    owner: alice\n    target: private\n"
	for name, c := range map[string]struct{ body, want string }{
		"no name":        {"providers:\n  - kind: bot\n    credential_env: PAO_BOT\n", `name "" must be`},
		"bad name":       {"providers:\n  - name: Tele Gram\n    kind: bot\n    credential_env: PAO_BOT\n", `name "Tele Gram" must be`},
		"no kind":        {"providers:\n  - name: tg\n    credential_env: PAO_BOT\n", "kind is required"},
		"no credential":  {"providers:\n  - name: tg\n    kind: bot\n", "credential_env"},
		"both":           {"providers:\n  - name: tg\n    kind: bot\n    credential_env: PAO_BOT\n    credential_secret: s\n", "one of them"},
		"bad credential": {"providers:\n  - name: tg\n    kind: bot\n    credential_env: \"has space\"\n", "credential_env must name"},
		"duplicate":      {"providers:\n  - name: tg\n    kind: bot\n    credential_env: PAO_BOT\n  - name: tg\n    kind: bot\n    credential_env: PAO_BOT2\n", `name "tg" is already providers[0]`},
		"unknown field":  {"providers:\n  - name: tg\n    kind: bot\n    credential_env: PAO_BOT\n    owner: alice\n", "owner"},
	} {
		_, err := channelsConfig(t, c.body+ch)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
}

func TestUpstreamsAreLoadedWithTheirToolsTagsAndRisk(t *testing.T) {
	path, err := channelsConfig(t, "mcp_upstreams:\n  - name: search\n    url: https://mcp.example/mcp\n    credential_env: PAO_SEARCH\n    tools:\n      query:\n        risk: read\n      purge: {}\ntags:\n  research:\n    tools: [search__query]\n")
	require.NoError(t, err)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, []MCPUpstream{{Name: "search", URL: "https://mcp.example/mcp", CredentialEnv: "PAO_SEARCH", Tools: map[string]UpstreamTool{
		"query": {Tags: []string{"research"}, Risk: gate.RiskRead},
		"purge": {},
	}}}, cfg.Orchestrator.MCPUpstreams)
	assert.Equal(t, "search__query", ToolName("search", "query"))
}

func TestUpstreamsRejects(t *testing.T) {
	tools := "    tools:\n      query: {}\n"
	for name, c := range map[string]struct{ body, want string }{
		"no name":        {"mcp_upstreams:\n  - url: https://x/mcp\n" + tools, "name"},
		"underscore":     {"mcp_upstreams:\n  - name: a_b\n    url: https://x/mcp\n" + tools, "name"},
		"duplicate":      {"mcp_upstreams:\n  - name: a\n    url: https://x/mcp\n" + tools + "  - name: a\n    url: https://y/mcp\n" + tools, `name "a" is already used`},
		"no url":         {"mcp_upstreams:\n  - name: a\n" + tools, "url"},
		"bad scheme":     {"mcp_upstreams:\n  - name: a\n    url: ftp://x/mcp\n" + tools, "url"},
		"bad credential": {"mcp_upstreams:\n  - name: a\n    url: https://x/mcp\n    credential_env: \"has space\"\n" + tools, "credential_env"},
		"no tools":       {"mcp_upstreams:\n  - name: a\n    url: https://x/mcp\n", "at least one"},
		"bad tool":       {"mcp_upstreams:\n  - name: a\n    url: https://x/mcp\n    tools:\n      \"a b\": {}\n", `tool "a b"`},
		"long tool":      {"mcp_upstreams:\n  - name: a\n    url: https://x/mcp\n    tools:\n      " + strings.Repeat("t", 62) + ": {}\n", "at most 64"},
		"bad risk":       {"mcp_upstreams:\n  - name: a\n    url: https://x/mcp\n    tools:\n      q:\n        risk: harmless\n", "unknown risk"},
		"per-tool tags":  {"mcp_upstreams:\n  - name: a\n    url: https://x/mcp\n    tools:\n      q:\n        tags: [x]\n", "ADR-0065"},
		"unknown field":  {"mcp_upstreams:\n  - name: a\n    url: https://x/mcp\n    token: x\n" + tools, "token"},
	} {
		_, err := channelsConfig(t, c.body)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
}

func TestChannelGroupsAreLoaded(t *testing.T) {
	path, err := channelsConfig(t, "providers:\n  - name: chat\n    kind: bot\n    credential_env: PAO_BOT\nchannels:\n  - id: 1\n    name: chat\n    provider: chat\n    owner: alice\n    target: \"-100200\"\n    groups:\n      - id: \"-100200\"\n        name: group_channel_one\n        members: operators\n")
	require.NoError(t, err)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, []Group{{ID: "-100200", Name: "group_channel_one", Members: "operators"}}, cfg.Orchestrator.Channels[0].Groups)
	assert.Equal(t, "-100200", cfg.Orchestrator.Channels[0].Target)
}

func TestChannelGroupsRejects(t *testing.T) {
	head := "providers:\n  - name: chat\n    kind: bot\n    credential_env: PAO_BOT\nchannels:\n  - id: 1\n    name: chat\n    provider: chat\n    owner: alice\n    target: private\n    groups:\n"
	for name, c := range map[string]struct{ body, want string }{
		"no id":          {"      - name: a\n        members: operators\n", "groups[0]: id is required"},
		"blank id":       {"      - id: \" \"\n        name: a\n        members: operators\n", "id is required"},
		"padded id":      {"      - id: \" -5\"\n        name: a\n        members: operators\n", "no surrounding space"},
		"no name":        {"      - id: \"-5\"\n        members: operators\n", `name "" must be`},
		"bad name":       {"      - id: \"-5\"\n        name: Group One\n        members: operators\n", `name "Group One" must be`},
		"long name":      {"      - id: \"-5\"\n        name: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n        members: operators\n", "at most 32"},
		"no members":     {"      - id: \"-5\"\n        name: a\n", `members must be "operators"`},
		"other members":  {"      - id: \"-5\"\n        name: a\n        members: everyone\n", `members must be "operators"`},
		"duplicate id":   {"      - id: \"-5\"\n        name: a\n        members: operators\n      - id: \"-5\"\n        name: b\n        members: operators\n", `groups[1]: id "-5" is already listed`},
		"duplicate name": {"      - id: \"-5\"\n        name: a\n        members: operators\n      - id: \"-6\"\n        name: a\n        members: operators\n", `groups[1]: name "a" is already`},
		"unknown field":  {"      - id: \"-5\"\n        name: a\n        members: operators\n        output: group\n", "output"},
	} {
		_, err := channelsConfig(t, head+c.body)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
}

func TestAGroupNameIsUniqueAcrossTheNodesChannels(t *testing.T) {
	_, err := channelsConfig(t, "providers:\n  - name: a\n    kind: bot\n    credential_env: PAO_BOT\n  - name: b\n    kind: bot\n    credential_env: PAO_BOT2\nchannels:\n  - id: 1\n    name: a\n    provider: a\n    owner: alice\n    target: \"-5\"\n    groups:\n      - id: \"-5\"\n        name: team\n        members: operators\n"+
		"  - id: 2\n    name: b\n    provider: b\n    owner: alice\n    target: \"-6\"\n    groups:\n      - id: \"-6\"\n        name: team\n        members: operators\n")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `channels[1].groups[0]: name "team" is already`)
	assert.Contains(t, err.Error(), "channels[0].groups[0]", "the error says where the name was first used")
}

func TestTheSameGroupMayBeListedOnTwoChannels(t *testing.T) {
	g := func(name string) string {
		return "    groups:\n      - id: \"-5\"\n        name: " + name + "\n        members: operators\n"
	}
	_, err := channelsConfig(t, "providers:\n  - name: a\n    kind: bot\n    credential_env: PAO_BOT\n  - name: b\n    kind: bot\n    credential_env: PAO_BOT2\nchannels:\n  - id: 1\n    name: a\n    provider: a\n    owner: alice\n    target: \"-5\"\n"+g("via_a")+"  - id: 2\n    name: b\n    provider: b\n    owner: alice\n    target: \"-5\"\n"+g("via_b"))
	require.NoError(t, err)
}

const bindingsHead = "level: 2\nowner: op\nproviders:\n  - name: chat\n    kind: bot\n    credential_env: PAO_BOT\nchannels:\n  - id: 1\n    name: chat\n    provider: chat\n    owner: op\n    target: \"-5\"\n    groups:\n      - id: \"-5\"\n        name: team\n        members: operators\n"

// A standing binding names an agent, and configuration names none (ADR-0146):
// bindings in the configuration are refused, never read.
func TestBindingsInTheConfigurationAreRefused(t *testing.T) {
	path, err := channelsConfig(t, bindingsHead+"bindings:\n  - agent: a\n    to: group:team\n")
	require.Error(t, err)
	assert.ErrorContains(t, err, path+": bindings:")
	assert.ErrorContains(t, err, "configuration names no agent")
	assert.ErrorContains(t, err, "ADR-0146")

	_, err = channelsConfig(t, bindingsHead+"bindings: []\n")
	assert.NoError(t, err, "an empty list binds nothing")
}

// bindingNode is what a binding to agent a is checked against: the channel
// chat, op's, with its group team, at level 2.
func bindingNode() (BindingKnown, []Channel) {
	k := BindingKnown{
		Agent:    func(name string) bool { return name == "a" },
		Groups:   map[string]bool{"team": true},
		Channels: map[string]bool{"chat": true},
		Level:    2,
	}
	chs := []Channel{{ID: 1, Name: "chat", Provider: "chat", Owner: "op", Target: "-5", Groups: []Group{{ID: "-5", Name: "team", Members: "operators"}}}}
	return k, chs
}

func TestABindingIsGivenItsDefaults(t *testing.T) {
	k, _ := bindingNode()
	for _, c := range []struct{ in, want Binding }{
		{Binding{Agent: "a", To: "group:team"}, Binding{Agent: "a", Stream: "stdout", To: "group:team", Level: 2}},
		{Binding{Agent: "a", Stream: "stdout", To: "private:op@chat", Level: 3, Prefix: "TA:"}, Binding{Agent: "a", Stream: "stdout", To: "private:op@chat", Level: 3, Prefix: "TA:"}},
		{Binding{Agent: "a", To: "channel:local", Level: 1}, Binding{Agent: "a", Stream: "stdout", To: "channel:local", Level: 1}},
		{Binding{Agent: "a", Stream: "stderr", To: "private:op"}, Binding{Agent: "a", Stream: "stderr", To: "private:op"}},
		{Binding{Agent: "a", To: "group:team", Prefix: "ääääääääää"}, Binding{Agent: "a", Stream: "stdout", To: "group:team", Level: 2, Prefix: "ääääääääää"}},
	} {
		b := c.in
		require.NoError(t, CheckBinding(&b, k), c.in.To)
		assert.Equal(t, c.want, b, "the stream defaults to stdout and a stdout binding's level to the node's; a stderr one gets none")
	}
}

func TestABindingIsRefused(t *testing.T) {
	k, _ := bindingNode()
	for name, c := range map[string]struct {
		b    Binding
		want string
	}{
		"unknown agent":      {Binding{Agent: "z", To: "group:team"}, `no agent "z" is on this node`},
		"unknown stream":     {Binding{Agent: "a", Stream: "stdin", To: "group:team"}, `stream must be "stdout" or "stderr"`},
		"stderr level":       {Binding{Agent: "a", Stream: "stderr", To: "group:team", Level: 2}, "a stderr binding takes no level and no prefix"},
		"stderr prefix":      {Binding{Agent: "a", Stream: "stderr", To: "group:team", Prefix: "Q:"}, "a stderr binding takes no level and no prefix"},
		"no destination":     {Binding{Agent: "a"}, `destination "" must be`},
		"unknown kind":       {Binding{Agent: "a", To: "room:team"}, `kind "room"`},
		"unknown group":      {Binding{Agent: "a", To: "group:other"}, `no admitted group is named "other"`},
		"bad subject":        {Binding{Agent: "a", To: "private:Al ice"}, "is not a subject name"},
		"unknown channel":    {Binding{Agent: "a", To: "private:op@nope"}, `no channel is named "nope"`},
		"bad channel":        {Binding{Agent: "a", To: "private:op@"}, "is not a channel name"},
		"channel with convs": {Binding{Agent: "a", To: "channel:chat"}, `channel "chat" has several conversations`},
		"negative level":     {Binding{Agent: "a", To: "group:team", Level: -1}, "level must be at least 1"},
		"long prefix":        {Binding{Agent: "a", To: "group:team", Prefix: "12345678901"}, "longer than 10"},
		"two-line prefix":    {Binding{Agent: "a", To: "group:team", Prefix: "a\nb"}, "one line"},
	} {
		b := c.b
		err := CheckBinding(&b, k)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
}

func TestABindingFollowsOnlyItsDestinationOwnersAgents(t *testing.T) {
	_, chs := bindingNode()
	alices := []Channel{chs[0]}
	alices[0].Owner = "alice"
	for name, c := range map[string]struct {
		chs       []Channel
		nodeOwner string
		to        string
		want      string
	}{
		"another's group":         {alices, "op", "group:team", `group:team is alice's and agent "a" is op's`},
		"another's private":       {chs, "op", "private:alice", `private:alice is alice's and agent "a" is op's`},
		"another's private there": {chs, "op", "private:alice@chat", `private:alice@chat is alice's and agent "a" is op's`},
		"the node's, not op's":    {chs, "alice", "channel:local", `channel:local is alice's and agent "a" is op's`},
		"a node with no owner":    {chs, "", "channel:local", "channel:local belongs to the node's owner, and the node has none"},
	} {
		err := CheckBindingOwner(Binding{Agent: "a", To: c.to}, "op", c.chs, c.nodeOwner)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
	for _, to := range []string{"group:team", "private:op", "private:op@chat", "channel:local"} {
		assert.NoError(t, CheckBindingOwner(Binding{Agent: "a", To: to}, "op", chs, "op"), to)
	}
}

func TestParseDestinationRoundTrips(t *testing.T) {
	for _, s := range []string{"group:team", "private:op", "private:op@chat", "channel:local"} {
		d, err := ParseDestination(s)
		require.NoError(t, err, s)
		assert.Equal(t, s, d.String())
	}
}

func TestABindingLevelIsANumberOrLog(t *testing.T) {
	var b Binding
	require.NoError(t, yaml.Unmarshal([]byte("agent: a\nto: group:team\nlevel: log\n"), &b))
	assert.Equal(t, BindingLevel(core.LevelLog), b.Level)
	require.NoError(t, yaml.Unmarshal([]byte("level: 3\n"), &b))
	assert.Equal(t, BindingLevel(3), b.Level)
	assert.ErrorContains(t, yaml.Unmarshal([]byte("level: loud\n"), &b), `level must be a number or "log"`)
}

func accountsConfig(t *testing.T, accounts, profile string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+accounts)
	write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
	cfg, err := Load(filepath.Join(dir, "pao.yaml"))
	if err != nil || profile == "" {
		return cfg, err
	}
	if _, err := ParseProfile([]byte(agentProfile+profile), cfg.Orchestrator); err != nil {
		return nil, err
	}
	return cfg, nil
}

// agentOn is an agent's profile carrying profile, checked against o as the
// node checks one it starts.
func agentOn(t *testing.T, o Orchestrator, profile string) core.Profile {
	t.Helper()
	p, err := ParseProfile([]byte(agentProfile+profile), o)
	require.NoError(t, err)
	return p
}

func TestAccountsAreLoadedAndAProfileNamesOne(t *testing.T) {
	cfg, err := accountsConfig(t, "accounts:\n  - name: sub\n    metered: true\n    reader: claude-subscription\n    credentials: creds.json\n  - name: local\n    metered: false\n", "account: sub\n")
	require.NoError(t, err)
	yes, no := true, false
	creds := cfg.Orchestrator.Accounts[0].Credentials
	assert.True(t, filepath.IsAbs(creds), "a relative credentials path is resolved against the config's directory")
	assert.Equal(t, "creds.json", filepath.Base(creds))
	assert.Equal(t, []Account{{Name: "sub", Metered: &yes, Reader: "claude-subscription", Credentials: creds}, {Name: "local", Metered: &no}}, cfg.Orchestrator.Accounts)
	assert.Equal(t, Budget{Poll: DefaultBudgetPoll, MaxStale: DefaultBudgetMaxStale, Recheck: time.Minute, NotifyAfter: 5}, cfg.Orchestrator.Budget, "budget defaults")
	assert.Equal(t, "sub", agentOn(t, cfg.Orchestrator, "account: sub\n").Account)
	a, ok := cfg.Orchestrator.Account("local")
	require.True(t, ok)
	assert.False(t, *a.Metered)
	_, ok = cfg.Orchestrator.Account("nope")
	assert.False(t, ok)
}

func TestAProfileWithoutAnAccountLoads(t *testing.T) {
	cfg, err := accountsConfig(t, "", "")
	require.NoError(t, err)
	assert.Empty(t, agentOn(t, cfg.Orchestrator, "").Account)
	assert.NoError(t, cfg.Orchestrator.CheckAccount(""))
}

// A subscription account's figure is reported by its agents (ADR-0110), so
// its reader reads no credentials file and needs none named.
func TestASubscriptionAccountNeedsNoCredentials(t *testing.T) {
	cfg, err := accountsConfig(t, "accounts:\n  - name: sub\n    metered: true\n    reader: claude-subscription\n", "account: sub\n")
	require.NoError(t, err)
	assert.Empty(t, cfg.Orchestrator.Accounts[0].Credentials)
}

func TestAccountsRejects(t *testing.T) {
	for name, c := range map[string]struct{ accounts, profile, want string }{
		"metered left out":       {"accounts:\n  - name: a\n    reader: claude-subscription\n", "", "metered must be set"},
		"metered with no reader": {"accounts:\n  - name: a\n    metered: true\n", "", `reader "" is not one of claude-subscription`},
		"unknown reader":         {"accounts:\n  - name: a\n    metered: true\n    reader: guess\n    credentials: c.json\n", "", `reader "guess"`},
		"unmetered with reader":  {"accounts:\n  - name: a\n    metered: false\n    reader: claude-subscription\n", "", "this one is unmetered"},
		"bad name":               {"accounts:\n  - name: \"A b\"\n    metered: false\n", "", "name"},
		"duplicate name":         {"accounts:\n  - name: a\n    metered: false\n  - name: a\n    metered: false\n", "", `name "a" is already used`},
		"credential in config":   {"accounts:\n  - name: a\n    metered: false\n    token: x\n", "", "token"},
		"unmetered with creds":   {"accounts:\n  - name: a\n    metered: false\n    credentials: c.json\n", "", "this one is unmetered"},
		"negative poll":          {"budget:\n  poll: -1s\n", "", "budget.poll must be positive"},
		"removed override_for":   {"budget:\n  override_for: 1h\n", "", "field override_for not found"},
		"node-wide floor":        {"budget:\n  floor: 10\n", "", "floor"},
		"stale below poll":       {"budget:\n  poll: 10m\n  max_stale: 5m\n", "", "max_stale must be at least budget.poll"},
		"recheck above poll":     {"budget:\n  poll: 1m\n  recheck: 2m\n", "", "recheck must be positive and at most budget.poll"},
		"negative recheck":       {"budget:\n  recheck: -1s\n", "", "recheck must be positive"},
		"negative notify_after":  {"budget:\n  notify_after: -1\n", "", "notify_after must be positive"},
		"unknown account":        {"accounts:\n  - name: a\n    metered: false\n", "account: b\n", `account "b" is not a configured account`},
		"account with none":      {"", "account: b\n", `account "b" is not a configured account`},
	} {
		_, err := accountsConfig(t, c.accounts, c.profile)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
}

func TestAProfilesBudgetRuleIsLoaded(t *testing.T) {
	cfg, err := accountsConfig(t, "", "budget:\n  windows: [week]\n  floor: 20\n")
	require.NoError(t, err)
	assert.Equal(t, core.BudgetRule{Windows: []string{core.WindowWeek}, Floor: 20}, agentOn(t, cfg.Orchestrator, "budget:\n  windows: [week]\n  floor: 20\n").Budget)
}

func TestAProfilesBudgetRuleRejects(t *testing.T) {
	for name, c := range map[string]struct{ profile, want string }{
		"unknown window":   {"budget:\n  windows: [month]\n", `window "month" is not one of week, five_hour`},
		"window twice":     {"budget:\n  windows: [week, week]\n", `window "week" is named twice`},
		"negative floor":   {"budget:\n  floor: -1\n", "floor -1 must be at least 0 and below 100"},
		"floor of 100":     {"budget:\n  floor: 100\n", "floor 100"},
		"unknown rule key": {"budget:\n  formula: x\n", "formula"},
	} {
		_, err := accountsConfig(t, "", c.profile)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
}

func TestALongPollRaisesTheDefaultStaleLimitWithIt(t *testing.T) {
	cfg, err := accountsConfig(t, "budget:\n  poll: 30m\n", "")
	require.NoError(t, err)
	assert.Equal(t, Budget{Poll: 30 * time.Minute, MaxStale: 30 * time.Minute, Recheck: time.Minute, NotifyAfter: 5}, cfg.Orchestrator.Budget)
}

func TestAShortPollLowersTheDefaultRecheckWithIt(t *testing.T) {
	cfg, err := accountsConfig(t, "budget:\n  poll: 20s\n  notify_after: 3\n", "")
	require.NoError(t, err)
	assert.Equal(t, Budget{Poll: 20 * time.Second, MaxStale: DefaultBudgetMaxStale, Recheck: 20 * time.Second, NotifyAfter: 3}, cfg.Orchestrator.Budget)
}

func TestSecretsAreLoadedByNameWithWhereTheirValueIs(t *testing.T) {
	cfg, err := accountsConfig(t, "secrets:\n  - name: report-api\n    env: PAO_SECRET_REPORT\n  - name: deploy-key\n    file: keys/deploy\n", "")
	require.NoError(t, err)
	require.Len(t, cfg.Orchestrator.Secrets, 2)
	assert.Equal(t, Secret{Name: "report-api", Env: "PAO_SECRET_REPORT"}, cfg.Orchestrator.Secrets[0])
	f := cfg.Orchestrator.Secrets[1].File
	assert.True(t, filepath.IsAbs(f), "a relative file is resolved against the config's directory")
	assert.Equal(t, filepath.Join("keys", "deploy"), filepath.Join(filepath.Base(filepath.Dir(f)), filepath.Base(f)))
	s, ok := cfg.Orchestrator.Secret("report-api")
	require.True(t, ok)
	assert.Equal(t, "PAO_SECRET_REPORT", s.Env)
	_, ok = cfg.Orchestrator.Secret("nope")
	assert.False(t, ok)
}

func TestSecretsRejects(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"no name":        {"secrets:\n  - env: X\n", "name"},
		"bad name":       {"secrets:\n  - name: A b\n    env: X\n", "name"},
		"duplicate":      {"secrets:\n  - name: a\n    env: X\n  - name: a\n    env: Y\n", `name "a" is already used`},
		"neither":        {"secrets:\n  - name: a\n", "exactly one of env and file"},
		"both":           {"secrets:\n  - name: a\n    env: X\n    file: f\n", "exactly one of env and file"},
		"bad env":        {"secrets:\n  - name: a\n    env: \"has space\"\n", "env must name"},
		"value in place": {"secrets:\n  - name: a\n    value: hunter2\n", "value"},
		"bad tag":        {"secrets:\n  - name: a\n    env: X\n    tags: [Review]\n", `tags: tag "Review"`},
	} {
		_, err := accountsConfig(t, c.body, "")
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
}

func TestASecretCarriesTheTagsThatMayNameIt(t *testing.T) {
	cfg, err := accountsConfig(t, "secrets:\n  - name: review-token\n    file: secrets/review\n    tags: [review]\n", "")
	require.NoError(t, err)
	s, ok := cfg.Orchestrator.Secret("review-token")
	require.True(t, ok)
	assert.Equal(t, []string{"review"}, s.Tags)
}

func TestASecretCarriesTheHostsItMayBeInjectedFor(t *testing.T) {
	cfg, err := accountsConfig(t, "secrets:\n  - name: forge-token\n    env: PAO_ACME\n    inject:\n      hosts: [api.acme.example, acme.example]\n      env: ACME_TOKEN\n", "")
	require.NoError(t, err)
	s, ok := cfg.Orchestrator.Secret("forge-token")
	require.True(t, ok)
	require.NotNil(t, s.Inject)
	assert.Equal(t, []string{"api.acme.example", "acme.example"}, s.Inject.Hosts)
	assert.Equal(t, "ACME_TOKEN", s.Inject.Env)
}

func TestASecretsInjectRejects(t *testing.T) {
	head := "secrets:\n  - name: forge-token\n    env: PAO_ACME\n    inject:\n"
	for name, c := range map[string]struct{ body, want string }{
		"no host":          {"      env: ACME_TOKEN\n", "inject.hosts names no host"},
		"wildcard host":    {"      hosts: [\"*.acme.example\"]\n      env: ACME_TOKEN\n", "inject.hosts"},
		"host with port":   {"      hosts: [\"acme.example:443\"]\n      env: ACME_TOKEN\n", "inject.hosts"},
		"upper-case host":  {"      hosts: [Acme.example]\n      env: ACME_TOKEN\n", "inject.hosts"},
		"no variable":      {"      hosts: [acme.example]\n", "inject.env"},
		"a proxy variable": {"      hosts: [acme.example]\n      env: HTTPS_PROXY\n", "inject.env"},
		"a trust variable": {"      hosts: [acme.example]\n      env: SSL_CERT_FILE\n", "inject.env"},
		"an unknown field": {"      hosts: [acme.example]\n      env: ACME_TOKEN\n      value: x\n", "value"},
	} {
		_, err := accountsConfig(t, head+c.body, "")
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
}

func TestAGroupsNamedTopicsAreLoadedAndNameDestinations(t *testing.T) {
	path, err := channelsConfig(t, "providers:\n  - name: chat\n    kind: bot\n    credential_env: PAO_BOT\nchannels:\n  - id: 1\n    name: chat\n    provider: chat\n    owner: op\n    target: \"-5/42\"\n    groups:\n      - id: \"-5\"\n        name: team\n        members: operators\n        topics:\n          - id: \"42\"\n            name: games\n")
	require.NoError(t, err)
	cfg, err := Load(path)
	require.NoError(t, err)
	g := cfg.Orchestrator.Channels[0].Groups[0]
	assert.Equal(t, []Topic{{ID: "42", Name: "games"}}, g.Topics)
	assert.Equal(t, []string{"team", "games"}, g.Names())
	d, err := ParseDestination("group:games")
	require.NoError(t, err)
	owner, ok := DestinationOwner(d, cfg.Orchestrator.Channels, "")
	assert.True(t, ok, "a named topic is a destination")
	assert.Equal(t, "op", owner)
}

func TestAGroupsTopicsRejects(t *testing.T) {
	head := "providers:\n  - name: chat\n    kind: bot\n    credential_env: PAO_BOT\nchannels:\n  - id: 1\n    name: chat\n    provider: chat\n    owner: alice\n    target: \"-5\"\n    groups:\n      - id: \"-5\"\n        name: team\n        members: operators\n        topics:\n"
	for name, c := range map[string]struct{ body, want string }{
		"no id":          {"          - name: a\n", "topics[0]: id is required"},
		"padded id":      {"          - id: \" 4\"\n            name: a\n", "no surrounding space"},
		"slash id":       {"          - id: \"4/2\"\n            name: a\n", "no '/'"},
		"bad name":       {"          - id: \"4\"\n            name: Games\n", `name "Games" must be`},
		"duplicate id":   {"          - id: \"4\"\n            name: a\n          - id: \"4\"\n            name: b\n", `topics[1]: id "4" is already listed`},
		"duplicate name": {"          - id: \"4\"\n            name: a\n          - id: \"5\"\n            name: a\n", `topics[1]: name "a" is already`},
		"its group's":    {"          - id: \"4\"\n            name: team\n", `topics[0]: name "team" is already`},
		"unknown field":  {"          - id: \"4\"\n            name: a\n            members: operators\n", "members"},
	} {
		_, err := channelsConfig(t, head+c.body)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
	for _, topics := range []string{"        topics:\n          - id: \"4\"\n            name: a\n", ""} {
		_, err := channelsConfig(t, "providers:\n  - name: chat\n    kind: bot\n    credential_env: PAO_BOT\nchannels:\n  - id: 1\n    name: chat\n    provider: chat\n    owner: alice\n    target: \"-5/1\"\n    groups:\n      - id: \"-5/1\"\n        name: team\n        members: operators\n"+topics)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "must not contain '/'", "a group's id must be told from a topic's conversation and from a topic target")
	}
	_, err := channelsConfig(t, "providers:\n  - name: chat\n    kind: bot\n    credential_env: PAO_BOT\n  - name: other\n    kind: bot\n    credential_env: PAO_BOT2\nchannels:\n  - id: 1\n    name: chat\n    provider: chat\n    owner: alice\n    target: \"-5/4\"\n    groups:\n      - id: \"-5\"\n        name: team\n        members: operators\n        topics:\n          - id: \"4\"\n            name: games\n"+
		"  - id: 2\n    name: other\n    provider: other\n    owner: alice\n    target: \"-6\"\n    groups:\n      - id: \"-6\"\n        name: games\n        members: operators\n")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `channels[1].groups[0]: name "games" is already`, "a topic's name is unique among the node's groups too")
	assert.Contains(t, err.Error(), "channels[0].groups[0].topics[0]", "the error says where the name was first used")
}

func TestAChannelIsOneConversationOfOneOwner(t *testing.T) {
	head := "providers:\n  - name: chat\n    kind: bot\n    credential_env: PAO_BOT\nchannels:\n  - id: 1\n    name: chat\n    provider: chat\n"
	group := func(topics string) string {
		return "    groups:\n      - id: \"-5\"\n        name: team\n        members: operators\n" + topics
	}
	topic := func(id string) string {
		return "        topics:\n          - id: \"" + id + "\"\n            name: t" + id + "\n"
	}
	for name, c := range map[string]struct{ body, want string }{
		"no owner":            {"    target: private\n", `owner "" must name a subject`},
		"bad owner":           {"    owner: Alice\n    target: private\n", `owner "Alice" must name a subject`},
		"no target":           {"    owner: alice\n", "target is required"},
		"padded target":       {"    owner: alice\n    target: \" -5\"\n" + group(""), "no surrounding space"},
		"private with groups": {"    owner: alice\n    target: private\n" + group(""), `whose target is "private" lists no groups`},
		"group not listed":    {"    owner: alice\n    target: \"-6\"\n" + group(""), `target "-6" needs its group`},
		"no group listed":     {"    owner: alice\n    target: \"-5\"\n", `target "-5" needs its group`},
		"a second group": {"    owner: alice\n    target: \"-5\"\n" + group("") + "      - id: \"-6\"\n        name: other\n        members: operators\n",
			`target "-5" needs its group, and only it`},
		"empty topic":           {"    owner: alice\n    target: \"-5/\"\n" + group(""), `must be a group's id`},
		"empty group":           {"    owner: alice\n    target: \"/4\"\n" + group(""), `must be a group's id`},
		"nested topic":          {"    owner: alice\n    target: \"-5/4/2\"\n" + group(""), `must be a group's id`},
		"another topic":         {"    owner: alice\n    target: \"-5/4\"\n" + group(topic("4")+"          - id: \"9\"\n            name: t9\n"), `topic "9" is not the target`},
		"a topic, group target": {"    owner: alice\n    target: \"-5\"\n" + group(topic("4")), `topic "4" is not the target`},
	} {
		_, err := channelsConfig(t, head+c.body)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
	for name, body := range map[string]string{
		"private":       "    owner: alice\n    target: private\n",
		"a group":       "    owner: alice\n    target: \"-5\"\n" + group(""),
		"a topic":       "    owner: alice\n    target: \"-5/4\"\n" + group(""),
		"a named topic": "    owner: alice\n    target: \"-5/4\"\n" + group(topic("4")),
	} {
		_, err := channelsConfig(t, head+body)
		require.NoError(t, err, name)
	}
}

func TestAChannelSharesANameOnlyWithItsOwnProvider(t *testing.T) {
	cfg := func(name string) error {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+
			"providers:\n  - name: tg\n    kind: bot\n    credential_env: A\n  - name: other\n    kind: bot\n    credential_env: B\n"+
			"channels:\n  - id: 1\n    name: "+name+"\n    provider: tg\n    owner: alice\n    target: private\n")
		write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
		_, err := Load(filepath.Join(dir, "pao.yaml"))
		return err
	}
	require.NoError(t, cfg("tg"), "its own provider's name")
	require.NoError(t, cfg("me"))
	err := cfg("other")
	require.Error(t, err, "a sender bound under the name would be the channel's and the provider's at once")
	assert.Contains(t, err.Error(), `name "other" is a provider's, and the channel is carried on "tg"`)
}

func TestTheMessagePrefixIsOffByDefaultAndOneOfThree(t *testing.T) {
	load := func(node, profile string) (*Config, error) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+node)
		write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate+profile)
		return Load(filepath.Join(dir, "pao.yaml"))
	}
	cfg, err := load("", "")
	require.NoError(t, err)
	assert.Equal(t, core.PrefixOff, cfg.Orchestrator.MessagePrefix)
	assert.Empty(t, agentOn(t, cfg.Orchestrator, "").MessagePrefix, "an agent that says nothing takes the node's")
	cfg, err = load("message_prefix: channel\n", "message_prefix: name\n")
	require.NoError(t, err)
	assert.Equal(t, core.PrefixChannel, cfg.Orchestrator.MessagePrefix)
	assert.Equal(t, core.PrefixName, agentOn(t, cfg.Orchestrator, "message_prefix: name\n").MessagePrefix)
	_, err = load("message_prefix: loud\n", "")
	assert.ErrorContains(t, err, `message_prefix "loud" must be one of off, name, channel`)
	_, err = ParseProfile([]byte(agentProfile+"message_prefix: loud\n"), cfg.Orchestrator)
	assert.ErrorContains(t, err, `message_prefix "loud" must be one of off, name, channel`)
}

func TestTheNotifyLabelHasADefaultAndIsOneLine(t *testing.T) {
	load := func(node string) (*Config, error) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+node)
		write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
		return Load(filepath.Join(dir, "pao.yaml"))
	}
	cfg, err := load("")
	require.NoError(t, err)
	assert.Equal(t, "(automated-notification)", cfg.Orchestrator.NotifyLabel)
	cfg, err = load("notify_label: \"(pao)\"\n")
	require.NoError(t, err)
	assert.Equal(t, "(pao)", cfg.Orchestrator.NotifyLabel)
	cfg, err = load("notify_label: \"[automated-notification]\"\n")
	require.NoError(t, err)
	assert.Equal(t, "[automated-notification]", cfg.Orchestrator.NotifyLabel, "a label set explicitly is kept as written, square brackets and all")
	for _, bad := range []string{`"a\nb"`, `" padded"`, strings.Repeat("x", MaxNotifyLabel+1)} {
		_, err = load("notify_label: " + bad + "\n")
		assert.ErrorContains(t, err, "notify_label must be one line", bad)
	}
	_, err = load("notify_label: " + strings.Repeat("x", MaxNotifyLabel) + "\n")
	assert.NoError(t, err, "the longest allowed")
}

func TestUnattendedTagsAreNoneUnlessListedAndMustBeTags(t *testing.T) {
	load := func(node string) (*Config, error) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+node)
		write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
		return Load(filepath.Join(dir, "pao.yaml"))
	}
	cfg, err := load("")
	require.NoError(t, err)
	assert.Empty(t, cfg.Orchestrator.UnattendedTags, "off by default")
	cfg, err = load("unattended_tags: [ha, doc-sweep]\n")
	require.NoError(t, err)
	assert.Equal(t, []string{"ha", "doc-sweep"}, cfg.Orchestrator.UnattendedTags)
	for _, bad := range []string{"[Ha]", `["two words"]`, `[""]`} {
		_, err = load("unattended_tags: " + bad + "\n")
		assert.ErrorContains(t, err, "unattended_tags: tag", bad)
	}
}

func TestDangerGroupsMergeOntoTheShippedOnesByName(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pao.yaml"), `node: n
profiles_dir: p
state_dir: s
token_env: T
gate:
  groups:
    privilege: {}
    power:
      level: yellow
      commands: [reboot]
    git-push:
      level: red
      description: Rewrites a branch others may have built on.
      flagged:
        - command: git
          flags: [[--force, -f]]
`)
	cfg, err := Load(filepath.Join(dir, "pao.yaml"))
	require.NoError(t, err)
	got := map[string]gate.Group{}
	for _, g := range cfg.Orchestrator.Gate.DangerGroups() {
		got[g.Name] = g
	}
	assert.Equal(t, gate.Group{Name: "privilege"}, got["privilege"], "emptied by naming it")
	assert.Equal(t, gate.Group{Name: "power", Level: gate.Yellow, Commands: []string{"reboot"}}, got["power"])
	assert.Equal(t, gate.Group{Name: "git-push", Level: gate.Red, Description: "Rewrites a branch others may have built on.", Flagged: []gate.Flagged{{Command: "git", Flags: [][]string{{"--force", "-f"}}}}}, got["git-push"])
	for _, shipped := range gate.ShippedGroups() {
		if shipped.Name != "privilege" && shipped.Name != "power" {
			assert.Equal(t, shipped, got[shipped.Name], "untouched: %s", shipped.Name)
		}
	}
}

// An 0.11.0 node's gate.levels and gate.auto_floor still classify what they
// named, on top of every shipped group: the node comes up no lower.
func TestTheOlderSettingsStillClassify(t *testing.T) {
	g := Gate{
		AutoFloor: LevelSet{Tools: []string{"WebSearch"}, Commands: []string{"curl"}},
		Levels:    Levels{Yellow: LevelSet{Tools: []string{"pao.notes__*"}, Commands: []string{"make"}}, Red: LevelSet{Commands: []string{"terraform"}}},
	}
	got := g.DangerGroups()
	assert.Equal(t, gate.ShippedGroups(), got[:len(gate.ShippedGroups())], "every shipped group, as shipped")
	assert.Equal(t, []gate.Group{
		{Name: "gate.auto_floor", Level: gate.Red, Description: "Named dangerous by the node's older auto_floor setting.", Tools: []string{"WebSearch"}, Commands: []string{"curl"}},
		{Name: "gate.levels.red", Level: gate.Red, Description: "Named dangerous by the node's older levels.red setting.", Commands: []string{"terraform"}},
		{Name: "gate.levels.yellow", Level: gate.Yellow, Tools: []string{"pao.notes__*"}, Commands: []string{"make"}},
	}, got[len(gate.ShippedGroups()):])
	assert.Equal(t, gate.ShippedGroups(), Gate{}.DangerGroups(), "a node that sets nothing has the shipped groups")
}

func TestTaskSettingsDefaultsAndMinimums(t *testing.T) {
	path := setup(t, map[string]string{"a.yaml": ccTemplate})
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, 30*time.Minute, cfg.Orchestrator.Tasks.UnresponsiveAfter)
	assert.Equal(t, 3, cfg.Orchestrator.Tasks.MaxAttempts)
	assert.Equal(t, 15*time.Minute, cfg.Orchestrator.Tasks.WaitWarnAfter)

	base := "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"
	write(t, path, base+"tasks:\n  unresponsive_after: 1m\n  wait_warn_after: 5m\n  max_attempts: 1\n")
	cfg, err = Load(path)
	require.NoError(t, err)
	assert.Equal(t, time.Minute, cfg.Orchestrator.Tasks.UnresponsiveAfter)
	assert.Equal(t, 1, cfg.Orchestrator.Tasks.MaxAttempts)
	assert.Equal(t, 5*time.Minute, cfg.Orchestrator.Tasks.WaitWarnAfter)
	for _, bad := range []string{"0", "-1"} {
		write(t, path, base+"tasks:\n  max_attempts: "+bad+"\n")
		_, err = Load(path)
		require.ErrorContains(t, err, "tasks.max_attempts")
	}

	for _, bad := range []string{"59s", "-5m"} {
		write(t, path, base+"tasks:\n  unresponsive_after: "+bad+"\n")
		_, err = Load(path)
		require.Error(t, err, bad)
		assert.Contains(t, err.Error(), "tasks.unresponsive_after must be at least 1m")
	}
}

func TestRemovedMeshSettingsAreRefused(t *testing.T) {
	for _, key := range []string{"mesh_file", "mesh_key", "mesh_listen"} {
		_, err := channelsConfig(t, key+": obsolete\n")
		require.ErrorContains(t, err, key)
	}
}

func TestSelfUpdateIsOffByDefault(t *testing.T) {
	cfg, err := accountsConfig(t, "", "")
	require.NoError(t, err)
	assert.Equal(t, SelfUpdate{Every: DefaultSelfUpdateEvery}, cfg.Orchestrator.SelfUpdate)
}

func TestSelfUpdateIsLoaded(t *testing.T) {
	cfg, err := accountsConfig(t, "self_update:\n  auto: true\n  every: 1h\n  pin: pao-v0.35.0\n", "")
	require.NoError(t, err)
	assert.Equal(t, SelfUpdate{Auto: true, Every: time.Hour, Pin: "pao-v0.35.0"}, cfg.Orchestrator.SelfUpdate)
}

func TestSelfUpdateRejects(t *testing.T) {
	for name, c := range map[string]struct{ orch, want string }{
		"too often":      {"self_update:\n  every: 1m\n", "self_update.every must be at least 5m0s"},
		"negative":       {"self_update:\n  every: -1h\n", "self_update.every must be at least"},
		"pin not a tag":  {"self_update:\n  pin: latest\n", `self_update.pin "latest" is not a pao release tag`},
		"pin unprefixed": {"self_update:\n  pin: v0.35.0\n", "is not a pao release tag"},
		"unknown key":    {"self_update:\n  channel: beta\n", "channel"},
	} {
		_, err := accountsConfig(t, c.orch, "")
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
}

func TestLogsSettings(t *testing.T) {
	assert.Equal(t, int64(10<<20), Logs{}.MaxSize())
	assert.Equal(t, 5, Logs{}.Kept())
	path := filepath.Join(t.TempDir(), "pao.yaml")
	const base = "node: n\nprofiles_dir: p\nstate_dir: s\ntoken_env: T\nlogs:\n"
	write(t, path, base+"  max_size_mb: 4\n  keep: 3\n")
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, 4, cfg.Orchestrator.Logs.MaxSizeMB)
	assert.Equal(t, 3, cfg.Orchestrator.Logs.Keep)
	for _, key := range []string{"max_size_mb", "keep"} {
		write(t, path, base+"  "+key+": -1\n")
		_, err = Load(path)
		require.ErrorContains(t, err, "logs")
	}
}

func TestOperatorSessionTTL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pao.yaml")
	const prefix = "node: n\nprofiles_dir: p\nstate_dir: s\ntoken_env: T\nui:\n  operator_session_ttl: "
	write(t, path, prefix+"45m\n")
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, 45*time.Minute, cfg.Orchestrator.UI.OperatorSessionTTL)
	write(t, path, prefix+"-1s\n")
	_, err = Load(path)
	require.ErrorContains(t, err, "ui.operator_session_ttl")
}

func TestUserSurfaceSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pao.yaml")
	const prefix = "node: n\nprofiles_dir: p\nstate_dir: s\ntoken_env: T\nui:\n"
	load := func(ui string) (*Config, error) {
		write(t, path, prefix+ui)
		return Load(path)
	}

	_, stale := load("  user_listen: 127.0.0.1:7745\n  user_behind_proxy: true\n")
	require.ErrorContains(t, stale, "replace ui.user_behind_proxy with ui.user_trusted_proxies")
	cfg, err := load("  user_listen: 127.0.0.1:7745\n")
	require.NoError(t, err)
	ui := cfg.Orchestrator.UI
	assert.Equal(t, "127.0.0.1:7745", ui.UserListen)
	assert.Equal(t, DefaultUserCodeTTL, ui.UserCodeTTL)
	assert.Equal(t, DefaultUserSessionTTL, ui.UserSessionTTL)

	cfg, err = load("  user_origins: [https://ui.example:8443]\n  user_listen: 0.0.0.0:7745\n  user_trusted_proxies: [192.0.2.1, 203.0.113.0/24]\n  user_client_header: CF-Connecting-IP\n  user_code_ttl: 5m\n  user_session_ttl: 1h\n")
	require.NoError(t, err)
	ui = cfg.Orchestrator.UI
	require.Len(t, ui.UserProxyPrefixes, 2)
	assert.Equal(t, "192.0.2.1/32", ui.UserProxyPrefixes[0].String())
	assert.Equal(t, "CF-Connecting-IP", ui.UserClientHeader)
	assert.Equal(t, 5*time.Minute, ui.UserCodeTTL)
	assert.Equal(t, time.Hour, ui.UserSessionTTL)

	for _, c := range []struct{ ui, want string }{
		// a public address needs a proxy in front of it
		{"  user_listen: 0.0.0.0:7745\n", "set ui.user_trusted_proxies"},
		{"  user_listen: 192.0.2.1:7745\n", "set ui.user_trusted_proxies"},
		{"  user_listen: localhost:7745\n  user_origins: [https://ui.example/path]\n", "ui.user_origins"},
		{"  user_listen: localhost:7745\n  user_origins: [https://ui.example, https://ui.example]\n", "duplicate origin"},
		{"  user_listen: localhost:7745\n  user_trusted_proxies: ['::ffff:0:0/80']\n", "at least 96 bits"},
		// the client's address header is named with the proxy, and only then
		{"  user_listen: 0.0.0.0:7745\n  user_trusted_proxies: [bad]\n", "must be an IP or CIDR"},
		{"  user_listen: 127.0.0.1:7745\n  user_client_header: X-Real-IP\n", "requires ui.user_trusted_proxies"},
		{"  user_listen: 0.0.0.0:7745\n  user_trusted_proxies: [192.0.2.1, 203.0.113.0/24]\n  user_client_header: \"a b\"\n", "is not a header name"},
		{"  user_trusted_proxies: [192.0.2.1, 203.0.113.0/24]\n", "need ui.user_listen"},
		{"  user_listen: 127.0.0.1:7744\n", "must not be the listen address"},
		{"  user_listen: localhost:7744\n", "must not be the listen address"},
		{"  user_listen: 0.0.0.0:7744\n  user_trusted_proxies: [192.0.2.1, 203.0.113.0/24]\n  user_client_header: X-Real-IP\n", "must not be the listen address"},
		{"  user_listen: nowhere\n", "ui.user_listen"},
		{"  user_listen: 127.0.0.1:7745\n  user_code_ttl: 10ms\n", "ui.user_code_ttl"},
		{"  user_listen: 127.0.0.1:7745\n  user_session_ttl: -1s\n", "ui.user_session_ttl"},
	} {
		_, err := load(c.ui)
		require.ErrorContains(t, err, c.want, c.ui)
	}
}

func TestUserOriginSyntax(t *testing.T) {
	for raw, want := range map[string]string{
		"https://UI.example":         "https://ui.example",
		"https://ui.example:443":     "https://ui.example",
		"http://ui.example:80":       "http://ui.example",
		"https://[::ffff:192.0.2.1]": "https://[::ffff:c000:201]",
		"https://[2001:DB8::1]":      "https://[2001:db8::1]",
	} {
		ui := UI{UserListen: "127.0.0.1:7745", UserOrigins: []string{raw}}
		assert.Contains(t, ui.check("127.0.0.1:7744"), `ui.user_origins: replace "`+raw+`" with "`+want+`"`)
	}
	for _, raw := range []string{"https://ui.example.", "https://[::ffff:c000:201]"} {
		ui := UI{UserListen: "127.0.0.1:7745", UserOrigins: []string{raw}}
		assert.Empty(t, ui.check("127.0.0.1:7744"), raw)
	}
	for _, raw := range []string{"http://ui.example", "https://[2001:db8::1]:8443", "https://192.0.2.1"} {
		assert.True(t, validUserOrigin(raw), raw)
	}
	for _, raw := range []string{"", "null", "ui.example", "ftp://ui.example", "https://", "https://:443", "https://*.example", "https://user@ui.example", "https://ui.example/", "https://ui.example?", "https://ui.example#", "https://ui.example:", "https://ui.example:65536", "https://[bad]"} {
		assert.False(t, validUserOrigin(raw), raw)
	}
}
