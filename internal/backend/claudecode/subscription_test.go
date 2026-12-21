package claudecode

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// A subscription's figure is reported by its agents; nothing reads it, and no
// credentials file is needed (ADR-0110 point 1).
func TestASubscriptionsFigureIsReportedNotRead(t *testing.T) {
	m := Adapter{}.Meters()[SubscriptionReader]
	assert.True(t, m.Reported)
	require.NotNil(t, m.Login)
	assert.Equal(t, "claude setup-token", m.Login.RenewCommand)
	assert.False(t, m.Credentials)
	assert.Nil(t, m.New, "there is no reader to build: no usage endpoint is called")
}

func parseFile(t *testing.T, name string) core.BudgetReport {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	r, err := Adapter{}.ParseStatusLine(f)
	require.NoError(t, err)
	return r
}

// What Claude Code gives its status line, as recorded from a real session
// (version 2.1.345, a subscription login, paths and ids replaced): before any
// model call there are no limits; after one, both windows with their resets.
func TestTheStatusLinesLimitsAreTheShareLeftOfEachWindow(t *testing.T) {
	before := parseFile(t, "statusline-before-call.json")
	assert.Equal(t, core.BudgetReport{}, before, "no call yet, so no figure and nothing to say")

	after := parseFile(t, "statusline-after-call.json")
	require.NotNil(t, after.Figure)
	assert.True(t, after.Called)
	assert.Equal(t, core.BudgetFigure{
		Week:     core.BudgetWindow{Left: 99, Resets: time.Unix(1798290000, 0).UTC()},
		FiveHour: core.BudgetWindow{Left: 90, Resets: time.Unix(1797700800, 0).UTC()},
	}, *after.Figure, "the context window's own used_percentage is not a limit")
}

// A call made with no limits given is said, so the node can tell a login that
// has none from an agent that has not called yet (ADR-0110 point 7).
func TestACallWithNoLimitsIsSaid(t *testing.T) {
	r, err := Adapter{}.ParseStatusLine(strings.NewReader(`{"cost":{"total_api_duration_ms":1200}}`))
	require.NoError(t, err)
	assert.Equal(t, core.BudgetReport{Called: true}, r)
}

// Limits that are not whole, or not shares, are refused rather than guessed
// at (ADR-0035 point 1).
func TestLimitsThatAreNotWholeAreRefused(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"not json":         {`{`, "not the expected JSON"},
		"week missing":     {`{"rate_limits":{"five_hour":{"used_percentage":1}}}`, "no seven_day share used"},
		"five-hour no use": {`{"rate_limits":{"five_hour":{"resets_at":1},"seven_day":{"used_percentage":1}}}`, "no five_hour share used"},
		"over 100":         {`{"rate_limits":{"five_hour":{"used_percentage":101},"seven_day":{"used_percentage":1}}}`, "five_hour share used 101 is outside 0-100"},
		"negative":         {`{"rate_limits":{"five_hour":{"used_percentage":1},"seven_day":{"used_percentage":-1}}}`, "seven_day share used -1 is outside 0-100"},
	} {
		_, err := Adapter{}.ParseStatusLine(strings.NewReader(c.in))
		assert.ErrorContains(t, err, c.want, name)
	}
}

// A window given with no reset still counts; its reset is simply unknown.
func TestAWindowWithNoResetIsKept(t *testing.T) {
	r, err := Adapter{}.ParseStatusLine(strings.NewReader(`{"rate_limits":{"five_hour":{"used_percentage":0},"seven_day":{"used_percentage":100}}}`))
	require.NoError(t, err)
	assert.Equal(t, &core.BudgetFigure{Week: core.BudgetWindow{Left: 0}, FiveHour: core.BudgetWindow{Left: 100}}, r.Figure)
}

// pao's status line is installed through --settings, which stands above the
// working directory's own settings, and only when the launch gives one
// (ADR-0110 point 2).
func TestPaosStatusLineIsInstalledThroughTheSettingsOverride(t *testing.T) {
	statusOf := func(l backend.Launch) map[string]any {
		p := core.Profile{Name: "a", Backend: Name, Workdir: "/srv/agents/a"}
		p.Startup.Command = `printf '%s\0'`
		s, err := Adapter{}.Command(p, l.For(p))
		require.NoError(t, err)
		out, err := exec.Command("sh", "-c", s.Command).Output()
		require.NoError(t, err)
		var raw map[string]any
		require.NoError(t, json.Unmarshal([]byte(value(t, strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), "--settings")), &raw))
		sl, _ := raw["statusLine"].(map[string]any)
		return sl
	}
	assert.Nil(t, statusOf(launch), "no status line command, none installed")

	with := launch
	with.StatusLine = "'/opt/pao it''s' statusline"
	assert.Equal(t, map[string]any{"type": "command", "command": "'/opt/pao it''s' statusline --backend='claude-code'", "padding": float64(0)}, statusOf(with))
}
