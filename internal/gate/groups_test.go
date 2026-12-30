package gate

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// levelOf is the level the gate gives r.
func levelOf(t *testing.T, g *Gate, r Request) (Level, string) {
	t.Helper()
	act, err := action.Of(r.Tool, r.Input)
	require.NoError(t, err)
	return g.level(r, act)
}

func TestAConfiguredGroupReplacesTheShippedOneOfItsNameAndLeavesTheRest(t *testing.T) {
	got := WithGroups([]Group{
		{Name: "git-push", Level: Yellow, Commands: []string{"git"}},
		{Name: "privilege", Level: Red},
		{Name: "power", Level: Yellow, Commands: []string{"reboot"}},
	})
	byName := map[string]Group{}
	for _, gr := range got {
		byName[gr.Name] = gr
	}
	shipped := map[string]Group{}
	for _, gr := range ShippedGroups() {
		shipped[gr.Name] = gr
	}
	assert.Len(t, got, len(shipped)+1, "a new name is added; a shipped name is replaced in place")
	assert.Equal(t, shipped["disk-destructive"], byName["disk-destructive"], "adding a group removes nothing")
	assert.Equal(t, shipped["control-plane"], byName["control-plane"])
	assert.Empty(t, byName["privilege"].Commands, "emptied by naming it")
	assert.Equal(t, Group{Name: "power", Level: Yellow, Commands: []string{"reboot"}}, byName["power"], "replaced whole, moved to yellow")
}

func TestTheShippedGroupsClassifyWhat0110Did(t *testing.T) {
	m := core.ModeAuto
	g, _, _ := moded(t, "", &m)
	for line, want := range map[string]Level{
		"mkfs.ext4 /dev/sdb": Red, "wipefs -a /dev/sdb": Red, "dd if=a of=b": Red, "parted /dev/sda": Red,
		"rm -rf x": Red, "rm -r -f x": Red, "rm --recursive --force x": Red, "rm -Rf x": Red,
		"rm -r x": Green, "rm -f x": Green, "rm -- -rf": Green,
		"reboot": Red, "shutdown -h now": Red, "sudo true": Red, "sudo -u www make": Red,
		"su -c true": Red, "doas true": Red, "pkexec true": Red, "ssh web1 sudo true": Red,
		"make": Green, "ls": Green,
	} {
		got, _ := levelOf(t, g, bash(line))
		assert.Equal(t, want, got, line)
	}
	for tool, want := range map[string]Level{
		"pao.spawn": Red, "pao.kill": Red, "pao.create_operator_task": Red, "pao.promote_operator_task": Red, "pao.set_operator_trigger": Red, "pao.fire_trigger": Red,
		"pao.node_admin.set_operator_trigger": Red, "pao.node_admin.fire_trigger": Red, "pao.node_admin.operate_spawn": Red, "pao.node_admin.operate_edit_task": Red, "pao.node_admin.operate_node": Yellow,
		"pao.route": Yellow, "pao.create_task": Yellow, "pao.promote_task": Yellow, "pao.release_task": Yellow,
		"pao.node_root.set_secret": Red, "pao.node_root.set_tag": Red,
		"pao.node_admin.read_node_log": Yellow, "pao.node_admin.set_tag": Yellow, "pao.node_admin.restart": Yellow, "pao.node_admin.update": Yellow,
		"pao.list_tasks": Green,
	} {
		got, _ := levelOf(t, g, req(tool, `{}`))
		assert.Equal(t, want, got, tool)
	}
}

func TestEmptyingPrivilegeLetsSudoRunUnderAuto(t *testing.T) {
	m := core.ModeAuto
	g, judge, asker := moded(t, "", &m)
	g.Groups = WithGroups([]Group{{Name: "privilege", Level: Red}})
	for _, line := range []string{"sudo make install", "sudo -u www make", "ssh web1 sudo systemctl restart app", "make && sudo true"} {
		d := g.Decide(context.Background(), bash(line))
		assert.True(t, d.Allow, line)
		assert.Equal(t, ViaMode, d.Via, "no floor survives in the parser's sudo mark: %s", line)
	}
	assert.Empty(t, asker.asked())
	assert.Zero(t, judge.calls)
}

