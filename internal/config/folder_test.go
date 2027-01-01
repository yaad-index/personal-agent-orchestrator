package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/invites"
)

const paoHead = "# my node\nnode: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"

// folderNode writes a node on the folder layout: pao.yaml, a template a,
// and the files given by relative path.
func folderNode(t *testing.T, files map[string]string) (pao, dir string) {
	t.Helper()
	dir = t.TempDir()
	pao = filepath.Join(dir, "pao.yaml")
	write(t, pao, paoHead+providerPool)
	write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, PeopleDir), 0o755))
	for name, body := range files {
		writeRaw(t, filepath.Join(dir, name), body)
	}
	return pao, dir
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(b)
}

func TestTheFolderLoadsPeopleWithTheirChannelsAndRoutes(t *testing.T) {
	pao, _ := folderNode(t, map[string]string{
		"people/op/index.yaml":    "operator: true\nhandles:\n  p1: \"42\"\ntags: [admin]\n",
		"people/op/channels.yaml": "channels:\n  - id: 1\n    name: main\n    provider: p1\n    target: private\n",
		"people/op/trusted.yaml":  "rules:\n  - tool: Bash\n    effect: allow\n    source: operator\n",
		"people/alice/index.yaml": "handles:\n  p1: \"7\"\n",
		"access.yaml":             "grants:\n  - subject: agent:caller\n    kind: agent\n    name: a\n",
		"managed.yaml":            "channels:\n  - id: 9\n    name: old\n    provider: p2\n    owner: op\n    target: private\n",
	})
	cfg, err := Load(pao)
	require.NoError(t, err)
	require.Len(t, cfg.People, 2)
	op := cfg.People[1]
	assert.Equal(t, "op", op.Name)
	assert.True(t, op.Operator)
	assert.Equal(t, "42", op.Handles["p1"])
	require.Len(t, op.Channels, 1)
	assert.Equal(t, "op", op.Channels[0].Owner, "a channel in a person's file is theirs")
	assert.Empty(t, op.Routes, "a person's routes name no agent")
	require.Len(t, op.Trusted, 1)
	require.Len(t, cfg.Access, 1)
	// the folder's channels are the node's; managed.yaml is the original a downgrade reads
	var names []string
	for _, c := range cfg.Orchestrator.Channels {
		names = append(names, c.Name)
	}
	assert.Equal(t, []string{"main"}, names)
	assert.True(t, cfg.Orchestrator.ManagedChannel("main"))
}

func TestARefusedFileIsNamedAndNothingOfTheFolderIsTaken(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"a handle is two people's (Q5)": {map[string]string{
			"people/op/index.yaml":    "handles:\n  p1: \"42\"\n",
			"people/alice/index.yaml": "handles:\n  p1: \"42\"\n",
		}, "people/op/index.yaml"},
		"a handle on no provider": {map[string]string{"people/op/index.yaml": "handles:\n  nope: \"1\"\n"}, `provider "nope" is not configured`},
		"a channel of another's": {map[string]string{
			"people/op/channels.yaml": "channels:\n  - id: 1\n    name: c\n    provider: p1\n    owner: alice\n    target: private\n",
		}, "people/op/channels.yaml"},
		"a person named badly":       {map[string]string{"people/Bad Name/index.yaml": "operator: true\n"}, "lowercase"},
		"an unknown key":             {map[string]string{"people/op/index.yaml": "handle: x\n"}, "people/op/index.yaml"},
		"a route naming an agent":    {map[string]string{"people/alice/routes.yaml": "streams:\n  a:\n    channel: main\n"}, "configuration names no agent"},
		"a bad remembered allow":     {map[string]string{"people/op/trusted.yaml": "rules:\n  - tool: Bash\n"}, "people/op/trusted.yaml"},
		"a grant that is not formed": {map[string]string{"access.yaml": "grants:\n  - subject: nobody\n    kind: agent\n    name: a\n"}, "access.yaml"},
		"a base channel not theirs":  {map[string]string{"people/op/index.yaml": "base_channel: main\n"}, "base_channel"},
	} {
		t.Run(name, func(t *testing.T) {
			pao, _ := folderNode(t, c.files)
			_, err := Load(pao)
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.want)
		})
	}
}

