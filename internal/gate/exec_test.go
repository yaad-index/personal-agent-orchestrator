package gate

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
)

// oneGrant is the grant behind every exec tool here: uptime admitted, reboot
// denied, anything else not admitted.
type oneGrant struct{ calls []string }

func (g *oneGrant) Scope(tool string, cmds []action.Command) action.Outcome {
	g.calls = append(g.calls, tool)
	grant := action.Grant{Host: "web1", User: "deploy",
		Allow: []action.Allow{{Binary: "uptime"}, {Binary: "reboot"}},
		Deny:  []action.Deny{{Binary: "reboot"}}}
	return action.Check(action.At(cmds, "web1", "deploy"), []action.Grant{grant})
}

type coverAll struct{ c Coverage }

func (s coverAll) Covers(context.Context, string, string) (Coverage, string) { return s.c, "" }

const execTool = "pao.exec__web1"

func execReq(line string) Request {
	b, _ := json.Marshal(map[string]string{"command": line})
	return req(execTool, string(b))
}

func TestAnExecCommandTheGrantDeniesIsRefusedEvenUnderStandingAuthorization(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true}}
	g, _ := newGate(t, "", &fakeJudge{v: VerdictAllow}, asker)
	g.Grants = &oneGrant{}
	g.Standing = coverAll{Covered}
	d := g.Decide(context.Background(), execReq("reboot"))
	assert.False(t, d.Allow)
	assert.Equal(t, "grant", d.Via)
	assert.Contains(t, d.Reason, "denied")
	assert.Contains(t, d.Reason, `"reboot"`)
	assert.Empty(t, asker.asked(), "refused outright, never asked")
}

func TestStandingAuthorizationNeverRunsACommandTheGrantDoesNotAdmit(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: false}}
	judge := &fakeJudge{v: VerdictAllow}
	g, _ := newGate(t, "", judge, asker)
	g.Grants = &oneGrant{}
	g.Standing = coverAll{Covered}
	d := g.Decide(context.Background(), execReq("rm -rf /"))
	assert.False(t, d.Allow)
	assert.Equal(t, "operator", d.Via, "the tool being in the task's scope does not admit what it runs")
	assert.Zero(t, judge.calls, "nor does a judge")
	require.Len(t, asker.notes, 1)
	assert.Contains(t, asker.notes[0], "the grant does not admit it")
	assert.Contains(t, asker.notes[0], `"rm"`)
}

func TestAnAdmittedExecCommandRunsUnaskedOnlyUnderStandingAuthorization(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: false}}
	g, _ := newGate(t, "", nil, asker)
	g.Grants = &oneGrant{}
	g.Standing = coverAll{Covered}
	d := g.Decide(context.Background(), execReq("uptime"))
	assert.True(t, d.Allow)
	assert.Equal(t, "standing", d.Via)

	g.Standing = coverAll{Refused}
	d = g.Decide(context.Background(), execReq("uptime"))
	assert.False(t, d.Allow)
	assert.Equal(t, "standing", d.Via, "a task whose authorization no longer holds")

	g.Standing = coverAll{NotCovered}
	d = g.Decide(context.Background(), execReq("uptime"))
	assert.False(t, d.Allow)
	assert.Equal(t, "operator", d.Via, "with no standing authorization, the operator is asked, as for any action")
	assert.Empty(t, asker.notes[len(asker.notes)-1], "an admitted command carries no note")

	judge := &fakeJudge{v: VerdictAllow}
	g.Judge = judge
	d = g.Decide(context.Background(), execReq("uptime"))
	assert.Equal(t, "judge", d.Via, "an admitted command goes the usual way, a judge first")
}

