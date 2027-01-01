package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
)

func TestTagsGateAndSecretsAreRewrittenAloneKeepingTheRest(t *testing.T) {
	pao, _ := folderNode(t, nil)
	require.NoError(t, os.Rename(skillSource(t, "upkeep"), filepath.Join(filepath.Dir(pao), "skills")))
	write(t, pao, "# my node, my words\n"+paoHead+providerPool+"\n# the tags I keep\ntags:\n  review: {}   # reads only\n")
	s := NewStore(pao, Loader{}, NewLive(mustLoad(t, pao)))

	_, err := s.SetTag("ops", map[string]any{"node": "admin", "skills": []string{"upkeep"}})
	require.NoError(t, err)
	body := read(t, pao)
	assert.Contains(t, body, "# my node, my words")
	assert.Contains(t, body, "# the tags I keep")
	assert.Contains(t, body, "# reads only", "the other tag keeps its comment")
	assert.Equal(t, 1, strings.Count(body, paoMarker))
	cfg := mustLoad(t, pao)
	assert.Equal(t, NodeAdminTag, cfg.Orchestrator.Tags["ops"].Node)
	assert.Contains(t, cfg.Orchestrator.Tags, "review")

	_, err = s.SetDangerGroup("deploys", map[string]any{"level": "red", "description": "Ships a build.", "commands": []string{"deploy"}})
	require.NoError(t, err)
	_, err = s.SetGateSetting("auto_allow", []string{"read"})
	require.NoError(t, err)
	_, err = s.SetSecret("gh", map[string]any{"name": "gh", "env": "GH_TOKEN", "tags": []string{"ops"}})
	require.NoError(t, err)
	cfg = mustLoad(t, pao)
	assert.Equal(t, "red", cfg.Orchestrator.Gate.Groups["deploys"].Level)
	assert.Equal(t, []string{"read"}, cfg.Orchestrator.Gate.AutoAllow)
	sec, ok := cfg.Orchestrator.Secret("gh")
	require.True(t, ok)
	assert.Equal(t, []string{"ops"}, sec.Tags)
	assert.Equal(t, 1, strings.Count(read(t, pao), paoMarker), "still once")

	_, err = s.SetSecret("gh", map[string]any{"name": "other", "env": "GH_TOKEN"})
	require.ErrorContains(t, err, "name: gh", "an entry must carry the name it is set under")

	before := read(t, pao)
	_, err = s.SetTag("ops", map[string]any{"node": "everything"})
	require.ErrorContains(t, err, "tags.ops.node")
	assert.Equal(t, before, read(t, pao), "a refused change writes nothing")

	_, err = s.RemoveSecret("gh")
	require.NoError(t, err)
	_, err = s.RemoveDangerGroup("deploys")
	require.NoError(t, err)
	_, err = s.RemoveTag("ops")
	require.NoError(t, err)
	cfg = mustLoad(t, pao)
	assert.Empty(t, cfg.Orchestrator.Secrets)
	assert.NotContains(t, cfg.Orchestrator.Tags, "ops")
	assert.NotContains(t, cfg.Orchestrator.Gate.Groups, "deploys")
	_, err = s.RemoveTag("ops")
	require.Error(t, err, "removing what is not there is refused")
	assert.Contains(t, read(t, pao), "# reads only")
	assert.Contains(t, read(t, pao), strings.TrimPrefix(paoHead, "# my node\n"))
}

func TestTheEarlierAccountsNoteIsReplacedNotKeptBeside(t *testing.T) {
	pao, _ := folderNode(t, nil)
	write(t, pao, oldPaoNote+"\n\n# mine\n"+paoHead+providerPool)
	s := NewStore(pao, Loader{}, nil)
	_, err := s.SetTag("ops", map[string]any{})
	require.NoError(t, err)
	body := read(t, pao)
	assert.Equal(t, 1, strings.Count(body, paoMarker))
	assert.NotContains(t, body, "accounts: key of this file")
	assert.Contains(t, body, "# mine")
}

func TestAnotherKeyOfPaoYamlIsNotPaos(t *testing.T) {
	_, err := withKey([]byte(paoHead), "listen", nil)
	require.ErrorContains(t, err, "the operator's")
}