func TestARedProgramStaysRedUnderAnyWrapper(t *testing.T) {
	m := core.ModeSkip
	g, _, _ := moded(t, "", &m)
	g.Groups = WithGroups([]Group{{Name: "privilege", Level: Red}, {Name: "wrappers", Level: Yellow, Commands: []string{"timeout", "nice"}}})
	for _, line := range []string{
		"sudo rm -rf /x",
		"sudo mkfs.ext4 /dev/sdb",
		"ssh web1 sudo rm -rf /srv",
		"sh -c 'sudo reboot'",
		"timeout 5 sudo dd if=a of=b",
		"nice -n 19 rm -rf build",
		"make && sudo reboot",
	} {
		got, why := levelOf(t, g, bash(line))
		assert.Equal(t, Red, got, line)
		assert.NotEmpty(t, why, line)
	}
	got, _ := levelOf(t, g, bash("timeout 5 make"))
	assert.Equal(t, Yellow, got, "a yellow wrapper makes the line yellow")
	got, _ = levelOf(t, g, bash("sudo make"))
	assert.Equal(t, Green, got, "sudo itself is in no group")
}

func TestALinesLevelIsTheHighestOfItsPrograms(t *testing.T) {
	m := core.ModeAuto
	g, _, _ := moded(t, "", &m)
	g.Groups = []Group{
		{Name: "builds", Level: Yellow, Commands: []string{"make"}},
		{Name: "danger", Level: Red, Commands: []string{"terraform"}},
		{Name: "also-builds", Level: Yellow, Commands: []string{"terraform"}},
	}
	for line, want := range map[string]Level{
		"ls; make":             Yellow,
		"make && terraform up": Red,
		"terraform plan":       Red,
		"ls | wc -l":           Green,
	} {
		got, _ := levelOf(t, g, bash(line))
		assert.Equal(t, want, got, line)
	}
	_, why := levelOf(t, g, bash("make && terraform apply"))
	assert.Equal(t, "it runs terraform, in danger on this node", why, "the question names the group")
}

func TestPowerMovedToYellowRunsUnderSkip(t *testing.T) {
	m := core.ModeSkip
	g, _, asker := moded(t, "", &m)
	g.Groups = WithGroups([]Group{{Name: "power", Level: Yellow, Commands: []string{"shutdown", "reboot", "poweroff", "halt"}}})
	d := g.Decide(context.Background(), bash("ssh web1 reboot"))
	assert.Equal(t, ViaMode, d.Via, "one rule here and on another host")
	d = g.Decide(context.Background(), bash("sudo reboot"))
	assert.Equal(t, "operator", d.Via, "privilege is still red")
	assert.Len(t, asker.asked(), 1)
}

func TestAFlaggedMemberNamesAProgramOnlyWithItsOptions(t *testing.T) {
	m := core.ModeAuto
	g, _, _ := moded(t, "", &m)
	g.Groups = []Group{{Name: "public-writes", Level: Red,
		Flagged: []Flagged{{Command: "git", Flags: [][]string{{"--force", "-f"}}}, {Command: "rm", Flags: [][]string{{"-r"}, {"-f"}}}}}}
	for line, want := range map[string]Level{
		"git push --force origin main":   Red,
		"git push -f origin main":        Red,
		"git push origin main":           Green,
		"git push origin -- --force":     Green,
		"git push --force-with-lease":    Green,
		"rm -fr x":                       Red,
		"sudo git push --force":          Red,
		`eval "$X"; git push --force`:    Green,
		"git commit -m 'never --force'":  Green,
		"rm -r x":                        Green,
		"/usr/bin/git push --force here": Red,
	} {
		got, _ := levelOf(t, g, bash(line))
		assert.Equal(t, want, got, line)
	}
	_, why := levelOf(t, g, bash("rm -rf x"))
	assert.Equal(t, "it runs rm with -r and -f, in public-writes on this node", why)
}

