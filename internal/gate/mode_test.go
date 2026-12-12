package gate

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// moded is a gate whose agent "a" runs in *mode, which a test may change
// between calls; the judge and the operator deny whatever reaches them.
func moded(t *testing.T, stored string, mode *core.Mode) (*Gate, *fakeJudge, *fakeAsker) {
	t.Helper()
	judge, asker := &fakeJudge{v: VerdictDeny}, &fakeAsker{ans: Answer{Allow: false}}
	g, _ := newGate(t, stored, judge, asker)
	g.Mode = func(agent string) core.Mode {
		if agent == "a" {
			return *mode
		}
		return ""
	}
	return g, judge, asker
}

func TestAnAgentWithNoModeGoesToTheJudgeAndTheOperatorAsBefore(t *testing.T) {
	for _, m := range []core.Mode{"", core.ModeAsk} {
		g, judge, _ := moded(t, "", &m)
		d := g.Decide(context.Background(), req("Write", `{"file_path":"/x","content":"y"}`))
		assert.False(t, d.Allow)
		assert.Equal(t, "judge", d.Via)
		assert.Equal(t, 1, judge.calls)
	}
}

func TestAutoLetsAnUncoveredActionOfTheAgentsOwnThroughUnasked(t *testing.T) {
	m := core.ModeAuto
	g, judge, asker := moded(t, `[{"tool":"Edit","risk":"destructive"}]`, &m)
	for _, r := range []Request{
		req("Write", `{"file_path":"/x","content":"y"}`),
		req("Edit", `{"file_path":"/x","old_string":"a","new_string":"b"}`),
		req("mcp__other__tool", `{}`),
		bash("make build && ./run_tests.sh"),
		bash("python3 tool.py --fix"),
	} {
		d := g.Decide(context.Background(), r)
		assert.True(t, d.Allow, string(r.Input))
		assert.Equal(t, ViaMode, d.Via, "its own mark, never the operator's answer")
		assert.NotEqual(t, "operator", d.Via)
	}
	assert.Zero(t, judge.calls, "no judge")
	assert.Empty(t, asker.asked(), "no question")

	other := req("Write", `{"file_path":"/x","content":"y"}`)
	other.Agent = "b"
	assert.False(t, g.Decide(context.Background(), other).Allow, "another agent's mode is its own")
}

func TestAutoLeavesDenyAndAskRulesBinding(t *testing.T) {
	m := core.ModeAuto
	g, _, asker := moded(t, `[
		{"tool":"Write","match":"secret","effect":"deny"},
		{"tool":"Write","match":"careful","effect":"ask"},
		{"tool":"Bash","match":"rm","effect":"ask"}]`, &m)
	d := g.Decide(context.Background(), req("Write", `{"file_path":"/secret","content":"y"}`))
	assert.False(t, d.Allow)
	assert.Equal(t, "rule", d.Via)
	assert.Empty(t, asker.asked())

	assert.False(t, g.Decide(context.Background(), req("Write", `{"file_path":"/careful","content":"y"}`)).Allow)
	assert.False(t, g.Decide(context.Background(), bash("rm -r build")).Allow)
	assert.Len(t, asker.asked(), 2, "an ask rule still asks")
}

func TestAModeIsReadAfreshAtEachCall(t *testing.T) {
	m := core.ModeAuto
	g, _, _ := moded(t, "", &m)
	write := req("Write", `{"file_path":"/x","content":"y"}`)
	assert.True(t, g.Decide(context.Background(), write).Allow)
	m = core.ModeAsk
	assert.False(t, g.Decide(context.Background(), write).Allow)
	m = core.ModeAuto
	assert.True(t, g.Decide(context.Background(), write).Allow)
}