func TestADuplicateHandleNamesBothFiles(t *testing.T) {
	pao, _ := folderNode(t, map[string]string{
		"people/op/index.yaml":    "handles:\n  p1: \"42\"\n",
		"people/alice/index.yaml": "handles:\n  p1: \"42\"\n",
	})
	_, err := Load(pao)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "people/op/index.yaml")
	assert.Contains(t, err.Error(), "alice's")
}

func TestWithoutThePeopleDirectoryManagedYamlStillRules(t *testing.T) {
	pao, _ := managedSetup(t, "", "channels:\n  - id: 2\n    name: ui\n"+chanUI)
	dir := filepath.Dir(pao)
	cfg, err := Load(pao)
	require.NoError(t, err)
	assert.Len(t, cfg.Orchestrator.Channels, 1)
	assert.Empty(t, cfg.People)
	_, err = os.Stat(filepath.Join(dir, PeopleDir))
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestTheStoreWritesOneFileAndLeavesHandEditsAlone(t *testing.T) {
	hand := "# alice, by hand\nhandles:\n  p1: \"7\"   # her number\n"
	pao, dir := folderNode(t, map[string]string{"people/alice/index.yaml": hand})
	live := NewLive(mustLoad(t, pao))
	s := NewStore(pao, Loader{}, live)

	res, err := s.AddPerson("op", true)
	require.NoError(t, err)
	assert.True(t, res.Applied)
	assert.Equal(t, []string{filepath.Join(dir, "people/op/index.yaml")}, res.Written)
	assert.Contains(t, read(t, filepath.Join(dir, "people/op/index.yaml")), "Written by pao", "a file pao writes says so")

	res, err = s.SetChannel("op", Channel{ID: 1, Name: "main", Provider: "p1", Target: TargetPrivate})
	require.NoError(t, err)
	assert.Equal(t, []string{filepath.Join(dir, "people/op/channels.yaml")}, res.Written, "one file")
	assert.True(t, res.Applied, "a channel is reloadable, so pao's own write applies itself")
	assert.Equal(t, []string{"channels", "people"}, res.Diff.Reloadable)
	require.Len(t, live.Current().Orchestrator.Channels, 1)
	assert.Equal(t, "op", live.Current().Orchestrator.Channels[0].Owner)
	assert.Equal(t, hand, read(t, filepath.Join(dir, "people/alice/index.yaml")), "a hand-edited file pao did not name is as it was")

	res, err = s.Trust("op", gate.Rule{Tool: "Bash", Effect: gate.EffectAllow, Source: "operator"})
	require.NoError(t, err)
	assert.Equal(t, []string{filepath.Join(dir, "people/op/trusted.yaml")}, res.Written)
	res, err = s.Trust("op", gate.Rule{Tool: "Bash", Effect: gate.EffectAllow, Source: "operator"})
	require.NoError(t, err)
	assert.Empty(t, res.Written, "a change already so writes nothing")

	res, err = s.AddGrant(access.Grant{Subject: access.Agent("caller"), Kind: access.ResourceAgent, Name: "a"})
	require.NoError(t, err)
	assert.Equal(t, []string{filepath.Join(dir, AccessFile)}, res.Written)
	assert.Len(t, live.Current().Access, 1)

	// a fresh load of the folder is what the store holds
	assert.Equal(t, mustLoad(t, pao).People, live.Current().People)
}

func mustLoad(t *testing.T, pao string) *Config {
	t.Helper()
	cfg, err := Load(pao)
	require.NoError(t, err)
	return cfg
}

func TestTheStoreRefusesBeforeItWritesAnything(t *testing.T) {
	pao, dir := folderNode(t, map[string]string{"people/op/index.yaml": "handles:\n  p1: \"42\"\n", "people/alice/index.yaml": ""})
	live := NewLive(mustLoad(t, pao))
	s := NewStore(pao, Loader{}, live)
	snap := tree(t, dir)

	_, err := s.AddHandle("alice", "p1", "42")
	require.Error(t, err, "a handle that is another's")
	assert.Contains(t, err.Error(), "nothing written")
	_, err = s.AddHandle("alice", "nope", "1")
	require.Error(t, err)
	_, err = s.SetChannel("alice", Channel{ID: 1, Name: "c", Provider: "nope", Target: TargetPrivate})
	require.Error(t, err)
	_, err = s.AddHandle("ghost", "p1", "1")
	require.ErrorIs(t, err, ErrNoPerson)
	_, err = s.AddPerson("op", false)
	require.ErrorIs(t, err, ErrPersonExists)
	_, err = s.AddPerson("Bad Name", false)
	require.Error(t, err)
	_, err = s.Trust("op", gate.Rule{Tool: "Bash"})
	require.Error(t, err)

	assert.Equal(t, snap, tree(t, dir), "nothing in the folder changed")
	assert.Equal(t, mustLoad(t, pao).People, live.Current().People)
	entries, _ := os.ReadDir(filepath.Join(dir, "people", "op"))
	assert.Len(t, entries, 1, "not even a temporary file is left")
}

// tree is every file under dir and its digest.
func tree(t *testing.T, dir string) map[string][32]byte {
	t.Helper()
	out := map[string][32]byte{}
	require.NoError(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		out[p] = sha256.Sum256(b)
		return err
	}))
	return out
}

