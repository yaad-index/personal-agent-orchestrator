package nodeadmin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/configsync"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

const paoYAML = "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n" +
	"providers:\n  - name: p1\n    kind: bot\n    credential_env: PAO_P1\n  - name: p2\n    kind: bot\n    credential_env: PAO_P2\n" +
	"tags:\n  upkeep:\n    node: admin\n  keys:\n    node: root\n  plain: {}\n"

// fakeGate records each request and answers with d.
type fakeGate struct {
	d    gate.Decision
	reqs []gate.Request
	// during runs while the question is open.
	during func()
}

func (g *fakeGate) Decide(_ context.Context, r gate.Request) gate.Decision {
	g.reqs = append(g.reqs, r)
	if g.during != nil {
		g.during()
	}
	return g.d
}

type fixture struct {
	svc   *Service
	gate  *fakeGate
	pao   string
	dir   string
	tags  map[string][]string
	warns []string
	log   *bytes.Buffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "skills")
	require.NoError(t, os.Mkdir(src, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(src, "review.md"), []byte("Review"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(src, "index.yaml"), []byte("skills: [{name: reviewing, file: review.md, description: Review}]\n"), 0600))
	pao := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(pao, []byte(paoYAML), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, config.PeopleDir, "op"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, config.PeopleDir, "op", "index.yaml"), []byte("operator: true\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, config.PeopleDir, "alice"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, config.PeopleDir, "alice", "index.yaml"), []byte("handles:\n  p1: \"7\"\n"), 0o600))
	cfg, err := config.Load(pao)
	require.NoError(t, err)
	live := config.NewLive(cfg)
	f := &fixture{
		gate: &fakeGate{d: gate.Decision{Allow: true, Via: "operator", Reason: "approved"}},
		pao:  pao, dir: dir,
		tags: map[string][]string{"admin": {"upkeep"}, "root": {"keys"}, "none": {"plain"}},
		log:  &bytes.Buffer{},
	}
	f.svc = &Service{
		Store:   config.NewStore(pao, config.Loader{}, live),
		Carries: func(a string) []string { return f.tags[a] },
		TierOf:  func(tags []string) config.NodeTier { return live.Current().Orchestrator.NodeTierOf(tags) },
		Gate:    f.gate,
		Warn:    func(_ context.Context, _, text string) { f.warns = append(f.warns, text) },
		Log:     slog.New(slog.NewTextHandler(f.log, nil)),
	}
	return f
}

func (f *fixture) read(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.pao)
	require.NoError(t, err)
	return string(b)
}

func TestOnlyAnAgentCarryingANodeTagMayAsk(t *testing.T) {
	f := newFixture(t)
	c := config.TagChange("new", map[string]any{})
	for _, who := range []access.Subject{access.Operator, access.Person("alice"), access.Agent("none"), access.Agent("unknown")} {
		_, err := f.svc.Write(context.Background(), who, "set_tag", c)
		require.ErrorIs(t, err, ErrForbidden, who.String())
	}
	_, err := f.svc.Write(context.Background(), access.Agent("admin"), "Set Tag!", c)
	require.ErrorIs(t, err, ErrInvalid, "a kind is a name")
	assert.Empty(t, f.gate.reqs, "nothing reached the gate")
}

func TestAnAdminChangeGoesToTheGateWholeAndIsWrittenOnceAllowed(t *testing.T) {
	f := newFixture(t)
	out, err := f.svc.Write(context.Background(), access.Agent("admin"), "set_tag", config.TagChange("review", map[string]any{"skills": []string{"reviewing"}}))
	require.NoError(t, err)
	assert.Equal(t, config.NodeAdmin, out.Tier)
	assert.Equal(t, "pao.node_admin.set_tag", out.Action)
	assert.True(t, out.Answered)
	assert.Equal(t, []string{f.pao}, out.Result.Written)
	require.Len(t, f.gate.reqs, 1)
	r := f.gate.reqs[0]
	assert.Equal(t, "admin", r.Agent)
	assert.Equal(t, "pao.node_admin.set_tag", r.Tool)
	var in struct {
		Kind    string           `json:"kind"`
		Tier    string           `json:"tier"`
		Changes []config.Changed `json:"changes"`
	}
	require.NoError(t, json.Unmarshal(r.Input, &in))
	assert.Equal(t, "set_tag", in.Kind)
	assert.Equal(t, "node-admin", in.Tier)
	require.Len(t, in.Changes, 1)
	assert.Contains(t, in.Changes[0].Before, "upkeep", "the earlier value is beside the new one")
	assert.Contains(t, in.Changes[0].After, "reviewing")
	assert.Contains(t, f.read(t), "reviewing")
	assert.Empty(t, f.warns, "the operator answered, so read it")
	assert.Contains(t, f.log.String(), "maker=agent:admin")
	assert.Contains(t, f.log.String(), "approved by the operator")
}

