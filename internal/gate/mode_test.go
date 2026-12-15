package gate

import (
	"context"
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

func TestAutoRunsWhatItOnceAskedAbout(t *testing.T) {
	m := core.ModeAuto
	g, judge, asker := moded(t, `[{"tool":"WebFetch","risk":"read"}]`, &m)
	g.Floor = Floor{Commands: map[string]bool{"dd": true}}
	g.Resolve = resolving("192.168.1.5")
	for _, r := range []Request{
		bash("ssh web1 uptime"),
		bash("nice -n 19 make"),
		bash(`eval "$X"`),
		bash("python3 -I tool.py"),
		bash("curl -s https://example.org"),
		bash("rm /pao/state/policy.json"),
		bash("echo dd > notes.txt"),
		req("Write", `{"file_path":"/pao/pao.yaml","content":"y"}`),
		req("WebFetch", `{"url":"http://router.lan/","prompt":"p"}`),
	} {
		d := g.Decide(context.Background(), r)
		assert.True(t, d.Allow, string(r.Input))
		assert.Equal(t, ViaMode, d.Via, string(r.Input))
	}
	assert.Empty(t, asker.asked(), "no question")
	assert.Zero(t, judge.calls)
}

func TestAutoRefusesTheDenyListUnasked(t *testing.T) {
	m := core.ModeAuto
	g, judge, asker := moded(t, "", &m)
	g.Floor = Floor{Tools: map[string]bool{"NotebookEdit": true}, Commands: map[string]bool{"dd": true, "mkfs.*": true, "reboot": true, "curl": true, "nice": true}}
	for _, r := range []Request{
		bash("dd if=/dev/zero of=/dev/sda"),
		bash("mkfs.ext4 /dev/sdb1"),
		bash("/usr/sbin/mkfs.xfs /dev/sdb1"),
		bash("sh -c 'reboot'"),
		bash("timeout 5 reboot"),
		bash("make && curl -s https://example.org"),
		bash(`eval "$X"; dd if=x of=y`),
		bash("xargs dd < list"),
		bash("nice -n 19 make"),
		req("NotebookEdit", `{"notebook_path":"/n.ipynb","new_source":"x"}`),
	} {
		d := g.Decide(context.Background(), r)
		assert.False(t, d.Allow, string(r.Input))
		assert.Equal(t, ViaMode, d.Via, string(r.Input))
		assert.Contains(t, d.Reason, "refuses", string(r.Input))
	}
	assert.Empty(t, asker.asked(), "refused, never asked")
	assert.Zero(t, judge.calls)

	d := g.Decide(context.Background(), bash("ssh web1 reboot"))
	assert.NotContains(t, d.Reason, "refuses", "on another host it is not this node's list")
}

func TestSkipRunsEverythingOfTheAgentsOwn(t *testing.T) {
	m := core.ModeSkip
	g, judge, asker := moded(t, `[{"tool":"Edit","risk":"destructive"}]`, &m)
	g.Floor = Floor{Tools: map[string]bool{"NotebookEdit": true}, Commands: map[string]bool{"dd": true}}
	for _, r := range []Request{
		bash("dd if=/dev/zero of=disk.img bs=1M count=1"),
		bash(`eval "$X"`),
		bash("ssh web1 uptime"),
		req("Edit", `{"file_path":"/x","old_string":"a","new_string":"b"}`),
		req("NotebookEdit", `{"notebook_path":"/n.ipynb","new_source":"x"}`),
	} {
		d := g.Decide(context.Background(), r)
		assert.True(t, d.Allow, string(r.Input))
		assert.Equal(t, ViaMode, d.Via, string(r.Input))
	}
	assert.Empty(t, asker.asked())
	assert.Zero(t, judge.calls)

	d := g.Decide(context.Background(), req("pao.home__turn_on", `{"entity":"x"}`))
	assert.False(t, d.Allow, "pao's own actions are gated as before")
	assert.NotEqual(t, ViaMode, d.Via)
}

func TestNoModeRaisesPrivilegeOnThisNode(t *testing.T) {
	for _, m := range []core.Mode{core.ModeAsk, core.ModeAuto, core.ModeSkip, core.ModePlan} {
		g, judge, asker := moded(t, `[{"tool":"Bash","command":{"binary":"apt-get"},"effect":"allow"}]`, &m)
		for _, line := range []string{
			"sudo apt-get update",
			"sudo -u www make",
			"su -c 'make install'",
			"doas reboot",
			"pkexec true",
			"make && /usr/bin/sudo true",
			`eval "$X"; sudo true`,
		} {
			d := g.Decide(context.Background(), bash(line))
			assert.False(t, d.Allow, "%s: %s", m, line)
			assert.Equal(t, "privilege", d.Via, "%s: %s", m, line)
		}
		assert.Empty(t, asker.asked(), "refused, never asked")
		assert.Zero(t, judge.calls)

		d := g.Decide(context.Background(), bash("ssh web1 sudo apt-get update"))
		assert.NotEqual(t, "privilege", d.Via, "%s: on another host it is not this node's", m)
	}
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
