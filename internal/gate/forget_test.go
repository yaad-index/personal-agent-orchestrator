package gate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
)

// storedPolicy writes rules as a policy file and loads it.
func storedPolicy(t *testing.T, rules []Rule) (*Policy, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.json")
	b, err := json.Marshal(rules)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, b, 0o600))
	p, err := LoadPolicy(path)
	require.NoError(t, err)
	return p, path
}

func fileRules(t *testing.T, path string) []Rule {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	var out []Rule
	require.NoError(t, json.Unmarshal(b, &out))
	return out
}

var (
	uname     = action.Command{Binary: "uname", Args: []string{"-s"}}
	fridgeOff = Rule{Tool: "pao.home__TurnOff", Match: "(?i)fridge", Effect: EffectDeny, Source: "config"}
	byHand    = Rule{Tool: "pao.books__search", Match: `^\{"q":"x"\}$`, Effect: EffectAllow, Source: "config"}
	approved  = Rule{Tool: "pao.books__search", Match: `^\{"q":"x"\}$`, Effect: EffectAllow, Source: SourceOperator}
	askAlways = Rule{Tool: "pao.books__mark", Effect: EffectAsk, Source: SourceOperator}
	approvedC = Rule{Tool: action.ShellTool, Command: &uname, Effect: EffectAllow, Source: SourceOperator}
)

func TestRememberedListsTheOperatorsApprovalsAlone(t *testing.T) {
	p, _ := storedPolicy(t, []Rule{fridgeOff, byHand, approved, askAlways, approvedC})

	got := p.Remembered()

	require.Len(t, got, 2, "a deny, an ask, a rule written by hand and the builtin rules are not approvals")
	assert.Equal(t, approved.Tool, got[0].Tool)
	assert.Equal(t, approved.Match, got[0].Match)
	require.NotNil(t, got[1].Command)
	assert.Equal(t, uname.Canonical(), got[1].Command.Canonical())
}

func TestForgetTakesBackAnApprovalAndKeepsEveryOtherRule(t *testing.T) {
	p, path := storedPolicy(t, []Rule{fridgeOff, approved, approvedC})
	input := `{"q":"x"}`
	_, ok := p.Lookup(approved.Tool, input)
	require.True(t, ok)

	changed, err := p.Forget(approved.Tool, approved.Match, nil, ScopeExact)

	require.NoError(t, err)
	assert.True(t, changed)
	_, ok = p.Lookup(approved.Tool, input)
	assert.False(t, ok, "the forgotten approval no longer allows the call")
	assert.True(t, p.AdmitsCommands(action.ShellTool, []action.Command{uname}), "the other approval stays")
	_, denied := p.Denies(fridgeOff.Tool, `{"name":"fridge"}`)
	assert.True(t, denied, "the deny stays")
	stored := fileRules(t, path)
	require.Len(t, stored, 2)
	assert.Equal(t, fridgeOff.Match, stored[0].Match, "the file keeps the other rules in their order")
	assert.NotNil(t, stored[1].Command)
}

func TestForgetTakesBackACommandApproval(t *testing.T) {
	p, path := storedPolicy(t, []Rule{approvedC, fridgeOff})

	changed, err := p.Forget(action.ShellTool, "", &action.Command{Binary: "uname", Args: []string{"-s"}}, ScopeExact)

	require.NoError(t, err)
	assert.True(t, changed)
	assert.False(t, p.AdmitsCommands(action.ShellTool, []action.Command{uname}))
	assert.Equal(t, []Rule{fridgeOff}, stripCompiled(fileRules(t, path)))
}

func TestForgetMatchesTheCommandWhole(t *testing.T) {
	p, path := storedPolicy(t, []Rule{approvedC})
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	for name, c := range map[string]action.Command{
		"other args": {Binary: "uname", Args: []string{"-a"}},
		"as root":    {Binary: "uname", Args: []string{"-s"}, Sudo: true},
		"elsewhere":  {Binary: "uname", Args: []string{"-s"}, Host: "h"},
	} {
		changed, err := p.Forget(action.ShellTool, "", &c, ScopeExact)
		require.NoError(t, err, name)
		assert.False(t, changed, name)
	}
	changed, err := p.Forget(action.ShellTool, "", nil, ScopeExact)
	require.NoError(t, err)
	assert.False(t, changed, "a match is not a command")
	assert.True(t, p.AdmitsCommands(action.ShellTool, []action.Command{uname}))
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, before, after, "nothing forgotten, nothing written")
}

func TestForgetNeverTouchesARuleThatIsNotAnApproval(t *testing.T) {
	p, path := storedPolicy(t, []Rule{fridgeOff, byHand, askAlways})
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	for _, r := range []Rule{fridgeOff, byHand, askAlways} {
		changed, err := p.Forget(r.Tool, r.Match, nil, ScopeExact)
		require.NoError(t, err)
		assert.False(t, changed, r.Tool)
	}
	changed, err := p.Forget("Read", "", nil, ScopeExact)
	require.NoError(t, err)
	assert.False(t, changed, "a builtin rule is not an approval")

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, before, after)
	_, denied := p.Denies(fridgeOff.Tool, `{"name":"fridge"}`)
	assert.True(t, denied)
	_, asks := p.Asks(askAlways.Tool, `{}`)
	assert.True(t, asks)
}

