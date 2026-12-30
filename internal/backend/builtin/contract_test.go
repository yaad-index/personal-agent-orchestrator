package builtin

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Each exception is an operator-visible limit. The same declarations drive
// the negative cases below and the comparison in docs/multi-runtime.md.
type harness struct {
	title, command, format, homeEnv string
	workdirRefusal                  string
	mustInherit, cannotInherit      []string
	keep, disable                   string
	rejectsAll                      bool
	message                         string
	meters                          map[string]reading
	notes                           map[string]string
	// signIn gives a profile the login its backend requires of every agent,
	// creating any shared login it names in home; nil when none is needed.
	signIn func(t *testing.T, p *core.Profile, home string)
}

type reading struct {
	line       string
	weeklyOnly bool
}

var contracts = map[string]harness{
	"claude-code": {
		title: "[Claude Code](claude-code.md)", command: "claude", format: "claude-code", homeEnv: "CLAUDE_CONFIG_DIR",
		cannotInherit: []string{"mcp"}, keep: "Read", disable: "Write",
		message: `{"type":"assistant","uuid":"one","message":{"role":"assistant","content":[{"type":"text","text":"hello"}]}}`,
		meters: map[string]reading{
			"claude-subscription": {line: `{"rate_limits":{"five_hour":{"used_percentage":20},"seven_day":{"used_percentage":35}}}`},
		},
		notes: claudeNotes,
	},
	"codex": {
		title: "[Codex with ChatGPT](codex.md)", command: "codex", format: "codex", homeEnv: "CODEX_HOME", workdirRefusal: "workspace belongs to a different agent",
		mustInherit: []string{"instructions", "mcp", "skills", "settings"},
		keep:        "apply_patch", disable: "view_image", rejectsAll: true,
		message: `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"text":"hello"}]}}}`,
		meters: map[string]reading{
			"codex-subscription":        {line: `{"type":"event_msg","timestamp":"2026-01-01T00:00:00Z","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"window_minutes":300,"used_percent":20},"secondary":{"window_minutes":10080,"used_percent":35}}}}`},
			"codex-subscription-weekly": {weeklyOnly: true, line: `{"type":"event_msg","timestamp":"2026-01-01T00:00:00Z","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"window_minutes":10080,"used_percent":35}}}}`},
		},
		notes:  codexNotes,
		signIn: codexSignIn,
	},
}

// codexSignIn puts a codex profile on its owner's shared ChatGPT login, as
// every codex agent is, with a synthetic login file in home.
func codexSignIn(t *testing.T, p *core.Profile, home string) {
	t.Helper()
	p.Startup.Command = "codex -c forced_login_method=chatgpt"
	p.ProvisionedLogin = true
	p.User, p.LoginOwner = "operator", "operator"
	p.Account, p.WorkspaceID = "work", "11111111-1111-4111-8111-111111111111"
	dir := filepath.Join(home, ".codex")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "auth.json"), []byte("synthetic-login"), 0600))
}

func TestHarnessContract(t *testing.T) {
	table := Table()
	require.ElementsMatch(t, slices.Collect(maps.Keys(table)), slices.Collect(maps.Keys(contracts)))
	for name := range table {
		t.Run(name, func(t *testing.T) {
			h := contracts[name]
			p := core.Profile{Backend: name, Inherit: h.mustInherit, Startup: core.Startup{Command: h.command}, Transcript: core.Transcript{Format: h.format}}
			if h.signIn != nil {
				h.signIn(t, &p, t.TempDir())
			}
			require.NoError(t, table.Check(p))
			for _, key := range h.cannotInherit {
				require.Contains(t, backend.Categories, backend.Category(key))
			}
			t.Run("isolation", func(t *testing.T) { h.checkIsolation(t, table, p) })
			t.Run("tools", func(t *testing.T) { h.checkTools(t, table, p) })
			t.Run("transcript", func(t *testing.T) { h.checkTranscript(t, table, name) })
			t.Run("windows", func(t *testing.T) { h.checkWindows(t, table, name) })
		})
	}
}