func TestAProposalWritesNothingUntilAppliedAndNotOnceTheFolderMoved(t *testing.T) {
	pao, dir := folderNode(t, map[string]string{
		"people/op/index.yaml":    "operator: true\nattachments:\n  forge: tok-1\n",
		"people/alice/index.yaml": "handles:\n  p1: \"7\"\n",
	})
	s := NewStore(pao, Loader{}, NewLive(mustLoad(t, pao)))
	before := read(t, pao)

	p, err := s.Propose(TagChange("ops", map[string]any{"node": "root"}))
	require.NoError(t, err)
	require.NotNil(t, p)
	assert.Equal(t, before, read(t, pao), "a proposal writes nothing")
	assert.Equal(t, []string{"tags"}, p.PaoKeys())
	require.Len(t, p.Changes, 1)
	assert.Equal(t, "pao.yaml tags:", p.Changes[0].Where)
	assert.Empty(t, p.Changes[0].Before)
	assert.Contains(t, p.Changes[0].After, "node: root")
	assert.NotContains(t, p.Before.Orchestrator.Tags, "ops")
	assert.Equal(t, NodeRootTag, p.After.Orchestrator.Tags["ops"].Node)

	res, err := s.Apply(p)
	require.NoError(t, err)
	assert.Equal(t, []string{pao}, res.Written)
	assert.True(t, res.Applied)
	assert.Equal(t, NodeRootTag, mustLoad(t, pao).Orchestrator.Tags["ops"].Node)

	// already so: nothing to propose
	p, err = s.Propose(TagChange("ops", map[string]any{"node": "root"}))
	require.NoError(t, err)
	assert.Nil(t, p)

	// the folder moves between the proposal and its application
	p, err = s.Propose(PersonChange("alice", func(pp *Person) error { pp.Handles["p2"] = "9"; return nil }))
	require.NoError(t, err)
	require.Len(t, p.Changes, 1)
	assert.Equal(t, "people/alice/index.yaml", p.Changes[0].Where)
	writeRaw(t, filepath.Join(dir, "people/alice/index.yaml"), "handles:\n  p1: \"8\"\n")
	_, err = s.Apply(p)
	require.ErrorIs(t, err, ErrMoved)
	assert.Equal(t, "8", mustLoad(t, pao).People[0].Handles["p1"], "nothing written over the move")

	// an attachment's value is never shown
	p, err = s.Propose(PersonChange("op", func(pp *Person) error { pp.Attachments["forge"] = "tok-2"; return nil }))
	require.NoError(t, err)
	require.Len(t, p.Changes, 1)
	assert.NotContains(t, p.Changes[0].Before+p.Changes[0].After, "tok-")
	assert.Contains(t, p.Changes[0].After, attachmentSet)

	_, err = s.Propose(TagChange("Bad Name", map[string]any{}))
	require.Error(t, err)
}

func TestAGitSourcedFolderIsKnown(t *testing.T) {
	pao, dir := folderNode(t, nil)
	// A git repository above the temporary directory is not the folder's.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	s := NewStore(pao, Loader{}, nil)
	assert.False(t, s.GitSourced())
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git"), 0o755))
	assert.True(t, s.GitSourced())
	sub := filepath.Join(dir, "profiles")
	assert.True(t, InGitTree(sub), "a folder inside the working tree is in it")
	t.Setenv("GIT_CEILING_DIRECTORIES", dir)
	assert.False(t, InGitTree(sub), "like git, nothing at or above a ceiling directory is looked at")
}

func TestNodeTierOfTags(t *testing.T) {
	o := Orchestrator{Tags: map[string]Bundle{"ops": {Node: NodeAdminTag}, "keys": {Node: NodeRootTag}, "plain": {}}}
	assert.Equal(t, NodeNone, o.NodeTierOf([]string{"plain", "undefined"}))
	assert.Equal(t, NodeAdmin, o.NodeTierOf([]string{"plain", "ops"}))
	assert.Equal(t, NodeRoot, o.NodeTierOf([]string{"keys"}), "node-root needs no node-admin beside it")
	assert.Equal(t, NodeRoot, o.NodeTierOf([]string{"ops", "keys"}))
	require.Error(t, checkNodeTags("pao.yaml", Orchestrator{Tags: map[string]Bundle{"x": {Node: "god"}}}))
}

