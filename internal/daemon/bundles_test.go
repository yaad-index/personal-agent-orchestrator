package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

type people struct {
	subs []identity.Subject
	err  error
}

func (p people) Subjects() ([]identity.Subject, error) { return p.subs, p.err }

func bundlesByName(t *testing.T, o config.Orchestrator, gs *grants.Store, ids subjectLister) map[string]apitypes.BundleJSON {
	t.Helper()
	list, err := compiledBackends().bundlesOf(fixed(o), registry.New(), nil, gs, ids, nil)(context.Background())
	require.NoError(t, err)
	by := map[string]apitypes.BundleJSON{}
	for _, b := range list {
		by[b.Name] = b
	}
	return by
}

func TestATagSaysWhereEachOfItsToolsComesFromAndHowItIsRead(t *testing.T) {
	o := config.Orchestrator{
		MCPUpstreams: []config.MCPUpstream{{Name: "books", Tools: map[string]config.UpstreamTool{
			"search": {Risk: gate.RiskRead},
			"mark":   {},
		}}},
		Tags: map[string]config.Bundle{
			"books": {Tools: []string{"books__search", "books__mark"}},
			"ops":   {Tools: []string{action.ExecTool}},
			"lab":   {Exec: &action.Scope{Hosts: []string{"deploy@web1"}}},
		},
	}
	by := bundlesByName(t, o, nil, nil)
	assert.Equal(t, []apitypes.ToolInfoJSON{
		{Name: "books__search", Server: "books", Risk: "read"},
		{Name: "books__mark", Server: "books"},
	}, by["books"].ToolInfo, "in the order of its tools; unclassified has no risk")
	assert.Equal(t, []apitypes.ToolInfoJSON{{Name: action.ExecTool, Command: true}}, by["ops"].ToolInfo)
	assert.Equal(t, []apitypes.ToolInfoJSON{{Name: action.ExecTool, Command: true}}, by["lab"].ToolInfo, "a tag with an exec block carries the exec tool")
}

func TestATagListsItsSkillsAsTheNodesSourceDescribesThem(t *testing.T) {
	o := config.Orchestrator{
		Skills: skillDir(t, "shelve"),
		Tags:   map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}, "plain": {}},
	}
	by := bundlesByName(t, o, nil, nil)
	assert.Equal(t, []apitypes.SkillRefJSON{{Name: "shelve", Description: "about shelve"}, {Name: "lights", Missing: true}}, by["books"].Skills)
	assert.Empty(t, by["books"].SkillsError)
	assert.Equal(t, []apitypes.SkillRefJSON{}, by["plain"].Skills)
	assert.Empty(t, by["plain"].SkillsError, "a tag with no skills is not told the source's state")

	broken := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(broken, "index.yaml"), []byte("skills: [{name: Bad}]\n"), 0o600))
	o.Skills = broken
	by = bundlesByName(t, o, nil, nil)
	assert.Equal(t, []apitypes.SkillRefJSON{{Name: "shelve"}, {Name: "lights"}}, by["books"].Skills, "with the index unread, no name is called missing")
	assert.Contains(t, by["books"].SkillsError, broken)

	o.Skills = ""
	by = bundlesByName(t, o, nil, nil)
	assert.Equal(t, []apitypes.SkillRefJSON{{Name: "shelve", Missing: true}, {Name: "lights", Missing: true}}, by["books"].Skills)
	assert.Contains(t, by["books"].SkillsError, "keeps no skills source")
}

