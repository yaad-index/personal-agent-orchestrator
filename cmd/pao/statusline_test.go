package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/budget"
)

type sentReport struct {
	socket, agent string
	r             budget.Report
}

// The status line reports what the backend gave it to the node, as the agent
// it runs for, and draws the share left of each window.
func TestTheStatusLineReportsTheLimitsAndDrawsThem(t *testing.T) {
	sl, ok := builtin.Table().StatusLiner("claude-code")
	if !assert.True(t, ok) {
		return
	}
	var sent []sentReport
	post := func(_ context.Context, socket, agent string, r budget.Report) error {
		sent = append(sent, sentReport{socket, agent, r})
		return nil
	}
	var out bytes.Buffer
	in := `{"cost":{"total_api_duration_ms":5},"rate_limits":{"five_hour":{"used_percentage":12.4},"seven_day":{"used_percentage":60}}}`
	runStatusline(context.Background(), sl, strings.NewReader(in), &out, "bee", "/run/gate.sock", post)
	assert.Equal(t, "week 40% left · five-hour 88% left\n", out.String())
	if assert.Len(t, sent, 1) {
		assert.Equal(t, "bee", sent[0].agent)
		assert.Equal(t, "/run/gate.sock", sent[0].socket)
		assert.True(t, sent[0].r.Called)
		assert.InDelta(t, 87.6, sent[0].r.Figure.FiveHour.Left, 1e-9)
	}

	out.Reset()
	runStatusline(context.Background(), sl, strings.NewReader(`{"cost":{"total_api_duration_ms":0}}`), &out, "bee", "/run/gate.sock", post)
	assert.Empty(t, out.String(), "no figure yet draws nothing")
	assert.Len(t, sent, 2, "and is still reported")
}

// What goes wrong is drawn in the line, never failed: a status line is not a
// gate, and the agent runs on.
func TestTheStatusLineDrawsWhatWentWrong(t *testing.T) {
	sl, _ := builtin.Table().StatusLiner("claude-code")
	never := func(context.Context, string, string, budget.Report) error {
		t.Error("nothing is reported")
		return nil
	}
	refused := func(context.Context, string, string, budget.Report) error { return errors.New("the node refused") }
	for name, c := range map[string]struct {
		agent, socket, in string
		post              postReport
		want              string
	}{
		"not pao's":   {"", "/s", `{}`, never, "pao: not started by pao\n"},
		"no socket":   {"bee", "", `{}`, never, "pao: not started by pao\n"},
		"unreadable":  {"bee", "/s", `{`, never, "pao: budget not reported: the status line's input is not the expected JSON\n"},
		"not taken":   {"bee", "/s", `{}`, refused, "pao: budget not reported: the node refused\n"},
		"half limits": {"bee", "/s", `{"rate_limits":{"five_hour":{"used_percentage":1}}}`, never, "pao: budget not reported: the status line's limits have no seven_day share used\n"},
	} {
		var out bytes.Buffer
		runStatusline(context.Background(), sl, strings.NewReader(c.in), &out, c.agent, c.socket, c.post)
		assert.Equal(t, c.want, out.String(), name)
	}
	var out bytes.Buffer
	runStatusline(context.Background(), nil, strings.NewReader(`{}`), &out, "bee", "/s", never)
	assert.Equal(t, "pao: no status line format for this backend\n", out.String())
}
