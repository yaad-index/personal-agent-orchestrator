package gate

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func TestAMatchMemberNamesOnlyTheCallsWhoseInputItMatches(t *testing.T) {
	m := core.ModeSkip
	g, judge, asker := moded(t, `[{"tool":"pao.ha__TurnOff","effect":"allow"}]`, &m)
	fridge, err := NewMatch("pao.ha__TurnOff", "fridge")
	require.NoError(t, err)
	g.Groups = append(ShippedGroups(), Group{Name: "ha/denied", Level: Red, Description: "Turns the fridge off.", Matches: []Match{fridge}})
	g.Standing = coverAll{c: Covered}

	d := g.Decide(context.Background(), req("pao.ha__TurnOff", `{"name":"fridge plug"}`))
	assert.Equal(t, "operator", d.Via, "red: asked under skip, ahead of an allow rule and standing authorization")
	assert.Equal(t, []bool{true}, asker.once, "for this once alone")
	assert.Equal(t, [][]string{{"Turns the fridge off."}}, asker.described)

	d = g.Decide(context.Background(), req("pao.ha__TurnOff", `{"name":"lamp"}`))
	assert.True(t, d.Allow, "a call the match does not name keeps the level it had")
	assert.Len(t, asker.asked(), 1)
	assert.Zero(t, judge.calls)
}

func TestAMatchMemberNamesAShellLineByItsInputToo(t *testing.T) {
	m := core.ModeSkip
	g, _, asker := moded(t, "", &m)
	restart, err := NewMatch("Bash", "systemctl restart")
	require.NoError(t, err)
	g.Groups = append(ShippedGroups(), Group{Name: "ops/restart", Level: Red, Description: "Restarts a service.", Matches: []Match{restart}})
	got, why := levelOf(t, g, bash("systemctl restart app"))
	assert.Equal(t, Red, got)
	assert.Equal(t, "Bash is in ops/restart", why)
	got, _ = levelOf(t, g, bash("systemctl status app"))
	assert.Equal(t, Green, got)
	g.Decide(context.Background(), bash("systemctl restart app"))
	assert.Equal(t, [][]string{{"Restarts a service."}}, asker.described)
}

func TestAQuestionCarriesEveryGroupNamingTheActionNotOnlyTheOneThatSetItsLevel(t *testing.T) {
	m := core.ModeAsk
	g, judge, asker := moded(t, "", &m)
	judge.v = Inconclusive
	g.Groups = []Group{
		{Name: "privilege", Level: Red, Description: "Runs as root.", Commands: []string{"sudo"}},
		{Name: "power", Level: Red, Description: "Restarts the machine.", Commands: []string{"reboot"}},
		{Name: "builds", Level: Yellow, Description: "Builds and installs.", Commands: []string{"make"}},
		{Name: "quiet", Level: Yellow, Commands: []string{"true"}},
		{Name: "touching", Level: Green, Description: "Touches a file.", Commands: []string{"touch"}},
	}
	g.Decide(context.Background(), bash("sudo reboot"))
	g.Decide(context.Background(), bash("make && sudo true"))
	g.Decide(context.Background(), bash("make"))
	g.Decide(context.Background(), bash("touch x"))
	assert.Equal(t, [][]string{
		{"Runs as root.", "Restarts the machine."},
		{"Runs as root.", "Builds and installs."},
		{"Builds and installs."},
		nil,
	}, asker.described, "every yellow and red group naming it, in the groups' order; a group with none adds none; a green action carries none")
}

func TestAnUnresolvedLineCarriesTheRedGroupsItsWordsName(t *testing.T) {
	m := core.ModeAuto
	g, _, asker := moded(t, "", &m)
	g.Groups = []Group{{Name: "power", Level: Red, Description: "Restarts the machine.", Commands: []string{"reboot"}}}
	g.Decide(context.Background(), bash(`eval "$X"; reboot`))
	assert.Equal(t, [][]string{{"Restarts the machine."}}, asker.described)
}
