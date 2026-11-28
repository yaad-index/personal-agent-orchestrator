package gate

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const askLocks = `[
	{"tool":"pao.ha__HassTurnOff","match":"\"domain\":\"lock\"","effect":"ask","source":"config"},
	{"tool":"pao.ha__HassTurnOff","match":"\"name\":\"front door\"","effect":"deny","source":"config"},
	{"tool":"pao.ha__HassTurnOff","effect":"allow","source":"config"}
]`

func TestAnAskRuleAsksEvenWhatAStandingAuthorizationCovers(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: false, Reason: "not tonight"}}
	g, _ := newGate(t, askLocks, &fakeJudge{v: VerdictAllow}, asker)
	s := &fakeStanding{c: Covered}
	g.Standing = s

	d := g.Decide(context.Background(), req("pao.ha__HassTurnOff", `{"domain":"lock","name":"back door"}`))
	assert.False(t, d.Allow)
	assert.Equal(t, "operator", d.Via)
	assert.Equal(t, "not tonight", d.Reason)
	assert.Equal(t, []string{`pao.ha__HassTurnOff {"domain":"lock","name":"back door"}`}, asker.asked(), "asked, not judged")
	assert.Empty(t, s.calls, "the task is not consulted about an action a rule asks about")

	d = g.Decide(context.Background(), req("pao.ha__HassTurnOff", `{"domain":"light","name":"kitchen"}`))
	assert.True(t, d.Allow)
	assert.Equal(t, "standing", d.Via, "an argument no ask rule matches runs under the standing authorization")
	assert.Len(t, asker.asked(), 1)
}

func TestADenyBeatsAnAsk(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true}}
	g, _ := newGate(t, askLocks, nil, asker)
	d := g.Decide(context.Background(), req("pao.ha__HassTurnOff", `{"domain":"lock","name":"front door"}`))
	assert.False(t, d.Allow)
	assert.Equal(t, "rule", d.Via)
	assert.Empty(t, asker.asked())
}

func TestAnAskRuleAsksWhatAnAllowOrARiskLevelWouldLetThrough(t *testing.T) {
	stored := `[{"tool":"Read","match":"secrets","effect":"ask","source":"config"}]`
	asker := &fakeAsker{ans: Answer{Allow: true}}
	g, _ := newGate(t, stored, nil, asker)

	d := g.Decide(context.Background(), req("Read", `{"file_path":"/etc/secrets"}`))
	assert.True(t, d.Allow)
	assert.Equal(t, "operator", d.Via, "a read, auto-allowed elsewhere, is asked here")
	d = g.Decide(context.Background(), req("Read", `{"file_path":"/etc/hosts"}`))
	assert.Equal(t, "rule", d.Via)
	assert.Len(t, asker.asked(), 1)

	allowed, _ := newGate(t, askLocks, nil, asker)
	d = allowed.Decide(context.Background(), req("pao.ha__HassTurnOff", `{"domain":"lock","name":"back door"}`))
	assert.Equal(t, "operator", d.Via, "the allow after it does not hold")
}

func TestAlwaysOnAnAskedActionAllowsItOnceAndIsNotWrittenBack(t *testing.T) {
	asker := &fakeAsker{ans: Answer{Allow: true, Remember: true}}
	g, path := newGate(t, askLocks, nil, asker)
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	d := g.Decide(context.Background(), req("pao.ha__HassTurnOff", `{"domain":"lock","name":"back door"}`))
	assert.True(t, d.Allow)
	assert.Contains(t, d.Reason, "for this once")
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "nothing is remembered that the ask rule would override")

	g.Decide(context.Background(), req("pao.ha__HassTurnOff", `{"domain":"lock","name":"back door"}`))
	assert.Len(t, asker.asked(), 2, "asked again the next time")
}

func TestAnUnansweredAskIsADenial(t *testing.T) {
	g, _ := newGate(t, askLocks, nil, &fakeAsker{block: true})
	g.AskTimeout = 10 * time.Millisecond
	g.Standing = &fakeStanding{c: Covered}
	d := g.Decide(context.Background(), req("pao.ha__HassTurnOff", `{"domain":"lock","name":"back door"}`))
	assert.False(t, d.Allow)
	assert.Equal(t, "closed", d.Via)
}

func TestAnAskRuleIsAValidEffect(t *testing.T) {
	_, err := LoadPolicy(writePolicy(t, `[{"tool":"Bash","effect":"ask"}]`))
	require.NoError(t, err)
	_, err = LoadPolicy(writePolicy(t, `[{"tool":"Bash","effect":"maybe"}]`))
	assert.ErrorContains(t, err, `unknown effect "maybe"`)
}

func writePolicy(t *testing.T, stored string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.json")
	require.NoError(t, os.WriteFile(path, []byte(stored), 0o600))
	return path
}