func TestForgetTakesEveryCopy(t *testing.T) {
	p, path := storedPolicy(t, []Rule{approved, fridgeOff, approved})

	changed, err := p.Forget(approved.Tool, approved.Match, nil, ScopeExact)

	require.NoError(t, err)
	assert.True(t, changed)
	assert.Empty(t, p.Remembered())
	assert.Equal(t, []Rule{fridgeOff}, stripCompiled(fileRules(t, path)))
}

func TestForgetThatCannotWriteChangesNothing(t *testing.T) {
	p, _ := storedPolicy(t, []Rule{approved})
	blocker := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))
	p.path = filepath.Join(blocker, "policy.json")

	changed, err := p.Forget(approved.Tool, approved.Match, nil, ScopeExact)

	require.Error(t, err)
	assert.False(t, changed)
	_, ok := p.Lookup(approved.Tool, `{"q":"x"}`)
	assert.True(t, ok, "an approval whose removal was not written stays in effect")
}

func TestARememberedApprovalCanBeForgotten(t *testing.T) {
	p, _ := storedPolicy(t, nil)
	require.NoError(t, p.Remember("pao.books__search", `{"q":"y"}`))
	require.NoError(t, p.RememberCommands(action.ShellTool, []action.Command{uname}, ScopeExact))
	got := p.Remembered()
	require.Len(t, got, 2)

	for _, r := range got {
		changed, err := p.Forget(r.Tool, r.Match, r.Command, ScopeExact)
		require.NoError(t, err)
		assert.True(t, changed)
	}

	assert.Empty(t, p.Remembered())
	_, ok := p.Lookup("pao.books__search", `{"q":"y"}`)
	assert.False(t, ok)
}

func stripCompiled(rs []Rule) []Rule {
	for i := range rs {
		rs[i].re = nil
	}
	return rs
}

func TestForgetTakesBackOnlyTheNamedToolsApproval(t *testing.T) {
	other := approved
	other.Tool = "pao.books__mark"
	otherC := approvedC
	otherC.Tool = "pao.exec"
	p, _ := storedPolicy(t, []Rule{approved, other, approvedC, otherC})

	changed, err := p.Forget(approved.Tool, approved.Match, nil, ScopeExact)
	require.NoError(t, err)
	assert.True(t, changed)
	changed, err = p.Forget(action.ShellTool, "", &uname, ScopeExact)
	require.NoError(t, err)
	assert.True(t, changed)

	got := p.Remembered()
	require.Len(t, got, 2, "the same match or command on another tool stays")
	assert.Equal(t, "pao.books__mark", got[0].Tool)
	assert.Equal(t, "pao.exec", got[1].Tool)
}

func TestFencesAreTheStoredDenyAndAskRulesInOrder(t *testing.T) {
	path := writePolicy(t, `[
		{"tool":"pao.books__search","match":"^x$","effect":"allow","source":"operator"},
		{"tool":"pao.home__TurnOff","match":"(?i)fridge","effect":"deny","source":"config"},
		{"tool":"Bash","command":{"binary":"uptime"},"effect":"allow","source":"operator"},
		{"tool":"pao.home__TurnOn","match":"heater","effect":"ask"},
		{"tool":"Write","risk":"private"}
	]`)
	p, err := LoadPolicy(path, Rule{Tool: "pao.lab__x", Effect: EffectDeny})
	require.NoError(t, err)
	got := p.Fences()
	require.Len(t, got, 2, "approvals, risk levels and the node's own rules are not stored fences")
	assert.Equal(t, Rule{Tool: "pao.home__TurnOff", Match: "(?i)fridge", Effect: EffectDeny, Source: "config"}, got[0])
	assert.Equal(t, Rule{Tool: "pao.home__TurnOn", Match: "heater", Effect: EffectAsk}, got[1])

	require.NoError(t, p.Remember("pao.home__TurnOff", `{"name":"lamp"}`))
	assert.Len(t, p.Fences(), 2, "an approval written back is no fence")
}

func TestTheSameApprovalAnsweredAlwaysTwiceIsRememberedOnce(t *testing.T) {
	p, path := storedPolicy(t, nil)

	require.NoError(t, p.Remember("pao.books__search", `{"q":"x"}`))
	require.NoError(t, p.Remember("pao.books__search", `{"q":"x"}`))

	assert.Len(t, p.Remembered(), 1)
	stored := 0
	for _, r := range fileRules(t, path) {
		if r.remembered() && r.Tool == "pao.books__search" {
			stored++
		}
	}
	assert.Equal(t, 1, stored, "the file holds the approval once")
}

func TestAnApprovalStoredTwiceIsListedOnceAndForgottenWhole(t *testing.T) {
	date := action.Command{Binary: "date"}
	approvedD := Rule{Tool: action.ShellTool, Command: &date, Effect: EffectAllow, Source: SourceOperator}
	p, path := storedPolicy(t, []Rule{approved, fridgeOff, approved, approvedC, approvedC, approvedD})

	got := p.Remembered()

	require.Len(t, got, 3, "each approval is listed once, however often the file holds it, and two commands are two")
	changed, err := p.Forget(approved.Tool, approved.Match, nil, ScopeExact)
	require.NoError(t, err)
	assert.True(t, changed)
	require.Len(t, p.Remembered(), 2)
	for _, r := range fileRules(t, path) {
		assert.False(t, r.remembered() && r.Command == nil, "no copy of the forgotten approval is left")
	}
}