func TestAutoNeverReachesPaosOwnActionsOrItsExecTool(t *testing.T) {
	m := core.ModeAuto
	g, judge, asker := moded(t, "", &m)
	g.Grants = &oneGrant{}
	g.Owned = &ownedUnder{dirs: map[string]string{"a": "/wd/a"}}
	for _, r := range []Request{
		req("pao.home__turn_on", `{"entity":"x"}`),
		req("pao.spawn_agent", `{"recipe":"r"}`),
		req("pao.create_operator_task", `{"title":"t"}`),
		req("pao.copy_file", `{"from":"/elsewhere/x","to":"/wd/a/x"}`),
		execReq("uptime"),
		execReq("free -m"),
	} {
		d := g.Decide(context.Background(), r)
		assert.False(t, d.Allow, r.Tool+" "+string(r.Input))
		assert.NotEqual(t, ViaMode, d.Via, r.Tool)
	}
	assert.Equal(t, 6, judge.calls+len(asker.asked()), "each to the judge or the operator as in ask mode; the exec tool, admitted or not, too")

	g.Local = func(string) bool { return true }
	d := g.Decide(context.Background(), execReq("uptime"))
	assert.NotEqual(t, ViaMode, d.Via, "the exec tool, even where the node would call every tool the agent's own")

	g.Local = func(tool string) bool { return !strings.HasPrefix(tool, "mcp__pao__") && LocalTool(tool) }
	d = g.Decide(context.Background(), req("mcp__pao__send_message", `{}`))
	assert.False(t, d.Allow, "a tool the node says is not the agent's own")
	assert.NotEqual(t, ViaMode, d.Via)
}

func TestTheFloorStillAsksUnderAuto(t *testing.T) {
	m := core.ModeAuto
	g, _, asker := moded(t, "", &m)
	g.Floor = Floor{Tools: map[string]bool{"NotebookEdit": true}, Commands: map[string]bool{"curl": true}}
	g.Resolve = resolving("192.168.1.5")
	// agent a works in /w/a; pao's places are under /pao, a's own files there
	// under /pao/state/temp/a
	g.Paos = func(agent, path string) bool {
		if !filepath.IsAbs(path) {
			path = filepath.Join("/w", agent, path)
		}
		return (path == "/pao" || strings.HasPrefix(path, "/pao/")) && !strings.HasPrefix(path, "/pao/state/temp/"+agent+"/")
	}
	for _, r := range []Request{
		bash("ssh web1 uptime"),
		bash("sudo apt-get update"),
		bash("nice -n 19 make"),
		bash(`eval "$X"`),
		bash("curl -s https://example.org"),
		bash("/usr/bin/curl -s https://example.org"),
		bash("rm /pao/state/policy.json"),
		bash("cp x --target-directory=/pao/agents"),
		bash("echo mode: auto > /pao/agents/a.yaml"),
		bash("rm ../../pao/state/policy.json"),
		bash("cd ../.. && rm pao/state/policy.json"),
		bash("(cd /tmp); rm ../pao/state/policy.json"),
		bash("cd /pao && cd state && rm policy.json"),
		bash("POLICY=/pao/state/policy.json make clean"),
		bash("find /pao -name '*.json' -delete"),
		req("Write", `{"file_path":"/pao/pao.yaml","content":"y"}`),
		req("NotebookEdit", `{"notebook_path":"/n.ipynb","new_source":"x"}`),
		req("WebFetch", `{"url":"http://router.lan/","prompt":"p"}`),
	} {
		d := g.Decide(context.Background(), r)
		assert.False(t, d.Allow, string(r.Input))
		assert.NotEqual(t, ViaMode, d.Via, string(r.Input))
	}
	assert.Len(t, asker.asked(), 18, "each asked, none refused outright")

	d := g.Decide(context.Background(), bash("rm /pao/state/temp/a/build.log"))
	assert.True(t, d.Allow, "a file of its own in pao's state is its own")
	assert.Equal(t, ViaMode, d.Via)
	for _, line := range []string{"find . -name '*.o' -delete", "cd sub && rm -r build", "rm ../a/x"} {
		d = g.Decide(context.Background(), bash(line))
		assert.True(t, d.Allow, line)
	}
}