func TestAProtectedSettingNeedsNodeRootWhicheverToolCarriesIt(t *testing.T) {
	f := newFixture(t)
	before := f.read(t)
	for kind, c := range map[string]config.Change{
		"set_tag":    config.TagChange("review", map[string]any{"mode": "auto"}),
		"grant_tag":  config.TagChange("plain", map[string]any{"node": "admin"}),
		"set_secret": config.SecretChange("gh", map[string]any{"name": "gh", "env": "GH_TOKEN"}),
		"set_gate":   config.GateSettingChange("auto_allow", []string{"read"}),
		"set_handle": config.PersonChange("op", func(p *config.Person) error { p.Handles = map[string]string{"p2": "9"}; return nil }),
		"make_op":    config.PersonChange("alice", func(p *config.Person) error { p.Operator = true; return nil }),
	} {
		_, err := f.svc.Write(context.Background(), access.Agent("admin"), kind, c)
		require.ErrorIs(t, err, ErrForbidden, kind)
		assert.ErrorContains(t, err, "node-root", kind)
	}
	assert.Empty(t, f.gate.reqs, "refused before the gate")
	assert.Equal(t, before, f.read(t), "nothing written")

}

func TestARootChangeIsItsOwnActionAndOneNoOperatorAnsweredIsToldOf(t *testing.T) {
	f := newFixture(t)
	f.gate.d = gate.Decision{Allow: true, Via: "rule", Reason: "allowed by policy"}
	out, err := f.svc.Write(context.Background(), access.Agent("root"), "set_tag", config.TagChange("plain", map[string]any{"node": "admin"}))
	require.NoError(t, err)
	assert.Equal(t, config.NodeRoot, out.Tier)
	assert.Equal(t, "pao.node_root.set_tag", f.gate.reqs[0].Tool, "the tier by effect picks the action, so the level")
	assert.False(t, out.Answered)
	assert.Contains(t, string(f.gate.reqs[0].Input), "whether tag plain manages the node")
	require.Len(t, f.warns, 1)
	assert.Contains(t, f.warns[0], "by agent:root")
	assert.Contains(t, f.warns[0], "allowed by rule without asking")
	assert.Contains(t, f.warns[0], "pao.yaml tags:")
	assert.Contains(t, f.warns[0], "was:")
	assert.Contains(t, f.log.String(), "via=rule")
	assert.Equal(t, config.NodeAdminTag, mustLoad(t, f.pao).Orchestrator.Tags["plain"].Node)
}

func TestARefusedOrUnansweredQuestionWritesNothing(t *testing.T) {
	f := newFixture(t)
	f.gate.d = gate.Decision{Via: "operator", Reason: "no operator answer arrived in time"}
	before := f.read(t)
	_, err := f.svc.Write(context.Background(), access.Agent("admin"), "set_tag", config.TagChange("new", map[string]any{}))
	require.ErrorIs(t, err, ErrDenied)
	assert.ErrorContains(t, err, "in time")
	assert.Equal(t, before, f.read(t))
	assert.Contains(t, f.log.String(), "node act refused")
}

func TestATagTakenAwayWhileAskedTakesTheActWithIt(t *testing.T) {
	f := newFixture(t)
	before := f.read(t)
	f.gate.during = func() { f.tags["admin"] = []string{"plain"} }
	_, err := f.svc.Write(context.Background(), access.Agent("admin"), "set_tag", config.TagChange("new", map[string]any{}))
	require.ErrorIs(t, err, ErrForbidden)
	assert.Equal(t, before, f.read(t))
}

