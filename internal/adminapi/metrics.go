package adminapi

import (
	"bytes"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// WithMetrics serves pao's operational metrics at GET /metrics, in the
// Prometheus text format, behind the operator's token and the UI session as
// every other route, and the metrics token when one is set (ADR-0156). The
// gauges are read at each request from the views this server
// already serves (the tasks, the budget and the node); events adds the
// families counted as things happen, metrics.Events in the daemon.
func WithMetrics(events func() []metrics.Family) Option {
	return func(s *Server) { s.metrics = events }
}

// WithMetricsToken sets a token that opens GET /metrics and no other route,
// so a scraper need not hold the operator's token, which authorizes every
// change on the listener (ADR-0156 point 2). Empty, there is none: only the
// operator's token and the UI session reach the metrics.
func WithMetricsToken(token string) Option {
	return func(s *Server) { s.metricsToken = []byte(token) }
}

// metricsAuth lets a call with the metrics token through, and any other call
// to the operator's check. Only GET /metrics is wrapped in it, so the metrics
// token is unauthenticated everywhere else.
func (s *Server) metricsAuth(next http.HandlerFunc) http.HandlerFunc {
	operator := s.auth(next)
	return func(w http.ResponseWriter, r *http.Request) {
		got, hasScheme := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if hasScheme && len(s.metricsToken) > 0 && subtle.ConstantTimeCompare([]byte(got), s.metricsToken) == 1 {
			next(w, r)
			return
		}
		operator(w, r)
	}
}

func (s *Server) registerMetrics(mux routeRegistrar) {
	if s.metrics == nil {
		return
	}
	mux.HandleFunc("GET /metrics", s.metricsAuth(func(w http.ResponseWriter, r *http.Request) {
		fams := s.gauges(r)
		fams = append(fams, s.metrics()...)
		var buf bytes.Buffer
		if err := metrics.Write(&buf, fams); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", metrics.ContentType)
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(buf.Bytes())
	}))
}

// budgetStates are every state an account's budget can be in, each a sample
// of pao_budget_state, 1 for the one it is in.
var budgetStates = []string{"unmetered", "readable", "unknown", "fault"}

// gauges are the families read from the state pao keeps, now.
func (s *Server) gauges(r *http.Request) []metrics.Family {
	var out []metrics.Family
	if s.node != nil {
		n := s.node()
		out = append(out, metrics.Family{Name: "pao_build_info", Help: "The running build of pao; always 1.", Type: metrics.Gauge,
			Labels: []string{"version"}, Samples: []metrics.Sample{{Labels: []string{n.Build}, Value: 1}}})
		out = append(out, agentGauges(n.Agents))
	}
	if s.tasks != nil {
		ts, err := s.tasks.List(r.Context(), access.Operator)
		if err != nil {
			// What could be read is still counted, as /v1/tasks lists it.
			slog.Warn("metrics: some tasks could not be read", "error", err)
		}
		out = append(out, taskGauges(ts)...)
	}
	if s.budget != nil {
		out = append(out, budgetGauges(s.budget())...)
	}
	return out
}

// counts tallies samples by their label values, written in sorted order.
type counts map[string]float64

func (c counts) add(values ...string) { c[strings.Join(values, "\x00")]++ }

func (c counts) samples() []metrics.Sample {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]metrics.Sample, 0, len(keys))
	for _, k := range keys {
		out = append(out, metrics.Sample{Labels: strings.Split(k, "\x00"), Value: c[k]})
	}
	return out
}

func agentGauges(agents []apitypes.NodeAgentJSON) metrics.Family {
	c := counts{}
	for _, a := range agents {
		c.add(a.Profile, a.Backend, a.Flag)
	}
	return metrics.Family{Name: "pao_agents", Help: "Agents the node holds, by profile, backend and activity: active, idle, unused or stopped.",
		Type: metrics.Gauge, Labels: []string{"profile", "backend", "activity"}, Samples: c.samples()}
}

func taskGauges(ts []apitypes.TaskJSON) []metrics.Family {
	byStatus, waiting, stalled := counts{}, counts{}, 0.0
	for _, t := range ts {
		byStatus.add(t.Folder, string(t.Status))
		if kind, ok := t.WaitingKind(); ok && t.Folder == task.FolderOpen {
			waiting.add(string(kind))
		}
		if t.Stalled {
			stalled++
		}
	}
	return []metrics.Family{
		{Name: "pao_tasks", Help: "Tasks by folder and status.", Type: metrics.Gauge,
			Labels: []string{"folder", "status"}, Samples: byStatus.samples()},
		{Name: "pao_tasks_waiting", Help: "Open tasks dispatch has noted a reason to wait for, by kind of reason.", Type: metrics.Gauge,
			Labels: []string{"reason"}, Samples: waiting.samples()},
		{Name: "pao_tasks_stalled", Help: "Tasks whose agent has gone quiet.", Type: metrics.Gauge,
			Samples: []metrics.Sample{{Value: stalled}}},
	}
}

func budgetGauges(bs []apitypes.BudgetJSON) []metrics.Family {
	state := metrics.Family{Name: "pao_budget_state", Help: "Each account's budget state: 1 for the state it is in, 0 for the others.",
		Type: metrics.Gauge, Labels: []string{"account", "state"}}
	headroom := metrics.Family{Name: "pao_budget_headroom", Help: "Whether work may be dispatched to an agent on the account: 1 or 0.",
		Type: metrics.Gauge, Labels: []string{"account"}}
	left := metrics.Family{Name: "pao_budget_window_left_ratio", Help: "The share of an account's limit window left, from 0 to 1, as last known.",
		Type: metrics.Gauge, Labels: []string{"account", "window"}}
	for _, b := range bs {
		for _, st := range budgetStates {
			state.Samples = append(state.Samples, metrics.Sample{Labels: []string{b.Account, st}, Value: metrics.Bool(b.State == st)})
		}
		headroom.Samples = append(headroom.Samples, metrics.Sample{Labels: []string{b.Account}, Value: metrics.Bool(b.Headroom)})
		if b.Week != nil {
			left.Samples = append(left.Samples, metrics.Sample{Labels: []string{b.Account, "week"}, Value: b.Week.Left / 100})
		}
		if b.FiveHour != nil {
			left.Samples = append(left.Samples, metrics.Sample{Labels: []string{b.Account, "five_hour"}, Value: b.FiveHour.Left / 100})
		}
	}
	return []metrics.Family{state, headroom, left}
}
