package gate

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeStanding answers every call the same way and keeps what it was asked.
type fakeStanding struct {
	c     Coverage
	why   string
	calls []string
}

func (f *fakeStanding) Covers(_ context.Context, agent, tool string) (Coverage, string) {
	f.calls = append(f.calls, agent+" "+tool)
	return f.c, f.why
}

func TestACoveredCallRunsUnaskedAndNoJudgeIsConsulted(t *testing.T) {
	asker, judge := &fakeAsker{ans: Answer{Allow: false}}, &fakeJudge{v: VerdictDeny}
	g, _ := newGate(t, "", judge, asker)
	s := &fakeStanding{c: Covered}
	g.Standing = s

	d := g.Decide(context.Background(), req("Bash", `{"command":"make"}`))
	assert.True(t, d.Allow)
	assert.Equal(t, "standing", d.Via)
	assert.Equal(t, []string{"a Bash"}, s.calls, "asked about this agent and this tool")
	assert.Empty(t, asker.asked())
	assert.Zero(t, judge.calls)
}

func TestARefusedCallIsDeniedWithItsReasonAndNeverAsked(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true}}
	g, _ := newGate(t, "", nil, asker)
	g.Standing = &fakeStanding{c: Refused, why: `its owner no longer holds tag "ha"`}

	d := g.Decide(context.Background(), req("Read", `{"file_path":"/etc/hosts"}`))
	assert.False(t, d.Allow, "a refusal beats even a read the rules allow")
	assert.Equal(t, "standing", d.Via)
	assert.Equal(t, `its owner no longer holds tag "ha"`, d.Reason)
	assert.Empty(t, asker.asked())
}

func TestACallNoTaskCoversGoesToTheGateAsBefore(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true}}
	g, _ := newGate(t, "", nil, asker)
	g.Standing = &fakeStanding{c: NotCovered}

	d := g.Decide(context.Background(), req("Bash", `{"command":"make"}`))
	assert.True(t, d.Allow)
	assert.Equal(t, "operator", d.Via)
	require.Len(t, asker.asked(), 1)

	d = g.Decide(context.Background(), req("Read", `{"file_path":"/etc/hosts"}`))
	assert.Equal(t, "rule", d.Via, "the rules still decide what no task covers")
}

func TestADenyRuleBeatsAStandingAuthorization(t *testing.T) {
	stored := `[{"tool":"Bash","match":"rm -rf","effect":"deny","source":"config"}]`
	g, _ := newGate(t, stored, nil, &fakeAsker{})
	s := &fakeStanding{c: Covered}
	g.Standing = s

	d := g.Decide(context.Background(), req("Bash", `{"command":"rm -rf /"}`))
	assert.False(t, d.Allow)
	assert.Equal(t, "rule", d.Via)
	assert.Empty(t, s.calls, "a denied call is refused before any task is asked about")

	d = g.Decide(context.Background(), req("Bash", `{"command":"make"}`))
	assert.True(t, d.Allow)
	assert.Equal(t, "standing", d.Via)
}