func TestAChangeMadeMeanwhileIsNotWrittenOver(t *testing.T) {
	f := newFixture(t)
	f.gate.during = func() {
		require.NoError(t, os.WriteFile(f.pao, []byte(paoYAML+"# edited by hand\n"), 0o600))
	}
	_, err := f.svc.Write(context.Background(), access.Agent("admin"), "set_tag", config.TagChange("new", map[string]any{}))
	require.ErrorIs(t, err, config.ErrMoved)
	assert.NotContains(t, f.read(t), "new:")
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return strings.TrimSpace(string(out))
}

// gitSourced makes the fixture's folder a clone of a bare origin, everything
// committed and pushed, and returns the origin.
func gitSourced(t *testing.T, f *fixture) string {
	t.Helper()
	origin := filepath.Join(t.TempDir(), "origin.git")
	git(t, filepath.Dir(origin), "init", "-q", "--bare", "-b", "main", origin)
	git(t, f.dir, "init", "-q", "-b", "main")
	git(t, f.dir, "add", "-A")
	git(t, f.dir, "commit", "-q", "-m", "start")
	git(t, f.dir, "remote", "add", "origin", origin)
	git(t, f.dir, "push", "-q", "-u", "origin", "main")
	return origin
}

func TestTheNoteNamesTheBranchTheChangeWasPushedTo(t *testing.T) {
	f := newFixture(t)
	origin := gitSourced(t, f)
	git(t, f.dir, "push", "-q", "origin", "main:live")
	git(t, f.dir, "branch", "-q", "--set-upstream-to=origin/live", "main")
	start := git(t, origin, "rev-parse", "main")
	out, err := f.svc.Write(context.Background(), access.Agent("admin"), "set_tag", config.TagChange("new", map[string]any{}))
	require.NoError(t, err)
	require.Len(t, out.Commits, 1)
	c := out.Commits[0]
	require.True(t, c.Pushed)
	assert.Equal(t, c.Commit, git(t, origin, "rev-parse", "live"))
	assert.Equal(t, start, git(t, origin, "rev-parse", "main"))
	assert.Contains(t, out.Result.Note, "pushed to origin/live")
	assert.NotContains(t, out.Result.Note, "origin/main")
}

func TestAChangeOnAGitSourcedFolderIsCommittedAndPushed(t *testing.T) {
	f := newFixture(t)
	origin := gitSourced(t, f)
	out, err := f.svc.Write(context.Background(), access.Agent("admin"), "set_tag", config.TagChange("new", map[string]any{}))
	require.NoError(t, err)
	assert.Contains(t, f.read(t), "new:")
	require.Len(t, out.Commits, 1)
	require.NoError(t, out.CommitErr)
	c := out.Commits[0]
	assert.True(t, c.Pushed)
	assert.Equal(t, c.Commit, git(t, origin, "rev-parse", "main"))
	assert.Empty(t, git(t, f.dir, "status", "--porcelain", "--untracked-files=no"), "the folder is left clean for the next sync")
	assert.Contains(t, out.Result.Note, "pushed to origin/main")
	assert.Contains(t, git(t, f.dir, "log", "-1", "--format=%B"), "pao.node_admin.set_tag, asked for by agent:admin")
	// a restart is not a configuration write
	_, err = f.svc.Act(context.Background(), access.Agent("admin"), "restart", nil)
	require.NoError(t, err)
}

