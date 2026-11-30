package compact

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// lines is a context reader over lines of the form "tokens", "tokens!" for a
// turn's end and "c tokens" for a compaction; any other line says nothing.
type lines struct{}

func (lines) Format() string { return "test" }

func (lines) Read(line []byte) (core.ContextReading, bool) {
	s := string(line)
	var r core.ContextReading
	if len(s) > 2 && s[:2] == "c " {
		r.Compacted, s = true, s[2:]
	}
	if n := len(s); n > 0 && s[n-1] == '!' {
		r.TurnEnded, s = true, s[:n-1]
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return core.ContextReading{}, false
		}
		r.Tokens = r.Tokens*10 + int(c-'0')
	}
	return r, s != ""
}

type entries struct{ parsed []string }

func (e *entries) Parse(line []byte) ([]core.Entry, error) {
	e.parsed = append(e.parsed, string(line))
	return []core.Entry{{Text: string(line)}}, nil
}

func TestTheGaugeKeepsEachAgentsLatestReading(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	g := &Gauge{Clock: func() time.Time { return at }}
	_, ok := g.Latest("a")
	assert.False(t, ok, "no reading yet")

	g.Record("a", 200, core.ContextReading{Tokens: 50})
	g.Record("b", 1000, core.ContextReading{Tokens: 900})
	at = at.Add(time.Minute)
	g.Record("a", 200, core.ContextReading{Tokens: 120, TurnEnded: true})

	u, ok := g.Latest("a")
	require.True(t, ok)
	assert.Equal(t, Usage{ContextReading: core.ContextReading{Tokens: 120, TurnEnded: true}, Window: 200, At: at, Seq: 2}, u)
	assert.InDelta(t, 60.0, u.Percent(), 1e-9)
	b, _ := g.Latest("b")
	assert.Equal(t, uint64(1), b.Seq, "each agent counts its own readings")
	assert.InDelta(t, 90.0, b.Percent(), 1e-9)

	g.Forget("a")
	_, ok = g.Latest("a")
	assert.False(t, ok)
	assert.Zero(t, Usage{ContextReading: core.ContextReading{Tokens: 5}}.Percent(), "no window, no share")
}

func TestTheTapReadsEachLineAndStillParsesIt(t *testing.T) {
	var got []core.ContextReading
	inner := &entries{}
	rd := Tap(inner, lines{}, func(r core.ContextReading) { got = append(got, r) })
	for _, l := range []string{"hello", "40", "c 7", "55!"} {
		es, err := rd.Parse([]byte(l))
		require.NoError(t, err)
		assert.Equal(t, []core.Entry{{Text: l}}, es)
	}
	assert.Equal(t, []string{"hello", "40", "c 7", "55!"}, inner.parsed, "every line still reaches the transcript reader")
	assert.Equal(t, []core.ContextReading{{Tokens: 40}, {Tokens: 7, Compacted: true}, {Tokens: 55, TurnEnded: true}}, got)
}

func TestFollowingStartsFromTheTranscriptsLastReading(t *testing.T) {
	dir := t.TempDir()
	_, ok, err := Last(filepath.Join(dir, "absent"), lines{})
	require.NoError(t, err, "a transcript not there yet is not an error")
	assert.False(t, ok)

	old := filepath.Join(dir, "old.jsonl")
	require.NoError(t, os.WriteFile(old, []byte("999\n"), 0o600))
	past := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(old, past, past))
	live := filepath.Join(dir, "live.jsonl")
	require.NoError(t, os.WriteFile(live, []byte("10\nhello\n30!\nc 4\nsaid nothing\n77"), 0o600))

	r, ok, err := Last(dir, lines{})
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, core.ContextReading{Tokens: 4, Compacted: true}, r, "the newest transcript's last whole line that says something; a line still being written is not read")

	r, ok, err = Last(old, lines{})
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 999, r.Tokens, "a file is itself")

	empty := filepath.Join(dir, "e", "x.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(empty), 0o700))
	require.NoError(t, os.WriteFile(empty, []byte("hello\n"), 0o600))
	_, ok, err = Last(empty, lines{})
	require.NoError(t, err)
	assert.False(t, ok, "a transcript with no reading has none")
}