func TestAlwaysRemembersAnExecCommandForThatToolAlone(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true, Remember: true}}
	g, path := newGate(t, "", nil, asker)
	g.Grants = &oneGrant{}
	d := g.Decide(context.Background(), execReq("df -h"))
	assert.True(t, d.Allow)
	assert.Equal(t, "operator", d.Via)

	d = g.Decide(context.Background(), execReq("df  -h"))
	assert.True(t, d.Allow)
	assert.Equal(t, "rule", d.Via, "remembered by its components")
	assert.Len(t, asker.asked(), 1)

	other := execReq("df -h")
	other.Tool = "pao.exec__web2"
	asker.ans = Answer{Allow: false}
	d = g.Decide(context.Background(), other)
	assert.Equal(t, "operator", d.Via, "another grant's tool is another tool")

	b, err := os.ReadFile(path)
	require.NoError(t, err)
	var rules []Rule
	require.NoError(t, json.Unmarshal(b, &rules))
	require.Len(t, rules, 1)
	assert.Equal(t, execTool, rules[0].Tool)
	assert.Equal(t, "df", rules[0].Command.Binary)
}

func TestARememberedExecCommandIsStillRefusedWhenTheGrantDeniesIt(t *testing.T) {
	stored := `[{"tool":"pao.exec__web1","command":{"binary":"reboot"},"effect":"allow","source":"operator"}]`
	g, _ := newGate(t, stored, nil, &fakeAsker{ans: Answer{Allow: true}})
	g.Grants = &oneGrant{}
	d := g.Decide(context.Background(), execReq("reboot"))
	assert.False(t, d.Allow, "the not-allowed set comes before any allow")
	assert.Equal(t, "grant", d.Via)
}

func TestAnExecCommandPaoCannotResolveIsAskedAndNeverRemembered(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true, Remember: true}}
	g, path := newGate(t, "", nil, asker)
	grants := &oneGrant{}
	g.Grants = grants
	g.Standing = coverAll{Covered}
	d := g.Decide(context.Background(), execReq("uptime; reboot"))
	assert.True(t, d.Allow)
	assert.Contains(t, d.Reason, "for this once")
	assert.Contains(t, asker.notes[0], "one simple command")
	assert.Empty(t, grants.calls, "nothing to check against the grant")
	_, err := os.Stat(path)
	assert.True(t, os.IsNotExist(err))

	g.Asker = &fakeAsker{block: true}
	g.AskTimeout = 10e6
	d = g.Decide(context.Background(), execReq("echo $HOME"))
	assert.Equal(t, "closed", d.Via)
	assert.Contains(t, d.Reason, "expansion")
}

func TestWithoutGrantsEveryExecCallIsRefused(t *testing.T) {
	g, _ := newGate(t, "", nil, &fakeAsker{ans: Answer{Allow: true}})
	d := g.Decide(context.Background(), execReq("uptime"))
	assert.False(t, d.Allow)
	assert.Equal(t, "closed", d.Via)
}

func TestDenyAndAskRulesFenceAnExecToolToo(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true, Remember: true}}
	g, _ := newGate(t, `[
		{"tool":"pao.exec__web1","match":"uptime -s","effect":"deny","source":"config"},
		{"tool":"pao.exec__web1","match":"uptime -p","effect":"ask","source":"config"}
	]`, nil, asker)
	g.Grants = &oneGrant{}
	g.Standing = coverAll{Covered}
	assert.Equal(t, "rule", g.Decide(context.Background(), execReq("uptime -s")).Via)
	d := g.Decide(context.Background(), execReq("uptime -p"))
	assert.Contains(t, d.Reason, "for this once", "an ask rule asks ahead of standing authorization")
}

