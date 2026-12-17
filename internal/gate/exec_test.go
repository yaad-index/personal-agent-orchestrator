package gate

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// oneGrant is the carried tags here: deploy@web1 and deploy@web2 reached,
// uptime admitted, reboot denied, anything else not admitted. Unattended,
// only web1's admits (attendedOnly names the hosts whose tags are not
// cleared for it); a deny holds either way.
type oneGrant struct {
	calls        []string
	attendedOnly map[string]bool
}

var reached = map[string]bool{"deploy@web1": true, "deploy@web2": true}

func (g *oneGrant) Reaches(_ access.Subject, t action.Target) bool { return reached[t.String()] }

func (g *oneGrant) Scope(_ access.Subject, cmds []action.Command, unattended bool) action.Outcome {
	host := cmds[0].Host
	g.calls = append(g.calls, host)
	grant := action.Grant{Host: host, User: "deploy",
		Allow: []action.Allow{{Binary: "uptime"}, {Binary: "reboot"}},
		Deny:  []action.Deny{{Binary: "reboot"}}}
	if !reached[cmds[0].User+"@"+host] {
		return action.Check(cmds, nil)
	}
	if unattended && g.attendedOnly[host] {
		grant.Allow = nil
	}
	return action.Check(cmds, []action.Grant{grant})
}

type coverAll struct{ c Coverage }

func (s coverAll) Covers(context.Context, string, string) (Coverage, string) { return s.c, "" }

const execTool = action.ExecAction

func execReq(line string) Request { return execOn("deploy@web1", line) }

func execOn(host, line string) Request {
	b, _ := json.Marshal(map[string]string{"command": line, "host": host})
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
	d := g.Decide(context.Background(), execReq("rm -r /srv/old"))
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

func TestAlwaysRemembersAnExecCommandForThatHostAlone(t *testing.T) {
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

	asker.ans = Answer{Allow: false}
	d = g.Decide(context.Background(), execOn("deploy@web2", "df -h"))
	assert.False(t, d.Allow)
	assert.Equal(t, "operator", d.Via, "an always on one host admits nothing on another")
	assert.Len(t, asker.asked(), 2)

	b, err := os.ReadFile(path)
	require.NoError(t, err)
	var rules []Rule
	require.NoError(t, json.Unmarshal(b, &rules))
	require.Len(t, rules, 1)
	assert.Equal(t, execTool, rules[0].Tool)
	assert.Equal(t, "df", rules[0].Command.Binary)
	assert.Equal(t, "web1", rules[0].Command.Host, "keyed on the host")
	assert.Equal(t, "deploy", rules[0].Command.User)
}

// An exec command remembered with any arguments is that, on that host alone,
// and the question names its program (ADR-0091).
func TestAnExecCommandRememberedWithAnyArgumentsStaysOnItsHost(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true, Remember: true, Scope: ScopeAny}}
	g, _ := newGate(t, "", nil, asker)
	g.Grants = &oneGrant{}
	assert.Equal(t, "operator", g.Decide(context.Background(), execReq("df -h")).Via)
	assert.Equal(t, [][]string{{"df"}}, asker.binaries)

	asker.ans = Answer{Allow: false}
	assert.Equal(t, "rule", g.Decide(context.Background(), execReq("df -i /var")).Via)
	assert.Equal(t, "operator", g.Decide(context.Background(), execOn("deploy@web2", "df -h")).Via)
}

