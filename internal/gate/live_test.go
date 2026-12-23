package gate

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func TestEachDecisionTakesTheSettingsInEffectAsItStarts(t *testing.T) {
	m := core.ModeSkip
	g, _, asker := moded(t, "", &m)
	restart, err := NewMatch("Bash", "systemctl restart")
	require.NoError(t, err)
	own := g.Groups
	now := Settings{AutoAllow: g.AutoAllow, AskTimeout: time.Minute, Groups: ShippedGroups()}
	reads := 0
	g.Live = func() Settings { reads++; return now }

	d := g.Decide(context.Background(), bash("systemctl restart app"))
	assert.True(t, d.Allow, "green under skip: not asked")
	assert.Empty(t, asker.asked())

	now.Groups = append(ShippedGroups(), Group{Name: "ops/restart", Level: Red, Description: "Restarts a service.", Matches: []Match{restart}})
	d = g.Decide(context.Background(), bash("systemctl restart app"))
	assert.Equal(t, "operator", d.Via, "the group a reload added makes it red")
	assert.Len(t, asker.asked(), 1)
	assert.Equal(t, 2, reads, "read once for each decision")
	assert.Equal(t, own, g.Groups, "the gate's own fields are left as they were")

	g.Confirm(context.Background(), req("pao.ha__TurnOn", `{}`))
	g.Denied("Bash", []byte(`{"command":"ls"}`))
	assert.Equal(t, 4, reads, "a confirmation and the operator's own act read them too")
}

func TestAReloadedGateTakesItsAutoAllowedRisksAndItsAskTimeout(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true}}
	g, _ := newGate(t, "", nil, asker)
	now := Settings{AutoAllow: map[Risk]bool{RiskRead: true}}
	g.Live = func() Settings { return now }
	assert.True(t, g.Decide(context.Background(), bash("ls")).Allow)
	assert.Empty(t, asker.asked())
	now.AutoAllow = map[Risk]bool{}
	assert.Equal(t, "operator", g.Decide(context.Background(), bash("ls")).Via, "reads asked once the reload took them out")

	b := newBoard()
	c := &Gate{Asker: NewPending(b), AskTimeout: time.Hour, Live: func() Settings { return Settings{AskTimeout: 30 * time.Millisecond} }}
	got := make(chan Decision, 1)
	go func() { got <- c.Confirm(context.Background(), confirmRequest()) }()
	<-b.asked
	select {
	case d := <-got:
		assert.Equal(t, "no operator answer arrived in time", d.Reason)
	case <-time.After(5 * time.Second):
		t.Fatal("the ask timeout in effect was not the one waited by")
	}
}

// A decision takes the mode, grants and standing authorization from the one
// version of the settings it read as it started, never the gate's own, which
// may be another version's.
func TestADecisionTakesItsModeGrantsAndStandingFromTheSettingsItRead(t *testing.T) {
	m := core.ModeAsk
	g, _, asker := moded(t, "", &m)
	g.Mode = func(string) core.Mode {
		t.Error("the gate's own mode was read beside the settings'")
		return core.ModeAsk
	}
	g.Standing = coverAll{Refused}
	skip := func(string) core.Mode { return core.ModeSkip }
	g.Live = func() Settings {
		return Settings{AutoAllow: g.AutoAllow, Groups: ShippedGroups(), Mode: skip, Grants: &oneGrant{}, Standing: coverAll{Covered}}
	}
	d := g.Decide(context.Background(), bash("systemctl restart app"))
	assert.True(t, d.Allow, "green under the settings' skip mode")
	d = g.Decide(context.Background(), execReq("uptime"))
	assert.True(t, d.Allow, "admitted by the settings' grants")
	assert.Equal(t, "standing", d.Via, "covered by the settings' standing authorization")
	assert.Empty(t, asker.asked())
}