func TestATagListsTheFoldersItMountsAndTheirModes(t *testing.T) {
	o := config.Orchestrator{Tags: map[string]config.Bundle{
		"shelf": {Mounts: []config.TagMount{
			{Folder: "/srv/books", Mode: config.MountReadWrite, Memory: "memory"},
			{Folder: "/srv/maps", Mode: config.MountReadOnly},
			{Folder: "/srv/notes", Mode: config.MountReadWrite, Concurrent: true},
		}},
		"plain": {},
	}}
	by := bundlesByName(t, o, nil, nil)
	assert.Equal(t, []apitypes.MountJSON{
		{Folder: "/srv/books", Mode: "rw", At: "books", Memory: "books/memory"},
		{Folder: "/srv/maps", Mode: "ro", At: "maps"},
		{Folder: "/srv/notes", Mode: "rw", Concurrent: true, At: "notes"},
	}, by["shelf"].Mounts, "a tag whose only grant is mounts still shows them, in the configuration's order")
	assert.Empty(t, by["shelf"].Tools)
	assert.Equal(t, []apitypes.MountJSON{}, by["plain"].Mounts, "no mounts is an empty list, not null")

	raw, err := json.Marshal(by["plain"])
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"mounts":[]`)
	raw, err = json.Marshal(by["shelf"].Mounts)
	require.NoError(t, err)
	assert.Equal(t, `[{"folder":"/srv/books","mode":"rw","at":"books","memory":"books/memory"},{"folder":"/srv/maps","mode":"ro","at":"maps"},{"folder":"/srv/notes","mode":"rw","concurrent":true,"at":"notes"}]`, string(raw),
		"where in each home it goes, and the memory folder there, only where the mount holds one (ADR-0116, ADR-0121)")
}

func TestATagSaysWhoReachesItWhoCarriesItAndWhetherItRunsUnattended(t *testing.T) {
	gs, err := grants.Open(filepath.Join(t.TempDir(), "grants.json"))
	require.NoError(t, err)
	for _, g := range []access.Grant{
		{Subject: access.Operator, Kind: access.ResourceAgent, Tag: "books"},
		{Subject: access.Agent("scout"), Kind: access.ResourceAgent, Tag: "books"},
		{Subject: access.Agent("bot"), Kind: access.ResourceAgent, Tag: "books"},
		{Subject: access.Agent("helper"), Kind: access.ResourceAgent, Name: "scout"},
	} {
		_, err := gs.Add(g)
		require.NoError(t, err)
	}
	ids := people{subs: []identity.Subject{{Name: "bob", Tags: []string{"books"}}, {Name: "alice", Tags: []string{"books", "home"}}}}
	o := config.Orchestrator{UnattendedTags: []string{"books"}, Tags: map[string]config.Bundle{"books": {}, "home": {}}}

	by := bundlesByName(t, o, gs, ids)
	assert.Equal(t, []apitypes.TagGrantJSON{{Subject: "agent:bot", Kind: "agent"}, {Subject: "agent:scout", Kind: "agent"}}, by["books"].Granted, "by subject; the operator's own grants are not listed: it holds every tag")
	assert.Equal(t, []string{"alice", "bob"}, by["books"].Users)
	assert.Equal(t, []string{"alice"}, by["home"].Users)
	assert.True(t, by["books"].Unattended)
	assert.False(t, by["home"].Unattended)
	assert.Equal(t, []apitypes.TagGrantJSON{}, by["home"].Granted)

	by = bundlesByName(t, o, gs, people{err: errors.New("no store")})
	assert.Equal(t, []string{}, by["books"].Users, "people that cannot be read leave the rest shown")
	assert.Len(t, by["books"].Granted, 2)
}

func TestATagWithAnExecBlockShowsItsHostsAndRules(t *testing.T) {
	o := config.Orchestrator{Tags: map[string]config.Bundle{
		"lab":  {Exec: &action.Scope{Hosts: []string{"deploy@web1", "deploy@web2"}, Allow: []action.Allow{{Binary: "uptime"}}, Deny: []action.Deny{{Binary: "reboot"}}}},
		"bare": {Exec: &action.Scope{Hosts: []string{"deploy@web1"}}},
		"ops":  {Tools: []string{action.ExecTool}},
	}}
	by := bundlesByName(t, o, nil, nil)
	assert.Equal(t, &apitypes.ExecJSON{Hosts: []string{"deploy@web1", "deploy@web2"}, Allow: []action.Allow{{Binary: "uptime"}}, Deny: []action.Deny{{Binary: "reboot"}}}, by["lab"].Exec)
	assert.Equal(t, &apitypes.ExecJSON{Hosts: []string{"deploy@web1"}, Allow: []action.Allow{}, Deny: []action.Deny{}}, by["bare"].Exec, "empty lists, never null")
	assert.Nil(t, by["ops"].Exec, "listing the tool names no host")
	b, err := json.Marshal(by["lab"].Exec)
	require.NoError(t, err)
	assert.JSONEq(t, `{"hosts":["deploy@web1","deploy@web2"],"allow":[{"binary":"uptime"}],"deny":[{"binary":"reboot"}]}`, string(b))
}

func TestATagsGroupsAreListedWithTheirLevelDescriptionAndMembers(t *testing.T) {
	o := config.Orchestrator{Tags: map[string]config.Bundle{
		"ha": {Tools: []string{"ha__TurnOff", "ha__TurnOn"}, Groups: map[string]config.DangerGroup{
			"lights": {Level: "yellow", Tools: []string{"ha__TurnOn"}},
			"fridge": {Level: "red", Description: "Turns the fridge off.", Matches: []config.ToolMatch{{Tool: "ha__TurnOff", Match: "fridge"}},
				Commands: []string{"reboot"}, Flagged: []config.FlaggedCommand{{Command: "rm", Flags: [][]string{{"-r", "-R"}, {"-f"}}}}},
		}},
		"plain": {},
	}}
	by := bundlesByName(t, o, nil, nil)
	assert.Equal(t, []apitypes.TagGroupJSON{
		{Name: "fridge", Level: "red", Description: "Turns the fridge off.", Tools: []string{},
			Matches: []apitypes.ToolMatchJSON{{Tool: "ha__TurnOff", Match: "fridge"}}, Commands: []string{"reboot", "rm -r -f"}},
		{Name: "lights", Level: "yellow", Tools: []string{"ha__TurnOn"}, Matches: []apitypes.ToolMatchJSON{}, Commands: []string{}},
	}, by["ha"].Groups, "by name; a flagged program spelled with its options")
	b, err := json.Marshal(by["plain"])
	require.NoError(t, err)
	assert.Contains(t, string(b), `"groups":[]`, "none is an empty list, never null")
}

func TestTagBundlesExposeOnlyAssignedSecretNames(t *testing.T) {
	t.Setenv("BUNDLE_TEST_KEY", "environment-marker")
	path := filepath.Join(t.TempDir(), "file-source")
	require.NoError(t, os.WriteFile(path, []byte("file-marker"), 0600))
	o := config.Orchestrator{
		Tags: map[string]config.Bundle{"reports": {}, "plain": {}},
		Secrets: []config.Secret{
			{Name: "write", Env: "BUNDLE_TEST_KEY", Tags: []string{"reports", "reports"}},
			{Name: "read", File: path, Tags: []string{"reports", "shared"}},
			{Name: "unassigned", Env: "UNASSIGNED"},
		},
	}
	by := bundlesByName(t, o, nil, nil)
	require.Equal(t, []string{"read", "write"}, by["reports"].SecretNames)
	require.Equal(t, []string{"read"}, by["shared"].SecretNames)
	require.Contains(t, by, "plain")
	assert.Empty(t, by["plain"].SecretNames)
	data, err := json.Marshal(by)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"secret_names":["read","write"]`)
	for _, excluded := range []string{"environment-marker", "BUNDLE_TEST_KEY", "file-marker", "file-source", "unassigned", "UNASSIGNED"} {
		assert.NotContains(t, string(data), excluded)
	}
}