func TestARememberedExecCommandRunsOnlyOnAHostACarriedTagNames(t *testing.T) {
	stored := `[{"tool":"pao.exec","command":{"host":"web9","user":"deploy","binary":"uptime"},"effect":"allow","source":"operator"}]`
	asker := &fakeAsker{ans: Answer{Allow: true}}
	g, _ := newGate(t, stored, &fakeJudge{v: VerdictAllow}, asker)
	g.Grants = &oneGrant{}
	g.Standing = coverAll{Covered}
	d := g.Decide(context.Background(), execOn("deploy@web9", "uptime"))
	assert.False(t, d.Allow)
	assert.Equal(t, "grant", d.Via)
	assert.Contains(t, d.Reason, "deploy@web9")
	assert.Empty(t, asker.asked(), "refused, never asked")

	d = g.Decide(context.Background(), execOn("ops@web1", "uptime"))
	assert.False(t, d.Allow, "another user on a reached address is another host")
	assert.Equal(t, "grant", d.Via)
}

func TestAnExecCallNamingNoHostIsRefusedAndPointedAtTheShell(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true, Remember: true}}
	g, _ := newGate(t, "", &fakeJudge{v: VerdictAllow}, asker)
	grants := &oneGrant{}
	g.Grants = grants
	g.Standing = coverAll{Covered}
	for _, in := range []string{`{"command":"uptime"}`, `{"command":"uptime","host":""}`, `{"command":"uptime","host":"web1"}`} {
		d := g.Decide(context.Background(), req(execTool, in))
		assert.False(t, d.Allow, in)
		assert.Equal(t, "exec", d.Via, in)
		reason, denied := g.Denied(execTool, json.RawMessage(in))
		assert.True(t, denied, in)
		if !strings.Contains(in, "web1") {
			assert.Contains(t, d.Reason, action.ShellTool, in)
			assert.Contains(t, reason, action.ShellTool, in)
		}
	}
	assert.Empty(t, asker.asked(), "never asked")
	assert.Empty(t, grants.calls)
}

func TestUnattendedAnExecCommandIsAdmittedOnlyByATagClearedForIt(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: false}}
	g, _ := newGate(t, "", nil, asker)
	g.Grants = &oneGrant{attendedOnly: map[string]bool{"web2": true}}
	g.Standing = coverAll{Covered}

	d := g.Decide(context.Background(), execOn("deploy@web1", "uptime"))
	assert.Equal(t, "standing", d.Via)
	assert.True(t, d.Allow)

	d = g.Decide(context.Background(), execOn("deploy@web2", "uptime"))
	assert.False(t, d.Allow)
	assert.Equal(t, "operator", d.Via, "admitted only by a tag not cleared to run unattended: asked")

	d = g.Decide(context.Background(), execOn("deploy@web2", "reboot"))
	assert.Equal(t, "grant", d.Via, "its deny still binds")
}

func TestARememberedExecCommandIsStillRefusedWhenTheGrantDeniesIt(t *testing.T) {
	stored := `[{"tool":"pao.exec","command":{"host":"web1","user":"deploy","binary":"reboot"},"effect":"allow","source":"operator"}]`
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

func TestDenyAndAskRulesFenceTheExecToolOnTheHostTheyMatch(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true, Remember: true}}
	g, _ := newGate(t, `[
		{"tool":"pao.exec","match":"uptime -s","effect":"deny","source":"config"},
		{"tool":"pao.exec","match":"uptime -p","effect":"ask","source":"config"},
		{"tool":"pao.exec","match":"\"host\":\"deploy@web2\"","effect":"deny","source":"config"},
		{"tool":"pao.exec","match":"^\\{\"command\":\"df\",\"host\":\"deploy@web1\"\\}$","effect":"ask","source":"config"}
	]`, nil, asker)
	g.Grants = &oneGrant{}
	g.Standing = coverAll{Covered}
	assert.Equal(t, "rule", g.Decide(context.Background(), execReq("uptime -s")).Via)
	d := g.Decide(context.Background(), execReq("uptime -p"))
	assert.Contains(t, d.Reason, "for this once", "an ask rule asks ahead of standing authorization")

	d = g.Decide(context.Background(), execOn("deploy@web2", "uptime"))
	assert.False(t, d.Allow, "a deny matching the host binds, whatever the tags admit")
	assert.Equal(t, "rule", d.Via)
	assert.True(t, g.Decide(context.Background(), execOn("deploy@web1", "uptime")).Allow, "and only on that host")

	n := len(asker.asked())
	d = g.Decide(context.Background(), execOn("deploy@web1", "df"))
	assert.Contains(t, d.Reason, "for this once", "an ask matching the host asks")
	assert.Len(t, asker.asked(), n+1)
	asker.ans = Answer{Allow: false}
	d = g.Decide(context.Background(), execOn("deploy@web2", "df"))
	assert.Equal(t, "rule", d.Via, "web2's deny, not web1's ask")
}

