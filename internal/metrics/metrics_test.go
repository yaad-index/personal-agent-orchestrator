package metrics

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestACounterCountsBySortedLabelValues(t *testing.T) {
	c := NewCounter("pao_test_total", "A test.", "kind", "who")
	c.Inc("b", "x")
	c.Inc("a", "y")
	c.Add(2, "b", "x")
	c.Inc("only one value")
	c.Add(-1, "a", "y")

	assert.Equal(t, 3.0, c.Value("b", "x"))
	assert.Equal(t, 1.0, c.Value("a", "y"), "a negative add and a wrong number of values are ignored")
	f := c.Family()
	assert.Equal(t, Counter, f.Type)
	assert.Equal(t, []Sample{{Labels: []string{"a", "y"}, Value: 1}, {Labels: []string{"b", "x"}, Value: 3}}, f.Samples)
}

func TestACounterWithoutLabelsIsOneSample(t *testing.T) {
	c := NewCounter("pao_plain_total", "Plain.")
	c.Inc()
	c.Inc()
	assert.Equal(t, []Sample{{Value: 2}}, c.Family().Samples)
}

func TestACounterWithoutLabelsStartsAtZero(t *testing.T) {
	var b strings.Builder
	require.NoError(t, Write(&b, []Family{NewCounter("pao_plain_total", "Plain.").Family()}))
	assert.Equal(t, "# HELP pao_plain_total Plain.\n# TYPE pao_plain_total counter\npao_plain_total 0\n", b.String())
}

func TestASeededLabelIsWrittenAtZeroBeforeItCounts(t *testing.T) {
	c := NewCounter("pao_seeded_total", "Seeded.", "reason")
	c.Inc("b")
	c.Seed("a", "b")
	c.Seed("a")

	var first, second strings.Builder
	require.NoError(t, Write(&first, []Family{c.Family()}))
	assert.Equal(t, `# HELP pao_seeded_total Seeded.
# TYPE pao_seeded_total counter
pao_seeded_total{reason="a"} 0
pao_seeded_total{reason="b"} 1
`, first.String(), "a seeded value starts at zero; seeding keeps what was counted")

	c.Inc("a")
	require.NoError(t, Write(&second, []Family{c.Family()}))
	assert.Contains(t, second.String(), `pao_seeded_total{reason="a"} 1`+"\n", "the first event is an increase from zero")

	two := NewCounter("pao_two_total", "Two labels.", "x", "y")
	two.Seed("a")
	assert.Empty(t, two.Family().Samples, "only a one-label counter is seeded")
}

func TestWriteIsThePrometheusTextFormat(t *testing.T) {
	var b strings.Builder
	require.NoError(t, Write(&b, []Family{
		{Name: "pao_a", Help: "Help with a \\ and\na newline.", Type: Gauge, Labels: []string{"l"},
			Samples: []Sample{{Labels: []string{`quote " back \ line` + "\n"}, Value: 0.5}}},
		{Name: "pao_b_total", Help: "No samples.", Type: Counter},
		{Name: "pao_c", Help: "Odd values.", Type: Gauge, Samples: []Sample{{Value: math.Inf(1)}, {Value: 3}}},
	}))
	assert.Equal(t, `# HELP pao_a Help with a \\ and\na newline.
# TYPE pao_a gauge
pao_a{l="quote \" back \\ line\n"} 0.5
# HELP pao_b_total No samples.
# TYPE pao_b_total counter
# HELP pao_c Odd values.
# TYPE pao_c gauge
pao_c +Inf
pao_c 3
`, b.String())
}

func TestEveryEventCounterIsWrittenEvenBeforeItCounts(t *testing.T) {
	var b strings.Builder
	require.NoError(t, Write(&b, Events()))
	for _, name := range []string{"pao_task_transitions_total", "pao_dispatch_total", "pao_dispatch_waits_total",
		"pao_budget_events_total", "pao_agent_lifecycle_total", "pao_egress_requests_total", "pao_egress_refused_total",
		"pao_egress_secret_substitutions_total"} {
		assert.Contains(t, b.String(), "# TYPE "+name+" counter\n")
	}
}

func TestBool(t *testing.T) {
	assert.Equal(t, 1.0, Bool(true))
	assert.Equal(t, 0.0, Bool(false))
}