func TestTheTierIsDecidedByWhatTheChangeDoes(t *testing.T) {
	no := false
	base := func() *Config {
		return &Config{
			Orchestrator: Orchestrator{
				Tags:     map[string]Bundle{"ops": {Skills: []string{"a"}}},
				Accounts: []Account{{Name: "acct", Metered: &no, Reader: "r"}},
			},
			People: []Person{
				{Name: "op", Operator: true, Handles: map[string]string{"p1": "1"}},
				{Name: "alice", Handles: map[string]string{"p1": "7"}},
			},
		}
	}
	for name, c := range map[string]struct {
		edit func(*Config)
		want NodeTier
	}{
		"a tag's skills": {func(c *Config) { c.Orchestrator.Tags["ops"] = Bundle{Skills: []string{"b"}} }, NodeAdmin},
		"a new log hook": {func(c *Config) {
			c.Orchestrator.Tags["new"] = Bundle{Hooks: TagHooks{Logs: &LogHook{Scope: "user", Level: "warn"}}}
		}, NodeRoot},
		"a new plain tag": {func(c *Config) { c.Orchestrator.Tags["new"] = Bundle{} }, NodeAdmin},
		"a tag's groups": {func(c *Config) {
			c.Orchestrator.Tags["ops"] = Bundle{Skills: []string{"a"}, Groups: map[string]DangerGroup{"g": {Level: "red"}}}
		}, NodeRoot},
		"a tag's mode":               {func(c *Config) { c.Orchestrator.Tags["ops"] = Bundle{Skills: []string{"a"}, Mode: "auto"} }, NodeRoot},
		"a tag made node-admin":      {func(c *Config) { c.Orchestrator.Tags["ops"] = Bundle{Skills: []string{"a"}, Node: NodeAdminTag} }, NodeRoot},
		"a tag made root-restricted": {func(c *Config) { c.Orchestrator.Tags["ops"] = Bundle{Skills: []string{"a"}, AdminOnly: true} }, NodeRoot},
		"a tag carrying groups gone": {func(c *Config) { c.Orchestrator.Tags = nil }, NodeAdmin},
		"a secret entry":             {func(c *Config) { c.Orchestrator.Secrets = []Secret{{Name: "s", Env: "E"}} }, NodeRoot},
		"the gate":                   {func(c *Config) { c.Orchestrator.Gate.AutoAllow = []string{"write"} }, NodeRoot},
		"a grant":                    {func(c *Config) { c.Access = []AccessGrant{{}} }, NodeRoot},
		"an account's reader":        {func(c *Config) { c.Orchestrator.Accounts[0].Reader = "s" }, NodeAdmin},
		"an account's credentials":   {func(c *Config) { c.Orchestrator.Accounts[0].Credentials = "/x" }, NodeRoot},
		"an account's login owner":   {func(c *Config) { c.Orchestrator.Accounts[0].LoginOwner = "a" }, NodeRoot},
		"a login workspace":          {func(c *Config) { c.Orchestrator.Accounts[0].WorkspaceID = "other" }, NodeRoot},
		"a new account with creds": {func(c *Config) {
			c.Orchestrator.Accounts = append(c.Orchestrator.Accounts, Account{Name: "b", Credentials: "/y"})
		}, NodeRoot},
		"a person's handle":            {func(c *Config) { c.People[1].Handles["p1"] = "8" }, NodeRoot},
		"a person's channel":           {func(c *Config) { c.People[1].Channels = []Channel{{Name: "x"}} }, NodeAdmin},
		"a person's skills":            {func(c *Config) { c.People[1].Skills = "/s" }, NodeAdmin},
		"a person's tags":              {func(c *Config) { c.People[1].Tags = []string{"ops"} }, NodeRoot},
		"a person's attachments":       {func(c *Config) { c.People[1].Attachments = map[string]string{"forge": ""} }, NodeRoot},
		"a person made operator":       {func(c *Config) { c.People[1].Operator = true }, NodeRoot},
		"a person's trusted":           {func(c *Config) { c.People[1].Trusted = []gate.Rule{{Tool: "Bash"}} }, NodeRoot},
		"an operator's handle":         {func(c *Config) { c.People[0].Handles["p1"] = "2" }, NodeRoot},
		"an operator's base channel":   {func(c *Config) { c.People[0].BaseChannel = "x" }, NodeRoot},
		"an operator's routes":         {func(c *Config) { c.People[0].Routes.Defaults = map[string]string{"x": "a"} }, NodeRoot},
		"an operator's skills":         {func(c *Config) { c.People[0].Skills = "/s" }, NodeRoot},
		"a new plain person":           {func(c *Config) { c.People = append(c.People, Person{Name: "bob"}) }, NodeAdmin},
		"a new operator":               {func(c *Config) { c.People = append(c.People, Person{Name: "bob", Operator: true}) }, NodeRoot},
		"a new person carrying tags":   {func(c *Config) { c.People = append(c.People, Person{Name: "bob", Tags: []string{"x"}}) }, NodeRoot},
		"an operator's handle removed": {func(c *Config) { c.People[0].Handles = nil }, NodeRoot},
	} {
		t.Run(name, func(t *testing.T) {
			after := base()
			c.edit(after)
			got, why := ChangeTier(base(), after)
			assert.Equal(t, c.want, got, why)
			if got == NodeRoot {
				assert.NotEmpty(t, why)
			}
		})
	}
}