func TestTheOperatorsExecCallIsRefusedOnlyByADenyOrAHostNotReached(t *testing.T) {
	g, _ := newGate(t, `[
		{"tool":"pao.exec","match":"uptime -s","effect":"deny","source":"config"},
		{"tool":"pao.exec","match":"\"host\":\"deploy@web2\"","effect":"deny","source":"config"}
	]`, nil, nil)
	g.Grants = &oneGrant{}
	for c, want := range map[[2]string]bool{
		{"deploy@web1", "reboot"}:     true,  // a carried tag's not-allowed set binds the operator
		{"deploy@web1", "uptime -s"}:  true,  // so does a deny rule
		{"deploy@web2", "uptime"}:     true,  // and a deny rule matching the host
		{"deploy@web9", "uptime"}:     true,  // a host no carried tag names
		{"deploy@web1", "rm -rf /x"}:  false, // not admitted: the operator's own call is not asked
		{"deploy@web1", "uptime; ls"}: false, // unresolved: likewise
		{"deploy@web1", "uptime"}:     false,
	} {
		in := `{"command":` + mustJSON(c[1]) + `,"host":"` + c[0] + `"}`
		reason, denied := g.Denied(execTool, json.RawMessage(in))
		assert.Equal(t, want, denied, c)
		if c[1] == "reboot" {
			assert.Contains(t, reason, `"reboot"`)
		}
	}
	g.Grants = nil
	_, denied := g.Denied(execTool, json.RawMessage(`{"command":"uptime","host":"deploy@web1"}`))
	assert.True(t, denied, "with no grants, no host is reached")
}