func TestAStoreOnANodeNotOnTheFolderSaysSo(t *testing.T) {
	pao, _ := managedSetup(t, "", "")
	_, err := NewStore(pao, Loader{}, nil).AddPerson("op", true)
	assert.ErrorIs(t, err, ErrNotOnFolder)
}

func TestAccountsAreRewrittenAloneAndTakeEffectAtRestart(t *testing.T) {
	pao, dir := folderNode(t, nil)
	write(t, pao, "# my node, my words\n"+paoHead+providerPool+"\n# the tags I keep\ntags:\n  review: {}   # reads only\n")
	live := NewLive(mustLoad(t, pao))
	s := NewStore(pao, Loader{}, live)
	no := false

	res, err := s.SetAccount(Account{Name: "local", Metered: &no})
	require.NoError(t, err)
	assert.Equal(t, []string{pao}, res.Written)
	assert.False(t, res.Applied, "accounts are restart-only (ADR-0120 point 3)")
	assert.Equal(t, NoteRestart, res.Note)
	assert.Equal(t, []string{"accounts"}, res.Diff.RestartOnly)
	assert.Empty(t, live.Current().Orchestrator.Accounts, "the configuration in effect is not swapped")

	body := read(t, pao)
	assert.Contains(t, body, "# my node, my words")
	assert.Contains(t, body, "# the tags I keep")
	assert.Contains(t, body, "# reads only")
	assert.Equal(t, 1, strings.Count(body, paoMarker), "the note is added once")
	assert.Equal(t, []Account{{Name: "local", Metered: &no}}, mustLoad(t, pao).Orchestrator.Accounts)

	_, err = s.SetAccount(Account{Name: "other", Metered: &no})
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(read(t, pao), paoMarker), "still once")
	assert.Len(t, mustLoad(t, pao).Orchestrator.Accounts, 2)

	// the rest of the file is as it was
	orig := paoHead
	assert.Contains(t, read(t, pao), strings.TrimPrefix(orig, "# my node\n"))

	_, err = s.SetAccount(Account{Name: "bad", Metered: nil})
	require.Error(t, err, "an account that is not declared metered or not is refused")
	_, err = s.RemoveAccount("local")
	require.NoError(t, err)
	_, err = s.RemoveAccount("local")
	require.Error(t, err)
	_ = dir
}

