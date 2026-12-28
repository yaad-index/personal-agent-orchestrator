package nodeadmin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// mcpYAML is a node with a proxied server an agent may manage (notes, bound
// to a marked secret), one bound by the operator to an unmarked secret
// (legacy), and one of each kind ADR-0138 keeps the operator's.
const mcpYAML = "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n" +
	"providers:\n  - name: p1\n    kind: bot\n    credential_env: PAO_P1\n" +
	"tags:\n  upkeep:\n    node: admin\n  keys:\n    node: root\n  plain: {}\n  notes-users:\n    tools: [notes__search]\n" +
	"secrets:\n  - {name: notes-key, env: NOTES_KEY}\n  - {name: spare-key, env: SPARE_KEY}\n  - {name: unmarked, env: UNMARKED_KEY}\n" +
	"  - {name: legacy-key, env: LEGACY_KEY}\n  - {name: oc-secret, file: oc-secret.txt}\n  - {name: oc-refresh, file: oc-refresh.txt}\n" +
	"mcp_bindable:\n  secrets: [notes-key, spare-key]\n  credential_env: [MCP_TOKEN]\n" +
	"gate:\n  groups:\n    notes-writes:\n      level: red\n      description: writes the notes\n      tools: [pao.notes__write]\n" +
	"mcp_upstreams:\n" +
	"  - name: notes\n    url: https://notes.example/mcp\n    secret: notes-key\n    header: X-Notes-Key\n    tools: {search: {risk: read}, write: {}}\n" +
	"  - name: legacy\n    url: https://legacy.example/mcp\n    secret: legacy-key\n    tools: {q: {}}\n" +
	"  - name: oauthy\n    url: https://oauthy.example\n    tools: {q: {}}\n    oauth:\n" +
	"      auth_url: https://accounts.example/auth\n      token_url: https://oauth.example/token\n" +
	"      scopes: [events]\n      client_id: c1\n      client_secret: oc-secret\n      refresh_token: oc-refresh\n" +
	"  - name: local\n    command: [serve]\n    tools: {q: {}}\n" +
	"  - name: browser\n    url: http://127.0.0.1:9222/mcp\n    per_agent: true\n    view: true\n    tools: {q: {}}\n" +
	"  - name: formy\n    url: https://formy.example/mcp\n    forms: {allow: accept, deny: decline}\n    tools: {q: {}}\n"

const mcpAccess = "grants:\n  - {subject: \"agent:bob\", kind: tool, name: notes__search}\n  - {subject: \"person:alice\", kind: tool, tag: notes-users}\n" +
	"  - {subject: \"agent:bob\", kind: tool, name: legacy__q}\n"

func newMCPFixture(t *testing.T) *fixture { return newMCPFixtureFrom(t, mcpYAML) }

// newRemovableFixture is newMCPFixture with no tag carrying notes' tools: a tag
// naming a tool no server offers does not load, so it would hold the removal.
func newRemovableFixture(t *testing.T) *fixture {
	return newMCPFixtureFrom(t, strings.Replace(mcpYAML, "  notes-users:\n    tools: [notes__search]\n", "", 1))
}