func TestTagEnvironmentNamesAreSeparateFromSecrets(t *testing.T) {
	by := bundlesByName(t, config.Orchestrator{
		Tags: map[string]config.Bundle{
			"reports": {Env: map[string]string{"REGION": "region-marker", "FORMAT": "format-marker"}},
			"plain":   {},
		},
		Secrets: []config.Secret{{Name: "read", Env: "SECRET_SOURCE", Tags: []string{"reports"}}},
	}, nil, nil)
	assert.Empty(t, by["plain"].EnvNames)
	data, err := json.Marshal(by["reports"])
	require.NoError(t, err)
	assert.Contains(t, string(data), `"env_names":["FORMAT","REGION"]`)
	assert.Contains(t, string(data), `"secret_names":["read"]`)
	for _, excluded := range []string{"region-marker", "format-marker", "SECRET_SOURCE"} {
		assert.NotContains(t, string(data), excluded)
	}
}

func TestATagShowsItsNonToolGrants(t *testing.T) {
	o := config.Orchestrator{
		Tags: map[string]config.Bundle{
			"forge": {
				SSH:         []config.SSHHost{{Host: "git.example:2222", Key: "git"}, {Host: "build.example", Key: "build"}},
				LaunchTools: []string{"WebFetch"},
				Mode:        core.ModeAuto,
				Sandbox:     "workspace-write",
				Loopback:    true,
				TaskAdmin:   true,
				Node:        config.NodeAdminTag,
			},
			"plain": {},
		},
		Secrets: []config.Secret{
			{Name: "token", Env: "SOURCE_TOKEN", Tags: []string{"forge"}, Inject: &config.SecretInject{Hosts: []string{"api.example"}, Env: "API_TOKEN"}},
			{Name: "key", Env: "SOURCE_KEY", Tags: []string{"forge", "forge"}},
		},
	}
	by := bundlesByName(t, o, nil, nil)
	f := by["forge"]
	assert.Equal(t, []apitypes.SSHHostJSON{{Host: "git.example:2222", Key: "git"}, {Host: "build.example", Key: "build"}}, f.SSH, "each host with its key's name")
	assert.Equal(t, []string{"WebFetch"}, f.LaunchTools)
	assert.Equal(t, "auto", f.Mode)
	assert.Equal(t, "workspace-write", f.Sandbox)
	assert.True(t, f.Loopback)
	assert.True(t, f.TaskAdmin)
	assert.Equal(t, config.NodeAdminTag, f.Node)
	assert.True(t, f.AdminOnly)
	assert.Equal(t, []apitypes.SecretGrantJSON{{Name: "key"}, {Name: "token", InjectHosts: []string{"api.example"}, InjectEnv: "API_TOKEN"}}, f.Secrets,
		"by name, once each, with where an injected one goes")

	raw, err := json.Marshal(by["plain"])
	require.NoError(t, err)
	for _, empty := range []string{`"ssh":[]`, `"launch_tools":[]`, `"secrets":[]`} {
		assert.Contains(t, string(raw), empty, "none is an empty list, never null")
	}
	for _, absent := range []string{`"mode"`, `"sandbox"`, `"loopback"`, `"task_admin"`, `"node"`, `"admin_only"`} {
		assert.NotContains(t, string(raw), absent)
	}
	raw, err = json.Marshal(f)
	require.NoError(t, err)
	for _, source := range []string{"SOURCE_TOKEN", "SOURCE_KEY"} {
		assert.NotContains(t, string(raw), source, "where the node reads a secret is never shown")
	}
}