func TestBindingsStayRestartOnly(t *testing.T) {
	assert.Equal(t, RestartOnly, orchestratorReach["Bindings"], "ADR-0120 point 3 stands")
	cur := &Config{}
	next := &Config{People: []Person{{Name: "op", Routes: Routes{Bindings: []Binding{{Agent: "a"}}}}}}
	d := Diff(cur, next)
	assert.Equal(t, []string{"people"}, d.Reloadable, "the per-person files are reloadable")
	assert.Empty(t, d.RestartOnly)
}

// ---- import ----

// legacyNode is a node as an older pao left it: persons and an invitation in
// identity.db, a managed channel, and the state files.
func legacyNode(t *testing.T) (pao, dir string) {
	t.Helper()
	pao, _ = managedSetup(t, "owner: op\n", "channels:\n  - id: 2\n    name: ui\n    provider: p1\n    owner: op\n    target: private\n")
	dir = filepath.Dir(pao)
	st := filepath.Join(dir, "state")
	require.NoError(t, os.MkdirAll(st, 0o700))
	db, err := bolt.Open(filepath.Join(st, "identity.db"), 0o600, nil)
	require.NoError(t, err)
	require.NoError(t, db.Update(func(tx *bolt.Tx) error {
		for _, n := range []string{"subjects", "bindings", "invites"} {
			if _, err := tx.CreateBucketIfNotExists([]byte(n)); err != nil {
				return err
			}
		}
		put := func(b, k, v string) { require.NoError(t, tx.Bucket([]byte(b)).Put([]byte(k), []byte(v))) }
		put("subjects", "op", `{"operator":true,"permission":"ui","tags":["admin"]}`)
		put("subjects", "alice", `{"skills":"/skills"}`)
		put("bindings", "p1\x0042", "op")
		put("bindings", "p1\x0099", "op") // a second on one provider
		put("bindings", "p2\x007", "alice")
		put("bindings", "gone\x001", "alice")
		live, _ := json.Marshal(map[string]any{"id": "ab", "subject": "alice", "expires": time.Now().Add(time.Hour)})
		old, _ := json.Marshal(map[string]any{"id": "cd", "subject": "alice", "expires": time.Now().Add(-time.Hour)})
		put("invites", "live-digest", string(live))
		put("invites", "old-digest", string(old))
		return nil
	}))
	require.NoError(t, db.Close())
	js := func(name string, v any) {
		b, err := json.Marshal(v)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(st, name), b, 0o600))
	}
	js("grants.json", map[string]any{"version": 3, "grants": []map[string]string{{"subject": "operator", "kind": "agent", "name": "a"}, {"subject": "person:alice", "kind": "agent", "name": "a"}}})
	js("bindings.json", []map[string]any{{"agent": "a", "to": "private:op"}, {"agent": "gone", "to": "private:op"}})
	js("streams.json", map[string]any{"a": map[string]any{"channel": "ui", "level": 2}})
	js("channel-defaults.json", map[string]any{"version": 1, "defaults": map[string]string{"ui": "a"}})
	js("policy.json", []map[string]any{{"tool": "Bash", "effect": "allow", "source": "operator"}})
	return pao, dir
}

