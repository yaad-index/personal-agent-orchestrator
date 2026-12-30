package gate

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// moded is a gate whose agent "a" runs in *mode, which a test may change
// between calls; the judge and the operator deny whatever reaches them.
func moded(t *testing.T, stored string, mode *core.Mode) (*Gate, *fakeJudge, *fakeAsker) {
	t.Helper()
	judge, asker := &fakeJudge{v: VerdictDeny}, &fakeAsker{ans: Answer{Allow: false}}
	g, _ := newGate(t, stored, judge, asker)
	g.Groups = ShippedGroups()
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

func TestTheModeReachesPaosOwnActionsAndTheExecToolByTheirLevel(t *testing.T) {
	stored := `[{"tool":"pao.cal__list_events","risk":"read"}]`
	for _, tc := range []struct {
		mode     core.Mode
		runs     []Request
		notByMod []Request
	}{
		{core.ModeAuto,
			[]Request{req("pao.cal__list_events", `{}`), req("pao.list_tasks", `{}`), execReq("uptime")},
			[]Request{req("pao.home__turn_on", `{"entity":"x"}`), req("pao.route", `{"to":"b","text":"t"}`), req("pao.create_task", `{"title":"t"}`)}},
		{core.ModeSkip,
			[]Request{req("pao.cal__list_events", `{}`), req("pao.list_tasks", `{}`), execReq("uptime"), req("pao.home__turn_on", `{"entity":"x"}`), req("pao.route", `{"to":"b","text":"t"}`), req("pao.create_task", `{"title":"t"}`), req("pao.promote_task", `{"id":"t-20261121-183000-abcdef"}`)},
			nil},
	} {
		m := tc.mode
		g, judge, asker := moded(t, stored, &m)
		g.Groups = ShippedGroups()
		g.Grants = &oneGrant{}
		for _, r := range tc.runs {
			d := g.Decide(context.Background(), r)
			assert.True(t, d.Allow, "%s: %s %s", m, r.Tool, r.Input)
			assert.Equal(t, ViaMode, d.Via, "%s: %s", m, r.Tool)
		}
		for _, r := range tc.notByMod {
			d := g.Decide(context.Background(), r)
			assert.False(t, d.Allow, "%s: %s: yellow is asked under auto", m, r.Tool)
			assert.NotEqual(t, ViaMode, d.Via, "%s: %s", m, r.Tool)
		}
		assert.Equal(t, len(tc.notByMod), judge.calls+len(asker.asked()), m)
	}
}

func TestAnUpstreamToolIsYellowUnlessTheNodeReadsItAsARead(t *testing.T) {
	g, _ := newGate(t, `[{"tool":"pao.cal__list_events","risk":"read"},{"tool":"pao.cal__update_event","risk":"destructive"}]`, nil, nil)
	for tool, want := range map[string]Level{
		"pao.cal__list_events":  Green,
		"pao.cal__update_event": Yellow,
		"pao.neodb__mark":       Yellow,
		"pao.list_tasks":        Green,
		"Write":                 Green,
	} {
		r := req(tool, `{}`)
		act, err := action.Of(r.Tool, r.Input)
		require.NoError(t, err)
		got, _ := g.level(r, act)
		assert.Equal(t, want, got, tool)
	}
}

func TestPaosControlPlaneAndFilesTheAgentDoesNotOwnAreRed(t *testing.T) {
	for _, m := range []core.Mode{core.ModeAsk, core.ModeAuto, core.ModeSkip} {
		g, judge, asker := moded(t, `[{"tool":"pao.spawn","effect":"allow"}]`, &m)
		g.Groups = ShippedGroups()
		g.Owned = &ownedUnder{dirs: map[string]string{"a": "/wd/a"}}
		g.Standing = coverAll{c: Covered}
		red := []Request{
			req("pao.spawn", `{"profile":"r"}`),
			req("pao.kill", `{"name":"b"}`),
			req("pao.create_operator_task", `{"title":"t"}`),
			req("pao.promote_operator_task", `{"id":"t-20261121-183000-abcdef","owner":"operator"}`),
			req("pao.set_operator_trigger", `{"name":"t"}`),
			req("pao.fire_trigger", `{"name":"t"}`),
			req("pao.copy_file", `{"from":"/pao/secret.key","to":"/wd/a/x"}`),
			req("pao.remove_file", `{"path":"/elsewhere/x"}`),
		}
		for _, r := range red {
			d := g.Decide(context.Background(), r)
			assert.False(t, d.Allow, "%s: %s", m, r.Tool)
			assert.Equal(t, "operator", d.Via, "%s: %s: asked despite an allow rule and standing authorization", m, r.Tool)
		}
		assert.Len(t, asker.asked(), len(red), m)
		assert.NotContains(t, asker.once, false, "for this once alone")
		assert.Zero(t, judge.calls)

		d := g.Decide(context.Background(), req("pao.copy_file", `{"from":"/wd/a/x","to":"/wd/a/y"}`))
		assert.True(t, d.Allow, "%s: its own files", m)
	}
}

// A call of pao's own tool at the agent's hook passes there in every mode,
// with no question: pao judges it again as its own act, by its level and the
// agent's mode, so asking here too would ask twice, or ask about what the mode
// runs unasked. A deny or an ask rule on it still binds at the hook.
func TestAHookCallOfPaosOwnToolIsLeftToPaosJudgement(t *testing.T) {
	for _, m := range []core.Mode{"", core.ModeAsk, core.ModeAuto, core.ModeSkip, core.ModePlan} {
		g, judge, asker := moded(t, `[{"tool":"mcp__pao__kill_agent","effect":"deny"},{"tool":"mcp__pao__create_task","effect":"ask"}]`, &m)
		g.Rejudged = func(tool string) bool { return strings.HasPrefix(tool, "mcp__pao__") }
		for _, tool := range []string{"mcp__pao__read_node_log", "mcp__pao__send_message", "mcp__pao__spawn_agent", "mcp__pao__edit_tag"} {
			d := g.Decide(context.Background(), req(tool, `{}`))
			assert.True(t, d.Allow, "%s: %s", m, tool)
			assert.Equal(t, ViaPao, d.Via, "%s: %s", m, tool)
		}
		assert.Zero(t, judge.calls, m)
		assert.Empty(t, asker.asked(), m)

		d := g.Decide(context.Background(), req("mcp__pao__kill_agent", `{}`))
		assert.False(t, d.Allow, "%s: a deny rule", m)
		assert.Equal(t, "rule", d.Via, m)
		d = g.Decide(context.Background(), req("mcp__pao__create_task", `{}`))
		assert.Equal(t, "operator", d.Via, "%s: an ask rule", m)

		d = g.Decide(context.Background(), req("mcp__other__tool", `{}`))
		assert.NotEqual(t, ViaPao, d.Via, "%s: another server's tool is not pao's", m)
	}
}

// A red danger group may name pao's tool by its hook name, which pao's own
// act does not match: that call is put to the operator at the hook, in every
// mode, instead of being passed unasked.
func TestAHookCallOfPaosOwnToolARedGroupNamesIsAskedAtTheHook(t *testing.T) {
	for _, m := range []core.Mode{"", core.ModeAsk, core.ModeAuto, core.ModeSkip, core.ModePlan} {
		g, judge, asker := moded(t, "", &m)
		asker.ans = Answer{Allow: true}
		g.Groups = WithGroups([]Group{{Name: "t-red", Level: Red, Tools: []string{"mcp__pao__read_node_log"}}})
		g.Rejudged = func(tool string) bool { return strings.HasPrefix(tool, "mcp__pao__") }

		d := g.Decide(context.Background(), req("mcp__pao__read_node_log", `{}`))
		assert.True(t, d.Allow, m)
		assert.Equal(t, "operator", d.Via, m)
		assert.Len(t, asker.asked(), 1, m)
		assert.Zero(t, judge.calls, m)

		d = g.Decide(context.Background(), req("mcp__pao__send_message", `{}`))
		assert.Equal(t, ViaPao, d.Via, "%s: a tool the group does not name", m)
		assert.Len(t, asker.asked(), 1, m)
	}
}

func TestAutoRunsWhatItOnceAskedAbout(t *testing.T) {
	m := core.ModeAuto
	g, judge, asker := moded(t, `[{"tool":"WebFetch","risk":"read"}]`, &m)
	g.Groups = []Group{{Name: "t", Level: Red, Commands: []string{"dd"}}}
	g.Resolve = resolving("192.168.1.5")
	for _, r := range []Request{
		bash("ssh web1 uptime"),
		bash("nice -n 19 make"),
		bash(`eval "$X"`),
		bash("python3 -I tool.py"),
		bash("curl -s https://example.org"),
		bash("rm /pao/state/policy.json"),
		bash("rm -r build"),
		bash("rm -f stale.lock"),
		bash("echo dd > notes.txt"),
		bash("echo rm -rf /"),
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

// redLines are each red on a node with the shipped groups and a red group
// naming dd, mkfs.*, reboot, curl and nice.
var redLines = []string{
	"dd if=/dev/zero of=/dev/sda",
	"mkfs.ext4 /dev/sdb1",
	"/usr/sbin/mkfs.xfs /dev/sdb1",
	"sh -c 'reboot'",
	"timeout 5 reboot",
	"make && curl -s https://example.org",
	`eval "$X"; dd if=x of=y`,
	"xargs dd < list",
	"nice -n 19 make",
	"rm -rf build",
	"rm -fr build",
	"rm -r -f build",
	"rm -Rf build",
	"rm --recursive --force build",
	"/bin/rm -rf /",
	"sudo apt-get update",
	"sudo -u www make",
	"su -c 'make install'",
	"doas true",
	"pkexec true",
	"make && /usr/bin/sudo true",
	`eval "$X"; sudo true`,
}

func TestRedIsAskedInEveryModeForThisOnceAlone(t *testing.T) {
	for _, m := range []core.Mode{core.ModeAsk, core.ModeAuto, core.ModeSkip} {
		g, judge, asker := moded(t, `[{"tool":"Bash","command":{"binary":"apt-get"},"effect":"allow"},{"tool":"NotebookEdit","effect":"allow"}]`, &m)
		g.Groups = WithGroups([]Group{{Name: "t", Level: Red, Tools: []string{"NotebookEdit"}, Commands: []string{"dd", "mkfs.*", "reboot", "curl", "nice"}}})
		g.Standing = coverAll{c: Covered}
		for _, line := range redLines {
			d := g.Decide(context.Background(), bash(line))
			assert.False(t, d.Allow, "%s: %s", m, line)
			assert.Equal(t, "operator", d.Via, "%s: %s: asked, never refused or run unasked", m, line)
		}
		d := g.Decide(context.Background(), req("NotebookEdit", `{"notebook_path":"/n.ipynb","new_source":"x"}`))
		assert.Equal(t, "operator", d.Via, "%s: a red tool", m)
		assert.Len(t, asker.asked(), len(redLines)+1, m)
		assert.NotContains(t, asker.once, false, "for this once alone")
		assert.Zero(t, judge.calls, "never a judge")
	}
}

func TestPlanRefusesRedBeforeAsking(t *testing.T) {
	m := core.ModePlan
	g, _, asker := moded(t, "", &m)
	d := g.Decide(context.Background(), bash("sudo apt-get update"))
	assert.Equal(t, ViaMode, d.Via)
	assert.Empty(t, asker.asked())
}

func TestARedAnswerIsNeverRemembered(t *testing.T) {
	m := core.ModeAuto
	g, _, asker := moded(t, "", &m)
	asker.ans = Answer{Allow: true, Remember: true, Scope: ScopeAny}
	for range 2 {
		d := g.Decide(context.Background(), bash("sudo make install"))
		assert.True(t, d.Allow)
		assert.Equal(t, "approved by the operator for this once", d.Reason)
	}
	assert.Len(t, asker.asked(), 2, "asked again")
}

func TestAnUnresolvedLineIsReadOnlyForRedNames(t *testing.T) {
	m := core.ModeAuto
	g, _, asker := moded(t, "", &m)
	g.Groups = []Group{{Name: "t-red", Level: Red, Commands: []string{"mkfs.*"}}, {Name: "t-yellow", Level: Yellow, Commands: []string{"make", "timeout"}}}
	for _, line := range []string{`eval "$X"; make`, `eval "$X"; rm -rf /`} {
		d := g.Decide(context.Background(), bash(line))
		assert.True(t, d.Allow, "never raised to yellow, and rm is red only resolved: %s", line)
		assert.Equal(t, ViaMode, d.Via, line)
	}
	assert.Empty(t, asker.asked())
	d := g.Decide(context.Background(), bash(`eval "$X"; mkfs.ext4 /dev/sdb`))
	assert.Equal(t, "operator", d.Via)
	d = g.Decide(context.Background(), bash("make"))
	assert.False(t, d.Allow)
	assert.NotEqual(t, ViaMode, d.Via, "a resolved yellow line goes to the judge and the operator under auto")
	d = g.Decide(context.Background(), bash("timeout 5 cargo build"))
	assert.NotEqual(t, ViaMode, d.Via, "a yellow wrapper makes the line yellow")
}

func TestSkipRunsGreenAndYellow(t *testing.T) {
	m := core.ModeSkip
	g, judge, asker := moded(t, `[{"tool":"Edit","risk":"destructive"}]`, &m)
	g.Groups = []Group{{Name: "t-yellow", Level: Yellow, Tools: []string{"NotebookEdit"}, Commands: []string{"make"}}, {Name: "t-red", Level: Red, Commands: []string{"dd"}}}
	for _, r := range []Request{
		bash("make"),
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

	d := g.Decide(context.Background(), bash("dd if=/dev/zero of=disk.img bs=1M count=1"))
	assert.Equal(t, "operator", d.Via, "red is asked under skip")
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

func TestPlanLeavesDenyAskAndWhatItDidNotReachAsTheyWere(t *testing.T) {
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
}