func TestACommandRuleMayBeForTheExecTool(t *testing.T) {
	_, err := LoadPolicy(writePolicy(t, `[{"tool":"pao.exec","command":{"host":"web1","binary":"df"},"effect":"allow"}]`))
	assert.NoError(t, err)
	_, err = LoadPolicy(writePolicy(t, `[{"tool":"pao.ha__x","command":{"binary":"df"},"effect":"allow"}]`))
	assert.Error(t, err)
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func scriptReq(sha string, others bool) Request {
	b, _ := json.Marshal(map[string]any{"host": "deploy@web1", "command": "bash --dry", "script": "m.sh", "script_sha256": sha, "script_runs_others": others})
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
	assert.Contains(t, string(b), `"host": "web1"`, "keyed on the host and the hash")

	other := scriptReq("aaaa", false)
	other.Input = json.RawMessage(strings.Replace(string(other.Input), "deploy@web1", "deploy@web2", 1))
	d = g.Decide(context.Background(), other)
	assert.Equal(t, "operator", d.Via, "the same bytes on another host are asked again")
}

func TestAScriptThatRunsOtherFilesIsNeverRemembered(t *testing.T) {
	stored := `[{"tool":"pao.exec","command":{"host":"web1","user":"deploy","binary":"bash","script":"sha256:cccc","args":["--dry"]},"effect":"allow"}]`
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
	stored := `[{"tool":"pao.exec","command":{"host":"web1","user":"deploy","binary":"bash","script":"/opt/m.sh"},"effect":"allow"}]`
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

func TestRulesForTheRemovedPerGrantExecToolsNeverLapseSilently(t *testing.T) {
	for _, effect := range []string{"deny", "ask"} {
		_, err := LoadPolicy(writePolicy(t, `[{"tool":"pao.exec__web1","match":"reboot","effect":"`+effect+`","source":"config"}]`))
		require.Error(t, err, effect)
		assert.Contains(t, err.Error(), "pao.exec__web1", effect)
		assert.Contains(t, err.Error(), "ADR-0074", effect)
	}
	_, err := LoadPolicy(writePolicy(t, "[]"), Rule{Tool: "pao.exec__web1", Effect: EffectDeny})
	require.Error(t, err, "nor as one of the node's own rules")
	assert.Contains(t, err.Error(), "ADR-0074")
	_, err = LoadPolicy(writePolicy(t, "[]"), Rule{Tool: "pao.exec", Effect: EffectDeny})
	assert.NoError(t, err)

	path := writePolicy(t, `[
		{"tool":"pao.exec__web1","command":{"binary":"df"},"effect":"allow","source":"operator"},
		{"tool":"pao.exec__web1","match":"^\\{\"command\":\"uptime\"\\}$","effect":"allow","source":"operator"},
		{"tool":"pao.home__TurnOff","match":"(?i)fridge","effect":"deny","source":"config"},
		{"tool":"pao.exec","command":{"host":"web1","binary":"df"},"effect":"allow","source":"operator"}
	]`)
	p, err := LoadPolicy(path)
	require.NoError(t, err)
	require.Len(t, p.Dropped, 2, "an always in either form is dropped")
	assert.Len(t, p.Remembered(), 1)
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "exec__", "and gone from the file")
	assert.Contains(t, string(b), "fridge")
	_, denied := p.Denies("pao.home__TurnOff", `{"name":"fridge"}`)
	assert.True(t, denied, "every other rule stays")

	again, err := LoadPolicy(path)
	require.NoError(t, err)
	assert.Empty(t, again.Dropped)
}

func TestARedExecCommandIsAskedOnceAfterTheGrantsFences(t *testing.T) {
	m := core.ModeSkip
	g, judge, asker := moded(t, `[{"tool":"pao.exec","command":{"binary":"uptime"},"effect":"allow"}]`, &m)
	g.Groups = ShippedGroups()
	g.Grants = &oneGrant{}
	g.Standing = coverAll{Covered}

	d := g.Decide(context.Background(), execOn("deploy@web9", "rm -rf /srv"))
	assert.Equal(t, "grant", d.Via, "a host no tag reaches is refused, never put to the operator")
	d = g.Decide(context.Background(), execReq("reboot"))
	assert.Equal(t, "grant", d.Via, "what the grant refuses is refused, red or not")
	assert.Empty(t, asker.asked())

	d = g.Decide(context.Background(), execReq("rm -rf /srv/old"))
	assert.False(t, d.Allow)
	assert.Equal(t, "operator", d.Via, "red, asked despite standing authorization and skip")
	require.Len(t, asker.notes, 1)
	assert.Contains(t, asker.notes[0], "on deploy@web1")
	assert.Equal(t, []bool{true}, asker.once)
	assert.Zero(t, judge.calls)

	d = g.Decide(context.Background(), execReq("uptime"))
	assert.True(t, d.Allow, "green and admitted")
}

func TestAnAdmittedExecCommandIsTheModesAtALevelItRuns(t *testing.T) {
	m := core.ModeAuto
	g, _, asker := moded(t, "", &m)
	g.Grants = &oneGrant{}
	d := g.Decide(context.Background(), execReq("uptime"))
	assert.True(t, d.Allow)
	assert.Equal(t, ViaMode, d.Via)
	d = g.Decide(context.Background(), execReq("free -m"))
	assert.False(t, d.Allow, "not admitted: the grant is the fence, the mode does not widen it")
	assert.NotEqual(t, ViaMode, d.Via)
	assert.Len(t, asker.asked(), 1)
}
