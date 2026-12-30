package gate

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
)

// approve answers the first question about line "always" with scope, and
// returns the gate.
func approve(t *testing.T, line string, scope Scope) (*Gate, *fakeAsker, string) {
	t.Helper()
	asker := &fakeAsker{ans: Answer{Allow: true, Remember: true, Scope: scope}}
	g, path := newGate(t, "", nil, asker)
	d := g.Decide(context.Background(), bash(line))
	require.True(t, d.Allow, line)
	require.Equal(t, "approved by the operator", d.Reason, line)
	asker.ans = Answer{Allow: false}
	return g, asker, path
}

// decided says how the gate decides line now.
func decided(g *Gate, line string) string {
	return g.Decide(context.Background(), bash(line)).Via
}

// "Always" alone remembers exactly the command, as before.
func TestAnAlwaysRemembersExactlyTheCommandByDefault(t *testing.T) {
	g, _, _ := approve(t, "make test", ScopeExact)
	assert.Equal(t, "rule", decided(g, "make test"))
	assert.Equal(t, "operator", decided(g, "make build"))
	assert.Equal(t, "operator", decided(g, "make"))
}

// "Always any" remembers the program with any arguments, and nothing else
// of the command changes (ADR-0091).
func TestAnAlwaysForAnyArgumentsCoversThemAndOnlyThem(t *testing.T) {
	g, _, _ := approve(t, "make test", ScopeAny)
	for _, line := range []string{"make test", "make build", "make", "make -j4 all", "cd x && make test"} {
		if line == "cd x && make test" {
			// cd is not remembered: only make was approved
			assert.Equal(t, "operator", decided(g, line), line)
			continue
		}
		assert.Equal(t, "rule", decided(g, line), line)
	}
	for _, line := range []string{"make test > out", "nice make test", "A=1 make test", "ssh h make test", "/usr/bin/make test", "cmake test"} {
		assert.Equal(t, "operator", decided(g, line), line)
	}
}

// No scope remembers a command "with its options": nothing in a command's
// words says which is its subcommand (git --no-pager log, git -C dir log), so
// such a rule could cover git push (ADR-0091 point 1).
func TestThereIsNoScopeByOptions(t *testing.T) {
	_, ok := ParseScope("flags")
	assert.False(t, ok)
	assert.False(t, Scope("flags").Valid())
}

// What a scoped rule keeps of the command is what it covers: all its
// arguments, or none.
func TestAScopedRuleKeepsWhatItsScopeCovers(t *testing.T) {
	for scope, want := range map[Scope]string{
		ScopeExact: `{"tool":"Bash","effect":"allow","source":"operator","command":{"binary":"make","args":["-C","src","-j","4","test"]}}`,
		ScopeAny:   `{"tool":"Bash","effect":"allow","source":"operator","command":{"binary":"make"},"scope":"any"}`,
	} {
		_, _, path := approve(t, "make -C src -j 4 test", scope)
		stored, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.JSONEq(t, "["+want+"]", string(stored), "%q", scope)
		again, err := LoadPolicy(path)
		require.NoError(t, err, "%q: a scoped rule loads", scope)
		assert.Equal(t, scope, again.Remembered()[0].Scope)
	}
}

// A rule already as wide covers a narrower "always"; a narrower one does not
// stop a wider one being remembered.
func TestAnAlwaysAddsNothingARuleAsWideAlreadyCovers(t *testing.T) {
	p, _ := newPolicy(t, "")
	mk := []action.Command{{Binary: "make", Args: []string{"test"}}}
	require.NoError(t, p.RememberCommands(action.ShellTool, mk, ScopeExact))
	require.NoError(t, p.RememberCommands(action.ShellTool, mk, ScopeAny))
	require.NoError(t, p.RememberCommands(action.ShellTool, mk, ScopeExact))
	require.NoError(t, p.RememberCommands(action.ShellTool, mk, ScopeAny))
	var scopes []Scope
	for _, r := range p.Remembered() {
		scopes = append(scopes, r.Scope)
	}
	assert.Equal(t, []Scope{ScopeExact, ScopeAny}, scopes)

	// an exact rule for the command with no arguments is not as wide as any
	bare := []action.Command{{Binary: "ls"}}
	require.NoError(t, p.RememberCommands(action.ShellTool, bare, ScopeExact))
	require.NoError(t, p.RememberCommands(action.ShellTool, bare, ScopeAny))
	assert.True(t, p.AdmitsCommands(action.ShellTool, []action.Command{{Binary: "ls", Args: []string{"-la"}}}))
	assert.Len(t, p.Remembered(), 4, "the exact and the any rule for ls are two approvals")
	assert.Error(t, p.RememberCommands(action.ShellTool, mk, "binary"))
}

// Only a command is remembered with a scope: any other approval asked for one
// is allowed this once.
func TestAScopeForAnythingButACommandAllowsItOnce(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true, Remember: true, Scope: ScopeAny}}
	g, path := newGate(t, "", nil, asker)
	d := g.Decide(context.Background(), req("pao.books__search", `{"q":"x"}`))
	assert.True(t, d.Allow)
	assert.Contains(t, d.Reason, "for this once")
	_, err := os.Stat(path)
	assert.True(t, os.IsNotExist(err), "nothing remembered")

	asker.ans.Scope = ScopeExact
	d = g.Decide(context.Background(), req("pao.books__search", `{"q":"x"}`))
	assert.Equal(t, "approved by the operator", d.Reason, "exactly, as before")
}