func TestAFetchOfThisNetworkIsAskedUnderAutoHoweverItIsClassified(t *testing.T) {
	m := core.ModeAuto
	g, _, asker := moded(t, `[{"tool":"WebFetch","risk":"private"}]`, &m)
	g.Resolve = resolving("192.168.1.5")
	d := g.Decide(context.Background(), req("WebFetch", `{"url":"http://router.lan/","prompt":"p"}`))
	assert.False(t, d.Allow)
	assert.Len(t, asker.asked(), 1)
	g.Resolve = resolving("93.184.215.14")
	d = g.Decide(context.Background(), req("WebFetch", `{"url":"https://example.org/","prompt":"p"}`))
	assert.True(t, d.Allow, "a fetch of the web")
	assert.Equal(t, ViaMode, d.Via)
}

func TestAnAnsweredFloorQuestionRunsAsInAskMode(t *testing.T) {
	m := core.ModeAuto
	g, _, asker := moded(t, "", &m)
	asker.ans = Answer{Allow: true}
	d := g.Decide(context.Background(), bash("sudo apt-get update"))
	assert.True(t, d.Allow)
	assert.Equal(t, "operator", d.Via)
}

func TestPlanRunsOnlyWhatReads(t *testing.T) {
	m := core.ModePlan
	g, judge, asker := moded(t, `[
		{"tool":"Read","match":"notes","effect":"allow"},
		{"tool":"Write","match":"allowed","effect":"allow"},
		{"tool":"Bash","command":{"binary":"make"},"effect":"allow"}]`, &m)
	g.Owned = &ownedUnder{dirs: map[string]string{"a": "/wd/a"}}
	g.Standing = &fakeStanding{c: Covered}

	for _, r := range []Request{
		req("Read", `{"file_path":"/etc/hosts"}`),
		req("Read", `{"file_path":"/notes"}`),
		req("Grep", `{"pattern":"x"}`),
		bash("ls -la && cat go.mod"),
	} {
		assert.True(t, g.Decide(context.Background(), r).Allow, string(r.Input))
	}
	for _, r := range []Request{
		req("Write", `{"file_path":"/wd/a/own.txt","content":"y"}`),
		req("Write", `{"file_path":"/allowed","content":"y"}`),
		req("Edit", `{"file_path":"/x","old_string":"a","new_string":"b"}`),
		req("pao.copy_file", `{"from":"/wd/a/x","to":"/wd/a/y"}`),
		req("WebFetch", `{"url":"http://router.lan/","prompt":"p"}`),
		bash("make"),
		bash(`eval "$X"`),
		bash(`cat "$X"`),
		bash("ls *.go"),
	} {
		d := g.Decide(context.Background(), r)
		assert.False(t, d.Allow, string(r.Input))
		assert.Equal(t, ViaMode, d.Via, string(r.Input))
	}
	g.Resolve = resolving("192.168.1.5")
	assert.False(t, g.Decide(context.Background(), req("WebFetch", `{"url":"http://router.lan/","prompt":"p"}`)).Allow)
	assert.Empty(t, asker.asked(), "refused, never asked")
	assert.Zero(t, judge.calls)
}

func TestPlanLeavesDenyAskAndWhatIsNotTheAgentsOwnAsTheyWere(t *testing.T) {
	m := core.ModePlan
	g, _, asker := moded(t, `[
		{"tool":"Read","match":"secret","effect":"deny"},
		{"tool":"Write","match":"careful","effect":"ask"}]`, &m)
	g.Grants = &oneGrant{}
	g.Standing = coverAll{c: Covered}

	d := g.Decide(context.Background(), req("Read", `{"file_path":"/secret"}`))
	assert.Equal(t, "rule", d.Via, "a deny still denies")
	g.Decide(context.Background(), req("Write", `{"file_path":"/careful","content":"y"}`))
	require.Len(t, asker.asked(), 1, "an ask rule still asks")

	d = g.Decide(context.Background(), execReq("uptime"))
	assert.True(t, d.Allow, "the exec tool is gated as before: admitted under standing authorization")
	assert.Equal(t, "standing", d.Via)
	d = g.Decide(context.Background(), req("pao.home__turn_on", `{}`))
	assert.True(t, d.Allow, "pao's own actions are gated as before")
	assert.Equal(t, "standing", d.Via)
	g.Local = func(string) bool { return true }
	d = g.Decide(context.Background(), execReq("uptime"))
	assert.True(t, d.Allow, "the exec tool, even where the node would call every tool the agent's own")
}