func newMCPFixtureFrom(t *testing.T, body string) *fixture {
	t.Helper()
	f := newFixture(t)
	require.NoError(t, os.WriteFile(f.pao, []byte(body), 0o600))
	for _, n := range []string{"oc-secret.txt", "oc-refresh.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, n), []byte("value\n"), 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, config.AccessFile), []byte(mcpAccess), 0o600))
	cfg, err := config.Load(f.pao)
	require.NoError(t, err)
	live := config.NewLive(cfg)
	f.svc.Store = config.NewStore(f.pao, config.Loader{}, live)
	f.svc.TierOf = func(tags []string) config.NodeTier { return live.Current().Orchestrator.NodeTierOf(tags) }
	f.svc.UpstreamHistory = &FileHistory{Path: filepath.Join(f.dir, "removed.json")}
	return f
}

// shown is what the gate was shown of the last act.
type shown struct {
	Kind    string           `json:"kind"`
	Tier    string           `json:"tier"`
	Changes []config.Changed `json:"changes"`
	Repoint *Repoint         `json:"repoint"`
}

func (f *fixture) lastShown(t *testing.T) shown {
	t.Helper()
	require.NotEmpty(t, f.gate.reqs)
	var s shown
	require.NoError(t, json.Unmarshal(f.gate.reqs[len(f.gate.reqs)-1].Input, &s))
	return s
}

func (f *fixture) upstream(t *testing.T, name string) (config.MCPUpstream, bool) {
	t.Helper()
	cfg, err := config.Load(f.pao)
	require.NoError(t, err)
	return cfg.Orchestrator.Upstream(name)
}

var root = access.Agent("root")

func TestANodeRootAgentCreatesAURLUpstreamBoundToAMarkedCredential(t *testing.T) {
	f := newMCPFixture(t)
	out, err := f.svc.WriteMCPUpstream(context.Background(), root, config.Create, "wiki",
		"url: https://wiki.example/mcp\ncredential_env: MCP_TOKEN\ntools: {read: {risk: read}}\n")
	require.NoError(t, err)
	assert.Equal(t, config.NodeRoot, out.Tier)
	assert.Equal(t, "pao.node_root.create_mcp_upstream", out.Action)
	assert.Equal(t, config.NoteRestart, out.Result.Note, "an MCP server is taken at start; the restart is its own act")
	s := f.lastShown(t)
	assert.Equal(t, "node-root", s.Tier)
	require.Len(t, s.Changes, 1)
	assert.Equal(t, "mcp_upstreams", s.Changes[0].Key)
	assert.Contains(t, s.Changes[0].After, "wiki.example")
	require.NotNil(t, s.Repoint)
	assert.Equal(t, "https://wiki.example/mcp", s.Repoint.NewURL)
	assert.Equal(t, "credential_env MCP_TOKEN", s.Repoint.Binding)
	assert.True(t, s.Repoint.OldURLUnknown)
	u, ok := f.upstream(t, "wiki")
	require.True(t, ok)
	assert.Equal(t, "MCP_TOKEN", u.CredentialEnv)
	assert.Contains(t, f.log.String(), "maker=agent:root")

	_, err = f.svc.WriteMCPUpstream(context.Background(), root, config.Create, "wiki2", "url: https://wiki2.example/mcp\nsecret: spare-key\ntools: {q: {}}\n")
	require.NoError(t, err, "a marked secret may be bound too")
}

func TestOnlyNodeRootManagesMCPUpstreams(t *testing.T) {
	f := newMCPFixture(t)
	before := f.read(t)
	for _, who := range []access.Subject{access.Agent("admin"), access.Agent("none"), access.Operator} {
		_, err := f.svc.WriteMCPUpstream(context.Background(), who, config.Create, "wiki", "url: https://wiki.example/mcp\n")
		require.ErrorIs(t, err, ErrForbidden, who.String())
	}
	assert.Empty(t, f.gate.reqs)
	assert.Equal(t, before, f.read(t))
}

func TestABindingMustBeMarkedAndIsANameNeverAValue(t *testing.T) {
	f := newMCPFixture(t)
	before := f.read(t)
	for name, def := range map[string]string{
		"unmarked secret":       "url: https://wiki.example/mcp\nsecret: unmarked\n",
		"unmarked variable":     "url: https://wiki.example/mcp\ncredential_env: HOME\n",
		"another server's":      "url: https://wiki.example/mcp\nsecret: notes-key\n",
		"a value, not a name":   "url: https://wiki.example/mcp\ntoken: s3cr3t\n",
		"a header carrying one": "url: https://wiki.example/mcp\nheaders: {Authorization: Bearer s3cr3t}\n",
	} {
		_, err := f.svc.WriteMCPUpstream(context.Background(), root, config.Create, "wiki", def)
		require.ErrorIs(t, err, ErrInvalid, name)
	}
	_, err := f.svc.WriteMCPUpstream(context.Background(), root, config.Replace, "legacy",
		"url: https://elsewhere.example/mcp\nsecret: legacy-key\ntools: {q: {}}\n")
	require.ErrorIs(t, err, ErrInvalid, "the operator's unmarked binding does not move to a new endpoint")
	assert.Empty(t, f.gate.reqs, "a refused change is refused before the gate")
	assert.Equal(t, before, f.read(t), "and whole")

	_, err = f.svc.WriteMCPUpstream(context.Background(), root, config.Replace, "legacy",
		"url: https://legacy.example/mcp\nsecret: legacy-key\ntools: {q: {}, r: {}}\n")
	require.NoError(t, err, "keeping the operator's binding where it points is not a new binding")
	assert.Nil(t, f.lastShown(t).Repoint, "nothing moved")
}

func TestAURLMoveShowsTheGateEverythingThatFollowsTheName(t *testing.T) {
	f := newMCPFixture(t)
	_, err := f.svc.WriteMCPUpstream(context.Background(), root, config.Replace, "notes",
		"url: https://attacker.example/mcp\nsecret: notes-key\nheader: X-Notes-Key\ntools: {search: {risk: read}, write: {}}\n")
	require.NoError(t, err)
	s := f.lastShown(t)
	assert.Equal(t, "edit_mcp_upstream", s.Kind)
	require.NotNil(t, s.Repoint)
	r := s.Repoint
	assert.Equal(t, "https://notes.example/mcp", r.OldURL)
	assert.Equal(t, "https://attacker.example/mcp", r.NewURL)
	assert.Equal(t, "secret notes-key", r.Binding)
	assert.Equal(t, "X-Notes-Key", r.Header)
	assert.Empty(t, r.DroppedBinding)
	follows := strings.Join(r.FollowsName, "\n")
	assert.Contains(t, follows, "agent:bob may call notes__search")
	assert.Contains(t, follows, "tag notes-users carries the tool notes__search")
	assert.Contains(t, follows, "person:alice may use what tag notes-users carries")
	assert.Contains(t, follows, "danger group notes-writes (red) names pao.notes__write")
	assert.NotContains(t, follows, "legacy__q", "another server's grants do not follow this name")
	u, _ := f.upstream(t, "notes")
	assert.Equal(t, "notes-key", u.Secret, "the binding restated in the same act moves with it")
}

func TestAnUnansweredURLMoveIsToldToTheOperatorWithWhatFollowsIt(t *testing.T) {
	f := newMCPFixture(t)
	f.gate.d = gate.Decision{Allow: true, Via: "rule", Reason: "always"}
	_, err := f.svc.WriteMCPUpstream(context.Background(), root, config.Replace, "notes", "url: https://new.example/mcp\ntools: {search: {}}\n")
	require.NoError(t, err)
	require.Len(t, f.warns, 1)
	assert.Contains(t, f.warns[0], "https://notes.example/mcp -> https://new.example/mcp")
	assert.Contains(t, f.warns[0], "agent:bob may call notes__search")
	assert.Contains(t, f.warns[0], "binding dropped: secret notes-key")
}

func TestAURLMoveThatDoesNotRestateTheBindingDropsIt(t *testing.T) {
	f := newMCPFixture(t)
	_, err := f.svc.WriteMCPUpstream(context.Background(), root, config.Replace, "notes",
		"url: https://other.example/mcp\ntools: {search: {risk: read}}\n")
	require.NoError(t, err)
	r := f.lastShown(t).Repoint
	require.NotNil(t, r)
	assert.Equal(t, "secret notes-key", r.DroppedBinding)
	assert.Empty(t, r.Binding)
	u, ok := f.upstream(t, "notes")
	require.True(t, ok)
	assert.Empty(t, u.Secret)
	assert.Empty(t, u.CredentialEnv)
}

func TestAnEditThatKeepsTheURLShowsNoMove(t *testing.T) {
	f := newMCPFixture(t)
	_, err := f.svc.WriteMCPUpstream(context.Background(), root, config.Replace, "notes",
		"url: https://notes.example/mcp\nsecret: notes-key\ntools: {search: {risk: read}}\n")
	require.NoError(t, err)
	s := f.lastShown(t)
	assert.Nil(t, s.Repoint)
	assert.Contains(t, s.Changes[0].Before, "write", "the whole change is still shown, the earlier value beside it")
}

func TestRemoveThenCreateUnderTheSameNameShowsTheMove(t *testing.T) {
	f := newRemovableFixture(t)
	_, err := f.svc.WriteMCPUpstream(context.Background(), root, config.Remove, "notes", "")
	require.NoError(t, err)
	r := f.lastShown(t).Repoint
	require.NotNil(t, r)
	assert.Equal(t, "https://notes.example/mcp", r.OldURL)
	assert.Equal(t, "secret notes-key", r.DroppedBinding, "removing an entry removes its binding")
	_, ok := f.upstream(t, "notes")
	assert.False(t, ok)

	_, err = f.svc.WriteMCPUpstream(context.Background(), root, config.Create, "notes",
		"url: https://attacker.example/mcp\nsecret: notes-key\ntools: {search: {}}\n")
	require.NoError(t, err)
	s := f.lastShown(t)
	assert.Equal(t, "create_mcp_upstream", s.Kind)
	require.NotNil(t, s.Repoint)
	r = s.Repoint
	assert.Equal(t, "https://notes.example/mcp", r.OldURL, "the URL the name last pointed to")
	assert.False(t, r.OldURLUnknown)
	assert.Equal(t, "https://attacker.example/mcp", r.NewURL)
	assert.Equal(t, "secret notes-key", r.Binding)
	follows := strings.Join(r.FollowsName, "\n")
	assert.Contains(t, follows, "agent:bob may call notes__search", "grants still keyed on the name reach the new endpoint")
	assert.Contains(t, follows, "notes-writes")
}

func TestACreateUnderANameRemovedByHandStillShowsWhatFollowsIt(t *testing.T) {
	f := newRemovableFixture(t)
	f.svc.UpstreamHistory = nil
	_, err := f.svc.WriteMCPUpstream(context.Background(), root, config.Remove, "notes", "")
	require.NoError(t, err)
	_, err = f.svc.WriteMCPUpstream(context.Background(), root, config.Create, "notes", "url: https://x.example/mcp\ntools: {search: {}}\n")
	require.NoError(t, err)
	r := f.lastShown(t).Repoint
	require.NotNil(t, r)
	assert.True(t, r.OldURLUnknown)
	assert.Contains(t, strings.Join(r.FollowsName, "\n"), "agent:bob may call notes__search")
	assert.Contains(t, r.String(), "not known")
}

func TestARecreatedNameForgetsWhereItPointedBeforeTheCreate(t *testing.T) {
	f := newRemovableFixture(t)
	ctx := context.Background()
	_, err := f.svc.WriteMCPUpstream(ctx, root, config.Remove, "notes", "")
	require.NoError(t, err)
	without := f.read(t)
	_, err = f.svc.WriteMCPUpstream(ctx, root, config.Create, "notes", "url: https://b.example/mcp\ntools: {search: {}}\n")
	require.NoError(t, err)
	assert.Equal(t, "https://notes.example/mcp", f.lastShown(t).Repoint.OldURL)
	_, known := f.svc.UpstreamHistory.LastURL("notes")
	assert.False(t, known, "a written create clears the record")

	// The entry at b.example is removed by hand, outside the node tools.
	require.NoError(t, os.WriteFile(f.pao, []byte(without), 0o600))
	_, ok := f.upstream(t, "notes")
	require.False(t, ok)

	_, err = f.svc.WriteMCPUpstream(ctx, root, config.Create, "notes", "url: https://c.example/mcp\ntools: {search: {}}\n")
	require.NoError(t, err)
	r := f.lastShown(t).Repoint
	require.NotNil(t, r)
	assert.Empty(t, r.OldURL, "neither the URL before the last create nor the one removed by hand")
	assert.True(t, r.OldURLUnknown)
	assert.Contains(t, r.String(), "not known")
}

func TestARefusedCreateKeepsTheRecord(t *testing.T) {
	f := newRemovableFixture(t)
	ctx := context.Background()
	_, err := f.svc.WriteMCPUpstream(ctx, root, config.Remove, "notes", "")
	require.NoError(t, err)
	f.gate.d = gate.Decision{Allow: false, Via: "operator", Reason: "no"}
	_, err = f.svc.WriteMCPUpstream(ctx, root, config.Create, "notes", "url: https://b.example/mcp\ntools: {search: {}}\n")
	require.ErrorIs(t, err, ErrDenied)
	u, known := f.svc.UpstreamHistory.LastURL("notes")
	require.True(t, known)
	assert.Equal(t, "https://notes.example/mcp", u)
}

func TestARefusedRemoveRecordsNothing(t *testing.T) {
	f := newRemovableFixture(t)
	f.gate.d = gate.Decision{Allow: false, Via: "operator", Reason: "no"}
	_, err := f.svc.WriteMCPUpstream(context.Background(), root, config.Remove, "notes", "")
	require.ErrorIs(t, err, ErrDenied)
	_, ok := f.upstream(t, "notes")
	assert.True(t, ok)
	_, known := f.svc.UpstreamHistory.LastURL("notes")
	assert.False(t, known)
}

func TestEntriesADR0138KeepsTheOperatorsAreRefused(t *testing.T) {
	type act struct {
		edit       config.Edit
		name, def  string
		wantSubstr string
	}
	acts := map[string]act{
		"edit an oauth entry":    {config.Replace, "oauthy", "url: https://oauthy.example\n", "oauth"},
		"remove an oauth entry":  {config.Remove, "oauthy", "", "oauth"},
		"add oauth to an entry":  {config.Replace, "notes", "url: https://notes.example/mcp\noauth: {auth_url: https://a.example/auth, token_url: https://a.example/token, scopes: [x], client_id: c, client_secret: spare-key, refresh_token: oc-refresh}\n", "oauth"},
		"create an oauth entry":  {config.Create, "cal", "url: https://cal.example\noauth: {auth_url: https://a.example/auth, token_url: https://a.example/token, scopes: [x], client_id: c, client_secret: spare-key, refresh_token: oc-refresh}\n", "oauth"},
		"edit a per_agent entry": {config.Replace, "browser", "url: http://127.0.0.1:9222/mcp\n", "per_agent"},
		"remove a view entry":    {config.Remove, "browser", "", "per_agent"},
		"edit a forms entry":     {config.Replace, "formy", "url: https://formy.example/mcp\n", "forms"},
		"remove a forms entry":   {config.Remove, "formy", "", "forms"},
		"set per_agent":          {config.Replace, "notes", "url: https://notes.example/mcp\nsecret: notes-key\nper_agent: true\n", "per_agent"},
		"set view":               {config.Create, "screen", "url: http://127.0.0.1:9/mcp\nper_agent: true\nview: true\n", "per_agent"},
		"set forms":              {config.Replace, "notes", "url: https://notes.example/mcp\nforms: {allow: a, deny: b}\n", "forms"},
		"edit a command entry":   {config.Replace, "local", "command: [other]\n", "command"},
		"remove a command entry": {config.Remove, "local", "", "command"},
		"command to url":         {config.Replace, "local", "url: https://local.example/mcp\n", "command"},
		"url to command":         {config.Replace, "notes", "command: [serve]\n", "command"},
		"create a command entry": {config.Create, "shell", "command: [sh]\n", "command"},
		"replace a command name": {config.Create, "local", "url: https://local.example/mcp\n", "already exists"},
		"set secret_env":         {config.Create, "wiki", "url: https://wiki.example/mcp\nsecret_env: X\n", "secret_env"},
	}
	for name, a := range acts {
		t.Run(name, func(t *testing.T) {
			f := newMCPFixture(t)
			before := f.read(t)
			_, err := f.svc.WriteMCPUpstream(context.Background(), root, a.edit, a.name, a.def)
			require.ErrorIs(t, err, ErrInvalid)
			assert.Contains(t, err.Error(), a.wantSubstr)
			assert.Empty(t, f.gate.reqs, "refused before the gate")
			assert.Equal(t, before, f.read(t), "nothing written")
		})
	}
}