func TestTheOperatorsExecCallIsRefusedOnlyByADeny(t *testing.T) {
	g, _ := newGate(t, `[{"tool":"pao.exec__web1","match":"uptime -s","effect":"deny","source":"config"}]`, nil, nil)
	g.Grants = &oneGrant{}
	for line, want := range map[string]bool{
		"reboot":     true,  // the grant's not-allowed set binds the operator
		"uptime -s":  true,  // so does a deny rule
		"rm -rf /x":  false, // not admitted: the operator's own call is not asked
		"uptime; ls": false, // unresolved: likewise
	} {
		reason, denied := g.Denied(execTool, json.RawMessage(`{"command":`+mustJSON(line)+`}`))
		assert.Equal(t, want, denied, line)
		if line == "reboot" {
			assert.Contains(t, reason, `"reboot"`)
		}
	}
	g.Grants = nil
	_, denied := g.Denied(execTool, json.RawMessage(`{"command":"reboot"}`))
	assert.False(t, denied, "with no grants there is no not-allowed set to bind")
}

func TestACommandRuleMayBeForAnExecTool(t *testing.T) {
	_, err := LoadPolicy(writePolicy(t, `[{"tool":"pao.exec__web1","command":{"binary":"df"},"effect":"allow"}]`))
	assert.NoError(t, err)
	_, err = LoadPolicy(writePolicy(t, `[{"tool":"pao.ha__x","command":{"binary":"df"},"effect":"allow"}]`))
	assert.Error(t, err)
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func scriptReq(sha string, others bool) Request {
	b, _ := json.Marshal(map[string]any{"command": "bash --dry", "script": "m.sh", "script_sha256": sha, "script_runs_others": others})
	r := req(execTool, string(b))
	r.Attached = "apt-get update\n"
	return r
}

func TestAScriptIsAskedWithItsTextAndAlwaysBindsToItsHash(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true, Remember: true}}
	g, path := newGate(t, "", nil, asker)
	g.Grants = &oneGrant{}
	g.Standing = coverAll{Covered}
	d := g.Decide(context.Background(), scriptReq("aaaa", false))
	assert.True(t, d.Allow)
	assert.Equal(t, "operator", d.Via, "a script is never admitted by a grant's rules, standing or not")
	assert.Contains(t, asker.notes[0], "a script")
	assert.Equal(t, "apt-get update\n", asker.attached[0], "the operator reads what it runs")

	d = g.Decide(context.Background(), scriptReq("aaaa", false))
	assert.Equal(t, "rule", d.Via, "the same bytes and arguments, remembered")
	asker.ans = Answer{Allow: false}
	d = g.Decide(context.Background(), scriptReq("bbbb", false))
	assert.Equal(t, "operator", d.Via, "an edited script is another action")

	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"script": "sha256:aaaa"`)
}

func TestAScriptThatRunsOtherFilesIsNeverRemembered(t *testing.T) {
	stored := `[{"tool":"pao.exec__web1","command":{"binary":"bash","script":"sha256:cccc","args":["--dry"]},"effect":"allow"}]`
	asker := &fakeAsker{ans: Answer{Allow: true, Remember: true}}
	g, path := newGate(t, stored, nil, asker)
	g.Grants = &oneGrant{}
	d := g.Decide(context.Background(), scriptReq("cccc", true))
	assert.Equal(t, "operator", d.Via, "not even by a rule written by hand")
	assert.Contains(t, d.Reason, "for this once")
	assert.Contains(t, asker.notes[0], "cannot be remembered")
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(b), `"tool"`), "nothing written")
}

func TestAScriptOnTheHostNamedByItsPathIsNeverRemembered(t *testing.T) {
	stored := `[{"tool":"pao.exec__web1","command":{"binary":"bash","script":"/opt/m.sh"},"effect":"allow"}]`
	asker := &fakeAsker{ans: Answer{Allow: true, Remember: true}}
	g, path := newGate(t, stored, nil, asker)
	g.Grants = &oneGrant{}
	d := g.Decide(context.Background(), execReq("bash /opt/m.sh"))
	assert.Equal(t, "operator", d.Via, "not even by a rule written by hand")
	assert.Contains(t, d.Reason, "for this once")
	assert.Contains(t, asker.notes[0], "does not fix the bytes it runs")
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(b), `"tool"`), "nothing written")
}