func TestImportMakesTheFolderAndKeepsTheOriginals(t *testing.T) {
	pao, dir := legacyNode(t)
	before := tree(t, dir)
	var logged []string
	rep, err := Loader{}.Import(pao, func(msg string, args ...any) { logged = append(logged, msg) })
	require.NoError(t, err)

	after := tree(t, dir)
	for p, sum := range before {
		assert.Equal(t, sum, after[p], "the original %s is untouched", p)
	}
	for _, f := range []string{"people/op/index.yaml", "people/op/channels.yaml", "people/op/trusted.yaml", "people/alice/index.yaml", "access.yaml"} {
		assert.Contains(t, rep.Written, filepath.Join(dir, f))
	}
	assert.Equal(t, len(rep.Written), strings.Count(strings.Join(logged, "\n"), "import: wrote"), "every file written is logged")
	assert.Contains(t, strings.Join(logged, "\n"), "not carried", "what is dropped is said")
	assert.NotContains(t, rep.Written, filepath.Join(dir, "people/op/routes.yaml"), "a binding, a stream and a channel's default name an agent: none is carried (ADR-0146)")
	assert.Equal(t, 1, rep.Invites, "the live invitation moves to invites.db, the expired one does not")

	cfg := mustLoad(t, pao)
	byName := map[string]Person{}
	for _, p := range cfg.People {
		byName[p.Name] = p
	}
	op := byName["op"]
	assert.True(t, op.Operator)
	assert.Equal(t, "ui", op.BaseChannel)
	assert.Equal(t, []string{"admin"}, op.Tags)
	assert.Equal(t, map[string]string{"p1": "42"}, op.Handles, "one handle per provider")
	assert.Equal(t, map[string]string{"p2": "7"}, byName["alice"].Handles, "a handle on no configured provider is left")
	assert.Equal(t, "/skills", byName["alice"].Skills)
	assert.Empty(t, op.Routes)
	assert.Len(t, op.Trusted, 1)
	assert.Equal(t, []AccessGrant{{Subject: "operator", Kind: "agent", Name: "a"}}, cfg.Access, "import retires only person grants")
	assert.True(t, cfg.Orchestrator.ManagedChannel("ui"))
}

func TestImportIsIdempotent(t *testing.T) {
	pao, dir := legacyNode(t)
	_, err := Loader{}.Import(pao, nil)
	require.NoError(t, err)
	once := tree(t, dir)
	rep, err := Loader{}.Import(pao, nil)
	require.NoError(t, err)
	assert.Empty(t, rep.Written)
	assert.Equal(t, once, tree(t, dir), "a second run changes nothing")

	// what the store removed is not made again from the originals
	s := NewStore(pao, Loader{}, nil)
	_, err = s.Trust("op", gate.Rule{Tool: "Read", Effect: gate.EffectAllow, Source: "operator"})
	require.NoError(t, err)
	_, err = s.Distrust("op", gate.Rule{Tool: "Bash", Effect: gate.EffectAllow, Source: "operator"})
	require.NoError(t, err)
	_, err = Loader{}.Import(pao, nil)
	require.NoError(t, err)
	assert.Len(t, mustLoad(t, pao).People[1].Trusted, 1)
}

func TestImportRefusedWritesNothing(t *testing.T) {
	pao, dir := legacyNode(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "state", "grants.json"), []byte("{not json"), 0o600))
	snap := tree(t, dir)
	_, err := Loader{}.Import(pao, nil)
	require.Error(t, err)
	assert.Equal(t, snap, tree(t, dir), "nothing is written")
	_, statErr := os.Stat(filepath.Join(dir, PeopleDir))
	assert.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestImportOfANodeWithNothingToImportAdoptsTheLayout(t *testing.T) {
	pao, _ := managedSetup(t, "", "")
	dir := filepath.Dir(pao)
	rep, err := Loader{}.Import(pao, nil)
	require.NoError(t, err)
	assert.Empty(t, rep.Written)
	st, err := os.Stat(filepath.Join(dir, PeopleDir))
	require.NoError(t, err)
	assert.True(t, st.IsDir())
	_, err = NewStore(pao, Loader{}, nil).AddPerson("op", true)
	require.NoError(t, err)
}