func TestAFailedPushLeavesTheChangeCommitted(t *testing.T) {
	f := newFixture(t)
	gitSourced(t, f)
	git(t, f.dir, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	out, err := f.svc.Write(context.Background(), access.Agent("admin"), "set_tag", config.TagChange("new", map[string]any{}))
	require.NoError(t, err, "the change is written and committed; only the push failed")
	require.Len(t, out.Commits, 1)
	assert.False(t, out.Commits[0].Pushed)
	assert.Contains(t, out.Result.Note, "not pushed")
	assert.Equal(t, out.Commits[0].Commit, git(t, f.dir, "rev-parse", "HEAD"))
	assert.Empty(t, git(t, f.dir, "status", "--porcelain", "--untracked-files=no"))
}

func TestAGitSourcedFolderThatCannotTakeACommitRefusesBeforeTheGate(t *testing.T) {
	f := newFixture(t)
	gitSourced(t, f)
	require.NoError(t, os.WriteFile(f.pao, []byte(paoYAML+"# edited by hand\n"), 0o600))
	_, err := f.svc.Write(context.Background(), access.Agent("root"), "set_tag", config.TagChange("new", map[string]any{}))
	require.ErrorIs(t, err, ErrGitSourced, "the operator's uncommitted edit would be swept into the agent's commit")
	git(t, f.dir, "checkout", "-q", "pao.yaml")
	git(t, f.dir, "checkout", "-q", "--detach")
	_, err = f.svc.Write(context.Background(), access.Agent("root"), "set_tag", config.TagChange("new", map[string]any{}))
	require.ErrorIs(t, err, ErrGitSourced, "a folder pinned by a rollback")
	assert.Empty(t, f.gate.reqs)
	assert.NotContains(t, f.read(t), "new:")
}

func TestAGitSourcedFolderGitCannotReadRefusesBeforeTheGate(t *testing.T) {
	f := newFixture(t)
	gitSourced(t, f)
	git(t, f.dir, "checkout", "-q", "--detach")
	f.svc.Git = configsync.Writes{Git: filepath.Join(t.TempDir(), "no-git")}
	_, err := f.svc.Write(context.Background(), access.Agent("root"), "set_tag", config.TagChange("new", map[string]any{}))
	require.ErrorIs(t, err, ErrGitSourced, "a pinned folder is not let through because git is missing")
	assert.Empty(t, f.gate.reqs)
	assert.NotContains(t, f.read(t), "new:")

	f.svc.Git = nil
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	_, err = f.svc.Write(context.Background(), access.Agent("root"), "set_tag", config.TagChange("new", map[string]any{}))
	require.ErrorIs(t, err, ErrGitSourced, "git refusing a folder owned by another user")
	assert.Empty(t, f.gate.reqs)
	assert.NotContains(t, f.read(t), "new:")
}

// failingGit is ready for anything and fails every commit.
type failingGit struct{}

func (failingGit) Lock(context.Context, []string) (func(), error)               { return func() {}, nil }
func (failingGit) Ready(_ context.Context, files, _ []string) ([]string, error) { return files, nil }
func (failingGit) Commit(context.Context, []string, string) ([]configsync.Committed, error) {
	return nil, errors.New("a hook refused it")
}

func TestAFailedCommitLeavesTheWriteAndTellsTheOperator(t *testing.T) {
	f := newFixture(t)
	gitSourced(t, f)
	f.svc.Git = failingGit{}
	out, err := f.svc.Write(context.Background(), access.Agent("admin"), "set_tag", config.TagChange("new", map[string]any{}))
	require.NoError(t, err)
	require.Error(t, out.CommitErr)
	assert.Contains(t, out.Result.Note, "not committed")
	assert.Contains(t, f.read(t), "new:")
	require.NotEmpty(t, f.warns)
	assert.Contains(t, f.warns[0], "not committed")
}

func TestAFolderNotGitSourcedMakesNoCommit(t *testing.T) {
	f := newFixture(t)
	// A git repository above the temporary directory is not the folder's.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(f.dir))
	f.svc.Git = failingGit{}
	out, err := f.svc.Write(context.Background(), access.Agent("admin"), "set_tag", config.TagChange("new", map[string]any{}))
	require.NoError(t, err)
	assert.Empty(t, out.Commits)
	require.NoError(t, out.CommitErr)
	assert.Empty(t, out.Result.Note)
}

func TestABadChangeIsRefusedWholeBeforeTheGate(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.Write(context.Background(), access.Agent("admin"), "set_tag", config.TagChange("new", map[string]any{"node": "everything"}))
	require.ErrorIs(t, err, ErrInvalid)
	_, err = f.svc.Write(context.Background(), access.Agent("root"), "set_attachment", config.PersonChange("alice", func(p *config.Person) error {
		p.Attachments = map[string]string{"forge": "tok"}
		return nil
	}))
	require.ErrorIs(t, err, ErrInvalid, "an attachment's value is the operator's to set")
	assert.Empty(t, f.gate.reqs)

	out, err := f.svc.Write(context.Background(), access.Agent("admin"), "set_tag", config.TagChange("upkeep", map[string]any{"node": "admin"}))
	require.NoError(t, err)
	assert.True(t, out.Unchanged, "a change already so asks nothing")
	assert.Empty(t, f.gate.reqs)
}

func TestRestartAndUpdateAreNodeAdminActs(t *testing.T) {
	f := newFixture(t)
	f.gate.d = gate.Decision{Allow: true, Via: "mode", Reason: "the agent runs in skip mode"}
	out, err := f.svc.Act(context.Background(), access.Agent("admin"), "update", map[string]any{"version": "1.2.3", "kind": "ignored"})
	require.NoError(t, err)
	assert.Equal(t, "pao.node_admin.update", out.Action)
	assert.Contains(t, string(f.gate.reqs[0].Input), `"version":"1.2.3"`)
	assert.Contains(t, string(f.gate.reqs[0].Input), `"kind":"update"`, "the caller's detail never replaces what pao says")
	require.Len(t, f.warns, 1, "a mode's allow is no operator's answer")
	assert.Equal(t, "1.2.3", out.Detail["version"])

	// the gate's allow is an authorization, not a completion
	assert.Contains(t, f.log.String(), "node act authorized")
	assert.Contains(t, f.log.String(), "version=1.2.3")
	assert.NotContains(t, f.log.String(), "node changed")
	assert.NotContains(t, f.log.String(), "node act done")
	assert.Contains(t, f.warns[0], "pao.node_admin.update was authorized on the node for agent:admin")
	assert.Contains(t, f.warns[0], "It is not done yet")
	assert.Contains(t, f.warns[0], "version: 1.2.3")
	assert.NotContains(t, f.warns[0], "was done")

	// the caller reports what actually happened
	f.svc.Finish(context.Background(), access.Agent("admin"), out, errors.New("download failed; rolled back"))
	require.Len(t, f.warns, 2)
	assert.Contains(t, f.warns[1], "pao.node_admin.update, asked for by agent:admin, failed: download failed; rolled back")
	assert.Contains(t, f.warns[1], "version: 1.2.3")
	assert.Contains(t, f.log.String(), "node act failed")
	assert.NotContains(t, f.log.String(), "node act done")

	f.svc.Finish(context.Background(), access.Agent("admin"), out, nil)
	require.Len(t, f.warns, 3, "the operator, told it was allowed unseen, is told it was done")
	assert.Contains(t, f.warns[2], "pao.node_admin.update, asked for by agent:admin, was done.")
	assert.Contains(t, f.warns[2], "version: 1.2.3")
	assert.Contains(t, f.log.String(), "node act done")

	// an act the operator answered is not repeated to them once done, but a failure is
	f.gate.d = gate.Decision{Allow: true, Via: "operator", Reason: "approved"}
	out, err = f.svc.Act(context.Background(), access.Agent("admin"), "restart", nil)
	require.NoError(t, err)
	require.Len(t, f.warns, 3)
	f.svc.Finish(context.Background(), access.Agent("admin"), out, nil)
	require.Len(t, f.warns, 3)
	f.svc.Finish(context.Background(), access.Agent("admin"), out, errors.New("did not come up"))
	require.Len(t, f.warns, 4)
	assert.Contains(t, f.warns[3], "failed: did not come up")

	_, err = f.svc.Act(context.Background(), access.Agent("none"), "restart", nil)
	require.ErrorIs(t, err, ErrForbidden)
}

func TestTheShippedGroupsPlaceTheActsAtTheirLevels(t *testing.T) {
	byName := map[string]gate.Group{}
	for _, g := range gate.ShippedGroups() {
		byName[g.Name] = g
	}
	assert.Equal(t, gate.Red, byName["node-root"].Level)
	assert.Equal(t, gate.Yellow, byName["node-admin"].Level)
	assert.Equal(t, []string{gate.NodeRootActions}, byName["node-root"].Tools)
	assert.Equal(t, "pao.node_root.x", Action(config.NodeRoot, "x"))
	assert.Equal(t, "pao.node_admin.x", Action(config.NodeAdmin, "x"))
}

func mustLoad(t *testing.T, pao string) *config.Config {
	t.Helper()
	cfg, err := config.Load(pao)
	require.NoError(t, err)
	return cfg
}

func TestAReadAllowedUnaskedIsLoggedButNotToldToTheOperator(t *testing.T) {
	f := newFixture(t)
	f.gate.d = gate.Decision{Allow: true, Via: "rule", Reason: "read actions are allowed"}
	for _, name := range []string{"", "upkeep"} {
		_, err := f.svc.ReadTag(context.Background(), access.Agent("admin"), name)
		require.NoError(t, err, name)
	}
	_, err := f.svc.ReadTag(context.Background(), access.Agent("admin"), "missing")
	require.Error(t, err)
	assert.Empty(t, f.warns, "a read changes nothing, so the operator is not told of it")
	require.Len(t, f.gate.reqs, 3)
	for _, r := range f.gate.reqs {
		assert.Equal(t, "pao.node_admin.read_tag", r.Tool)
	}
	assert.Contains(t, f.log.String(), "node act done")
	assert.Contains(t, f.log.String(), "node act failed")

	// an act that is not a read, let through unasked, is still told
	_, err = f.svc.Act(context.Background(), access.Agent("admin"), "restart_node", nil)
	require.NoError(t, err)
	assert.NotEmpty(t, f.warns)
}

func TestAProfileOutsideTheFolderStillNeedsTheFolderCommittable(t *testing.T) {
	f := newFixture(t)
	external := filepath.Join(t.TempDir(), "profiles")
	require.NoError(t, os.MkdirAll(external, 0o755))
	// A git repository above the temporary directory is not the profiles'.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(filepath.Dir(external)))
	require.NoError(t, os.WriteFile(f.pao, []byte(strings.Replace(paoYAML, "profiles_dir: profiles", "profiles_dir: "+external, 1)), 0o600))
	origin := gitSourced(t, f)
	git(t, f.dir, "checkout", "-q", "--detach")
	draft := filepath.Join(external, "draft.yaml")
	c := config.EditProfile(config.Create, "draft", "backend: claude\ninherit: [instructions, mcp, skills, settings, memory]\nstartup: {command: run, ready_timeout: 5s}\ntranscript: {format: claude-code}\n")

	_, err := f.svc.Write(context.Background(), access.Agent("root"), "edit_profile", c)
	require.ErrorIs(t, err, ErrGitSourced, "a pinned folder refuses a profile written outside it")
	assert.Empty(t, f.gate.reqs)
	assert.NoFileExists(t, draft)

	git(t, f.dir, "checkout", "-q", "main")
	head := git(t, f.dir, "rev-parse", "HEAD")
	out, err := f.svc.Write(context.Background(), access.Agent("root"), "edit_profile", c)
	require.NoError(t, err)
	assert.FileExists(t, draft)
	assert.Empty(t, out.Commits, "only the files written are committed, and none is in git")
	require.NoError(t, out.CommitErr)
	assert.Equal(t, head, git(t, f.dir, "rev-parse", "HEAD"))
	assert.Equal(t, head, git(t, origin, "rev-parse", "main"))
}

func TestAPushBehindTheRemoteSaysSyncReplaysIt(t *testing.T) {
	f := newFixture(t)
	origin := gitSourced(t, f)
	other := filepath.Join(t.TempDir(), "other")
	git(t, filepath.Dir(other), "clone", "-q", origin, other)
	git(t, other, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "ahead")
	git(t, other, "push", "-q", "origin", "main")
	out, err := f.svc.Write(context.Background(), access.Agent("admin"), "set_tag", config.TagChange("new", map[string]any{}))
	require.NoError(t, err)
	require.Len(t, out.Commits, 1)
	assert.False(t, out.Commits[0].Pushed)
	assert.Contains(t, out.Result.Note, "replays it on the remote's commits")
	assert.NotContains(t, out.Result.Note, "'pao config sync' pushes it", "sync replays a diverged folder's commits rather than pushing them as they are")
}