func (h harness) checkIsolation(t *testing.T, table backend.Table, p core.Profile) {
	adapter := table[p.Backend]
	for _, category := range backend.Categories {
		key := string(category)
		t.Run(key, func(t *testing.T) {
			q := p
			q.Inherit = slices.DeleteFunc(slices.Clone(h.mustInherit), func(s string) bool { return s == key })
			required := slices.Contains(h.mustInherit, key)
			require.Equal(t, !required, slices.Contains(adapter.Isolates(), category))
			if required {
				require.ErrorContains(t, table.Check(q), key)
			} else {
				require.NoError(t, table.Check(q))
			}
			q.Inherit = append(q.Inherit, key)
			if slices.Contains(h.cannotInherit, key) {
				require.ErrorContains(t, table.Check(q), key)
			} else {
				require.NoError(t, table.Check(q))
			}
		})
	}
}

func (h harness) checkTools(t *testing.T, table backend.Table, p core.Profile) {
	adapter := table[p.Backend]
	for _, tools := range []core.Tools{{Keep: &[]string{h.keep}}, {Disable: &[]string{h.disable}}} {
		q := p
		q.Tools = tools
		require.NoError(t, table.Check(q))
		b, ok := table.Builtins(q, core.Tools{})
		require.True(t, ok)
		require.Contains(t, b.On, h.keep)
		require.Contains(t, b.Off, h.disable)
		require.NotContains(t, b.On, h.disable)
		if tools.Keep != nil {
			td, ok := adapter.(backend.ToolDisabler)
			require.True(t, ok)
			require.ElementsMatch(t, append([]string{h.keep}, td.PaoNeeds()...), b.On)
		}
	}
	q := p
	q.Tools = core.Tools{All: true}
	if h.rejectsAll {
		require.Error(t, table.Check(q))
	} else {
		require.NoError(t, table.Check(q))
		b, ok := table.Builtins(q, core.Tools{})
		require.True(t, ok)
		td, ok := adapter.(backend.ToolDisabler)
		require.True(t, ok)
		require.ElementsMatch(t, td.PaoNeeds(), b.On)
	}
}

func (h harness) checkTranscript(t *testing.T, table backend.Table, name string) {
	adapter := table[name]
	tr, ok := adapter.(backend.Transcripter)
	require.True(t, ok)
	require.Equal(t, h.format, tr.TranscriptFormat())
	rd := table.TranscriptReaders()[h.format]
	require.NotNil(t, rd)
	entries, err := rd.Parse([]byte(h.message))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, core.KindMessage, entries[0].Kind)
	require.Equal(t, "assistant", entries[0].Role)
	require.Equal(t, "hello", entries[0].Text)
	_, err = rd.Parse([]byte("{"))
	require.Error(t, err)
}

func (h harness) checkWindows(t *testing.T, table backend.Table, name string) {
	adapter := table[name]
	source, ok := adapter.(backend.Meterer)
	if !ok {
		require.Empty(t, h.meters)
		return
	}
	require.ElementsMatch(t, slices.Collect(maps.Keys(source.Meters())), slices.Collect(maps.Keys(h.meters)))
	for id, r := range h.meters {
		t.Run(id, func(t *testing.T) {
			m := table.Meters()[id]
			require.True(t, m.Reported)
			require.Nil(t, m.New)
			require.Equal(t, r.weeklyOnly, m.WeeklyOnly)
			var got *core.BudgetFigure
			if m.Transcript != nil {
				rd := m.Transcript(backend.WorkspaceReports{Figure: func(f core.BudgetFigure, _ time.Time) { got = &f }})
				_, err := rd.Parse([]byte(r.line))
				require.NoError(t, err)
			} else {
				status, ok := table.StatusLiner(name)
				require.True(t, ok)
				report, err := status.ParseStatusLine(strings.NewReader(r.line))
				require.NoError(t, err)
				got = report.Figure
			}
			require.NotNil(t, got)
			require.Equal(t, 65.0, got.Week.Left)
			if r.weeklyOnly {
				require.Zero(t, got.FiveHour)
			} else {
				require.Equal(t, 80.0, got.FiveHour.Left)
			}
		})
	}
}