// The question names the programs a wider "always" would remember only when it
// may remember them.
func TestTheQuestionNamesTheProgramsAWiderAlwaysCovers(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: false}}
	g, _ := newGate(t, `[{"tool":"Bash","match":"reboot","effect":"ask","source":"config"}]`, nil, asker)
	for _, line := range []string{"cd x && make test && make lint", "./build.sh", "systemctl reboot"} {
		g.Decide(context.Background(), bash(line))
	}
	assert.Equal(t, [][]string{{"cd", "make"}, nil, nil}, asker.binaries,
		"none for a program named by its path, which is never remembered, nor where an ask rule asks")
}

// A scope on anything but a remembered approval of a command fails loading.
func TestAStoredScopeIsCheckedOnLoad(t *testing.T) {
	for _, stored := range []string{
		`[{"tool":"pao.books__search","effect":"allow","source":"operator","match":"x","scope":"any"}]`,
		`[{"tool":"Bash","effect":"deny","source":"config","command":{"binary":"make"},"scope":"binary"}]`,
		`[{"tool":"Bash","effect":"ask","source":"config","command":{"binary":"make"},"scope":"any"}]`,
	} {
		path := t.TempDir() + "/policy.json"
		require.NoError(t, os.WriteFile(path, []byte(stored), 0o600))
		_, err := LoadPolicy(path)
		assert.Error(t, err, stored)
	}
}

// A remembered approval with a scope this pao does not know, as a later pao
// leaves after a rollback, is a lapsed grant: it is dropped and reported, and
// the rest of the policy loads (#405).
func TestARememberedApprovalWithAnUnknownScopeIsDropped(t *testing.T) {
	path := t.TempDir() + "/policy.json"
	require.NoError(t, os.WriteFile(path, []byte(`[
		{"tool":"Bash","effect":"allow","source":"operator","command":{"binary":"make"},"scope":"binary"},
		{"tool":"Bash","effect":"allow","source":"operator","command":{"binary":"ls"},"scope":"any"},
		{"tool":"pao.home__TurnOff","match":"(?i)fridge","effect":"deny","source":"config"},
		{"tool":"Bash","effect":"allow","source":"operator","command":{"binary":"git","args":["status"]},"scope":"flags"}
	]`), 0o600))
	p, err := LoadPolicy(path)
	require.NoError(t, err)
	require.Len(t, p.Dropped, 2)
	assert.Equal(t, []string{"make", "git"}, []string{p.Dropped[0].Command.Binary, p.Dropped[1].Command.Binary})
	require.Len(t, p.Remembered(), 1, "the approval with a known scope stays")
	assert.Equal(t, ScopeAny, p.Remembered()[0].Scope)
	_, denied := p.Denies("pao.home__TurnOff", `{"name":"fridge"}`)
	assert.True(t, denied, "every other rule stays")

	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(b), `"make"`, "and gone from the file")
	assert.NotContains(t, string(b), `"flags"`)
	again, err := LoadPolicy(path)
	require.NoError(t, err)
	assert.Empty(t, again.Dropped, "reported once")
}

// Taking back a scoped approval takes back that one alone.
func TestForgettingAScopedApprovalTakesBackThatOne(t *testing.T) {
	p, _ := newPolicy(t, "")
	mk := []action.Command{{Binary: "make", Args: []string{"test"}}}
	require.NoError(t, p.RememberCommands(action.ShellTool, mk, ScopeExact))
	require.NoError(t, p.RememberCommands(action.ShellTool, mk, ScopeAny))
	changed, err := p.Forget(action.ShellTool, "", &action.Command{Binary: "make"}, ScopeExact)
	require.NoError(t, err)
	assert.False(t, changed, "no exact approval of make with no arguments")
	changed, err = p.Forget(action.ShellTool, "", &action.Command{Binary: "make"}, ScopeAny)
	require.NoError(t, err)
	assert.True(t, changed)
	require.Len(t, p.Remembered(), 1)
	assert.Equal(t, ScopeExact, p.Remembered()[0].Scope)
	assert.True(t, p.AdmitsCommands(action.ShellTool, mk))
	assert.False(t, p.AdmitsCommands(action.ShellTool, []action.Command{{Binary: "make"}}))
}

// Every scope keeps the host an exec command runs on.
func TestAScopeKeepsTheHost(t *testing.T) {
	r := action.Command{Host: "web1", User: "deploy", Binary: "uptime"}
	assert.True(t, covers(r, ScopeAny, action.Command{Host: "web1", User: "deploy", Binary: "uptime", Args: []string{"-p"}}))
	assert.False(t, covers(r, ScopeAny, action.Command{Host: "web2", User: "deploy", Binary: "uptime"}))
	assert.False(t, covers(r, ScopeAny, action.Command{Host: "web1", User: "root", Binary: "uptime"}))
	assert.False(t, covers(action.Command{Binary: "bash", Script: "sha256:a"}, ScopeAny, action.Command{Binary: "bash", Script: "sha256:b"}), "nor another script's bytes")
}