func TestFileToolsOnAFileTheAgentDoesNotOwnAreRedWhateverTheGroups(t *testing.T) {
	m := core.ModeSkip
	g, _, asker := moded(t, "", &m)
	g.Groups = nil
	g.Owned = &ownedUnder{dirs: map[string]string{"a": "/wd/a"}}
	d := g.Decide(context.Background(), req("pao.remove_file", `{"path":"/elsewhere/x"}`))
	assert.Equal(t, "operator", d.Via, "a fence, not a group")
	assert.Len(t, asker.asked(), 1)
	d = g.Decide(context.Background(), req("pao.spawn", `{"profile":"r"}`))
	assert.Equal(t, ViaMode, d.Via, "with no groups, the control plane is the operator's own call")
}

func TestAnExecCommandIsClassifiedByTheSameGroups(t *testing.T) {
	m := core.ModeSkip
	g, _, _ := moded(t, "", &m)
	got, why := levelOf(t, g, execReq("sudo apt-get update"))
	assert.Equal(t, Red, got)
	assert.Equal(t, "it runs under sudo, in privilege on deploy@web1", why)
	g.Groups = WithGroups([]Group{{Name: "privilege", Level: Red}})
	got, _ = levelOf(t, g, execReq("sudo apt-get update"))
	assert.Equal(t, Green, got)
	got, _ = levelOf(t, g, execReq("sudo rm -rf /srv"))
	assert.Equal(t, Red, got)
}

func TestEveryShippedGroupSaysWhatAllowingItDoes(t *testing.T) {
	for _, gr := range ShippedGroups() {
		assert.NotEmpty(t, gr.Description, gr.Name)
	}
}

func TestAnUnresolvedLineIsScannedOnEveryLineItHas(t *testing.T) {
	m := core.ModeAuto
	g, _, asker := moded(t, "", &m)
	g.Groups = ShippedGroups()
	for line, why := range map[string]string{
		"eval \"$X\"; reboot":                   "it may run reboot on this node",
		"eval \"$X\"\nreboot":                   "it may run reboot on this node",
		"eval \"$X\"\n\tmkfs.ext4 /dev/sdb":     "it may run mkfs.ext4 on this node",
		"eval \"$X\"\r\nsudo true":              "it may run sudo on this node",
		"eval \"$X\"\nssh web1 shutdown -h now": "it may run shutdown on another host",
		"echo \"$X\"\n\"shutdown\" now":         "it may run shutdown on this node",
	} {
		got, gotWhy := levelOf(t, g, bash(line))
		assert.Equal(t, Red, got, line)
		assert.Equal(t, why, gotWhy, line)
		d := g.Decide(context.Background(), bash(line))
		assert.False(t, d.Allow, "%q is asked, not run in auto mode", line)
	}
	assert.NotEmpty(t, asker.asked())
	assert.Contains(t, g.described(bash("eval \"$X\"\nreboot"), mustAction(t, bash("eval \"$X\"\nreboot"))),
		"Shuts the machine down or restarts it: everything running on it stops.", "the question names what it is")
}

func mustAction(t *testing.T, r Request) action.Action {
	t.Helper()
	a, err := action.Of(r.Tool, r.Input)
	require.NoError(t, err)
	return a
}

func TestANodeAdminReadIsGreenAndRunsUnasked(t *testing.T) {
	const read = "pao.node_admin.read_tag"
	for _, m := range []core.Mode{core.ModeAsk, core.ModeAuto, core.ModeSkip, core.ModePlan} {
		g, judge, asker := moded(t, "", &m)
		require.NoError(t, g.Policy.SetBuiltin(Rule{Tool: read, Risk: RiskRead}))
		for _, input := range []string{`{"kind":"read_tag","list":true}`, `{"kind":"read_tag","name":"a"}`, `{"kind":"read_tag","name":"b"}`} {
			got, _ := levelOf(t, g, req(read, input))
			assert.Equal(t, Green, got, "a read is not a change: %s under %s", input, m)
			d := g.Decide(context.Background(), req(read, input))
			assert.True(t, d.Allow, "%s under %s: %+v", input, m, d)
		}
		assert.Empty(t, asker.asked(), m)
		assert.Zero(t, judge.calls, m)
		// the change acts under the same pattern stay yellow
		got, _ := levelOf(t, g, req("pao.node_admin.edit_tag", `{}`))
		assert.Equal(t, Yellow, got, m)
	}
}