// TestEveryBundleFieldIsShownOnTheTag keeps the tag view complete as the
// Bundle schema grows: a new field fails here until the view carries it.
func TestEveryBundleFieldIsShownOnTheTag(t *testing.T) {
	shown := map[string]string{
		"Env":         "env_names",
		"Tools":       "tools, tool_info",
		"Exec":        "exec",
		"Policy":      "refused at load, so never carried",
		"Groups":      "groups",
		"Skills":      "skills",
		"TaskAdmin":   "task_admin",
		"Node":        "node",
		"AdminOnly":   "admin_only",
		"Hooks":       "hooks",
		"Mode":        "mode",
		"SSH":         "ssh",
		"Mounts":      "mounts",
		"LaunchTools": "launch_tools",
		"Sandbox":     "sandbox",
		"Loopback":    "loopback",
		"Requires":    "requires, required_by",
	}
	ty := reflect.TypeFor[config.Bundle]()
	for i := range ty.NumField() {
		_, ok := shown[ty.Field(i).Name]
		assert.True(t, ok, "config.Bundle.%s is not shown on the tag: add it to BundleJSON and the tag dialog", ty.Field(i).Name)
	}
}

func TestNodeLogHookIsShownAsAdminOnly(t *testing.T) {
	o := config.Orchestrator{Tags: map[string]config.Bundle{
		"watch": {Hooks: config.TagHooks{Logs: &config.LogHook{Level: "warn", Scope: "node"}}},
	}}
	b := bundlesByName(t, o, nil, nil)["watch"]
	assert.True(t, b.AdminOnly)
	assert.Equal(t, []string{"Logs · node · warn and above"}, b.Hooks)
}