func TestAFailedFirstImportIsRetriedAndKeepsTheOutstandingInvitations(t *testing.T) {
	pao, dir := legacyNode(t)
	// the move of people/ into place fails, after the invitations are copied
	failing := true
	rename = func(from, to string) error {
		if failing && filepath.Base(to) == PeopleDir {
			return errors.New("disk full")
		}
		return os.Rename(from, to)
	}
	t.Cleanup(func() { rename = os.Rename })
	_, err := Loader{}.Import(pao, nil)
	require.Error(t, err)
	_, statErr := os.Stat(filepath.Join(dir, PeopleDir))
	require.ErrorIs(t, statErr, fs.ErrNotExist, "the layout is not adopted")

	invDB := filepath.Join(dir, "state", InvitesDB)
	list := func() []invites.Invitation {
		s, err := invites.Open(invDB)
		require.NoError(t, err)
		defer func() { _ = s.Close() }()
		l, err := s.Invitations()
		require.NoError(t, err)
		return l
	}
	got := list()
	require.Len(t, got, 1, "the outstanding invitation is whole after the failed run")
	// it is spent before the retry, and the retry does not bring it back
	db, err := bolt.Open(invDB, 0o600, nil)
	require.NoError(t, err)
	require.NoError(t, db.Update(func(tx *bolt.Tx) error { return tx.Bucket([]byte("invites")).Delete([]byte("live-digest")) }))
	require.NoError(t, db.Close())

	failing = false
	rep, err := Loader{}.Import(pao, nil)
	require.NoError(t, err)
	assert.NotEmpty(t, rep.Written, "the retry finishes the folder")
	assert.Empty(t, list(), "a spent invitation is not replayed")
	_, statErr = os.Stat(invDB + ".importing")
	assert.ErrorIs(t, statErr, fs.ErrNotExist)
}

// A person's route names an agent, and configuration names none (ADR-0146):
// the folder refuses a binding, a stream or a channel's default in routes.yaml,
// naming the file and the entry.
func TestAPersonsRouteNamingAnAgentIsRefused(t *testing.T) {
	for name, c := range map[string]struct{ routes, want string }{
		"a binding": {"bindings:\n  - agent: a\n    to: private:op\n", `bindings[0]: agent "a": configuration names no agent (ADR-0146)`},
		"a stream":  {"streams:\n  a:\n    channel: main\n", "streams.a: configuration names no agent (ADR-0146)"},
		"a default": {"defaults:\n  main: a\n", `defaults.main: agent "a": configuration names no agent (ADR-0146)`},
	} {
		pao, dir := folderNode(t, map[string]string{
			"people/op/index.yaml":    "operator: true\n",
			"people/op/channels.yaml": "channels:\n  - id: 1\n    name: main\n    provider: p1\n    target: private\n",
			"people/op/routes.yaml":   c.routes,
		})
		_, err := Load(pao)
		require.Error(t, err, name)
		assert.ErrorContains(t, err, filepath.Join(dir, "people", "op", "routes.yaml")+": "+c.want, name)
	}
	pao, _ := folderNode(t, map[string]string{"people/op/index.yaml": "operator: true\n", "people/op/routes.yaml": "bindings: []\nstreams: {}\ndefaults: {}\n"})
	_, err := Load(pao)
	assert.NoError(t, err, "empty routes name nothing")
}

func TestSchemaChecksExternalSkillsWithoutMakingReloadDependOnThem(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	person := filepath.Join(dir, "people", "operator")
	require.NoError(t, os.MkdirAll(person, 0o700))
	require.NoError(t, os.WriteFile(path, []byte(paoHead), 0o600))
	source := t.TempDir()
	index := filepath.Join(person, "index.yaml")
	require.NoError(t, os.WriteFile(index, []byte("skills: "+source+"\n"), 0o600))

	_, err := Load(path)
	require.NoError(t, err)
	schema := Schema{PersonalSkills: true}
	cfg, err := schema.Check(path)
	require.ErrorContains(t, err, index)
	assert.Nil(t, cfg)
	require.NoError(t, os.WriteFile(filepath.Join(source, "index.yaml"), []byte("skills: []\n"), 0o600))
	cfg, err = schema.Check(path)
	require.NoError(t, err)
	assert.Equal(t, "n1", cfg.Orchestrator.Node)
}