func TestANodeAdminActWithNoReadRuleStaysYellow(t *testing.T) {
	m := core.ModeAuto
	g, _, _ := moded(t, "", &m)
	got, _ := levelOf(t, g, req("pao.node_admin.read_tag", `{}`))
	assert.Equal(t, Yellow, got, "only the policy's read makes it a read")
	require.NoError(t, g.Policy.SetBuiltin(Rule{Tool: "pao.node_admin.edit_tag", Risk: RiskShared}))
	got, _ = levelOf(t, g, req("pao.node_admin.edit_tag", `{}`))
	assert.Equal(t, Yellow, got, "a risk other than read leaves the pattern in force")
}

func TestAGroupNamingANodeAdminReadInFullStillRaisesIt(t *testing.T) {
	const read = "pao.node_admin.read_tag"
	m := core.ModeAuto
	g, _, _ := moded(t, "", &m)
	require.NoError(t, g.Policy.SetBuiltin(Rule{Tool: read, Risk: RiskRead}))
	g.Groups = WithGroups([]Group{{Name: "tag-reads", Level: Yellow, Description: "reads tags", Tools: []string{read}}})
	got, in := levelOf(t, g, req(read, `{}`))
	assert.Equal(t, Yellow, got)
	assert.Empty(t, in)
	g.Groups = WithGroups([]Group{{Name: "secret-tag", Level: Red, Matches: []Match{{Tool: read, Input: `"name":"keys"`}}}})
	got, _ = levelOf(t, g, req(read, `{"name":"keys"}`))
	assert.Equal(t, Red, got, "a match on the input still names it")
	got, _ = levelOf(t, g, req(read, `{"name":"other"}`))
	assert.Equal(t, Green, got)
}

func TestAConfiguredPatternOnNodeAdminReadsStillRaisesThem(t *testing.T) {
	const read = "pao.node_admin.read_tag"
	m := core.ModeAuto
	g, _, asker := moded(t, "", &m)
	require.NoError(t, g.Policy.SetBuiltin(Rule{Tool: read, Risk: RiskRead}))
	shipped := ShippedGroups()
	i := slices.IndexFunc(shipped, func(gr Group) bool { return gr.Name == NodeAdminGroup })
	require.GreaterOrEqual(t, i, 0)
	for _, tools := range [][]string{{"pao.node_admin.read_*"}, {NodeAdminActions}} {
		gr := Group{Name: "tag-reads", Level: Red, Description: "reads tags", Tools: tools}
		g.Groups = WithGroups([]Group{gr})
		r := req(read, `{"kind":"read_tag","name":"a"}`)
		got, in := levelOf(t, g, r)
		assert.Equal(t, Red, got, "a configured pattern %v keeps its hold on the read", tools)
		assert.Contains(t, in, "tag-reads")
		assert.Contains(t, g.described(r, mustAction(t, r)), "reads tags")
		assert.NotContains(t, g.described(r, mustAction(t, r)), shipped[i].Description,
			"the node-admin group's own pattern still passes over the read")
		d := g.Decide(context.Background(), r)
		assert.False(t, d.Allow, "a red read is not run unasked: %+v", d)
	}
	assert.NotEmpty(t, asker.asked())
}

// A configured group that replaces the shipped node-admin group by its name,
// with the same pattern, is the operator's own rule: a read keeps raising it.
func TestAConfiguredNodeAdminReplacementStillRaisesReads(t *testing.T) {
	const read = "pao.node_admin.read_tag"
	m := core.ModeAuto
	g, _, asker := moded(t, "", &m)
	require.NoError(t, g.Policy.SetBuiltin(Rule{Tool: read, Risk: RiskRead}))
	gr := Group{Name: NodeAdminGroup, Level: Red, Description: "reads and changes tags", Tools: []string{NodeAdminActions}}
	g.Groups = WithGroups([]Group{gr})
	r := req(read, `{"kind":"read_tag","name":"a"}`)
	got, in := levelOf(t, g, r)
	assert.Equal(t, Red, got, "the replacement keeps its hold on the read")
	assert.Contains(t, in, NodeAdminGroup)
	assert.Contains(t, g.described(r, mustAction(t, r)), "reads and changes tags")
	d := g.Decide(context.Background(), r)
	assert.False(t, d.Allow, "a red read is not run unasked: %+v", d)
	assert.NotEmpty(t, asker.asked())
}