func TestATagCarryingGroupsRemovedIsARootChange(t *testing.T) {
	before := &Config{Orchestrator: Orchestrator{Tags: map[string]Bundle{"ops": {Groups: map[string]DangerGroup{"g": {Level: "red"}}}}}}
	got, _ := ChangeTier(before, &Config{})
	assert.Equal(t, NodeRoot, got, "a removal made by dropping a whole entry is judged as the removal of what it held")
}

func TestAnAttachmentValueSetIsFound(t *testing.T) {
	before := &Config{People: []Person{{Name: "op", Attachments: map[string]string{"a": "x"}}}}
	_, _, ok := SetAttachmentValue(before, &Config{People: []Person{{Name: "op", Attachments: map[string]string{"a": "x", "b": ""}}}})
	assert.False(t, ok, "an empty entry, or a value kept, is no value set")
	_, _, ok = SetAttachmentValue(before, &Config{People: []Person{{Name: "op"}}})
	assert.False(t, ok, "a removal sets nothing")
	p, sys, ok := SetAttachmentValue(before, &Config{People: []Person{{Name: "op", Attachments: map[string]string{"a": "y"}}}})
	assert.True(t, ok)
	assert.Equal(t, "op", p)
	assert.Equal(t, "a", sys)
}

func TestGenericChangesForThePeopleAccountsAndGrants(t *testing.T) {
	pao, _ := folderNode(t, map[string]string{"people/op/index.yaml": "operator: true\n"})
	s := NewStore(pao, Loader{}, nil)
	p, err := s.Propose(AddPersonChange("bob", false))
	require.NoError(t, err)
	_, err = s.Apply(p)
	require.NoError(t, err)
	no := false
	p, err = s.Propose(AccountsChange(func(as []Account) ([]Account, error) { return append(as, Account{Name: "l", Metered: &no}), nil }))
	require.NoError(t, err)
	assert.Equal(t, []string{"accounts"}, p.PaoKeys())
	g := access.Grant{Subject: access.Agent("caller"), Kind: access.ResourceAgent, Name: "a"}
	p, err = s.Propose(GrantsChange(func(gs []grants.Entry) ([]grants.Entry, error) { return append(gs, grants.EntryOf(g)), nil }))
	require.NoError(t, err)
	require.Len(t, p.Changes, 1)
	assert.Equal(t, AccessFile, p.Changes[0].Where)
}

func TestAnyRewriteOfTheGateOrSecretsKeysIsARootChange(t *testing.T) {
	pao, _ := folderNode(t, nil)
	s := NewStore(pao, Loader{}, nil)
	p, err := s.Propose(GateSettingChange("auto_allow", []string{"read"}))
	require.NoError(t, err)
	require.NotNil(t, p)
	got, _ := ChangeTier(p.Before, p.After)
	assert.Equal(t, NodeAdmin, got, "the same in effect as the default")
	got, why := p.Tier()
	assert.Equal(t, NodeRoot, got, "but it writes the gate's own rules")
	assert.Equal(t, []string{"it changes the gate's settings"}, why)

	p, err = s.Propose(TagChange("ops", map[string]any{}))
	require.NoError(t, err)
	got, _ = p.Tier()
	assert.Equal(t, NodeAdmin, got)
}

func TestNodeChannelRestartAndOperatorRoutes(t *testing.T) {
	path, _ := folderNode(t, map[string]string{"people/op/index.yaml": "operator: true\n"})
	cfg, err := Load(path)
	require.NoError(t, err)
	live := NewLive(cfg)
	store := NewStore(path, Loader{}, live)
	store.Unapplied = []string{"channels"}
	p, err := store.Propose(EditChannel(Create, "op/main", "id: 1\nprovider: p1\ntarget: private"))
	require.NoError(t, err)
	result, err := store.Apply(p)
	require.NoError(t, err)
	require.Equal(t, NoteRestart, result.Note)
	require.Same(t, cfg, live.Current())
	_, err = store.Propose(EditRoutes(Replace, "op", "streams: {a: {channel: main}}\ndefaults: {main: a}"))
	require.ErrorContains(t, err, "configuration names no agent", "a route names an agent, and configuration names none (ADR-0146)")
}
