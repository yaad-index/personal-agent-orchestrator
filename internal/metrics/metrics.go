// Package metrics holds pao's operational metrics (ADR-0156) and writes them in
// the Prometheus text exposition format. It depends on nothing but the
// standard library.
//
// There are two kinds. An event counter counts what happened since this run
// of pao started: the package-level counters below, incremented where the
// event happens. A gauge is read from the state pao already keeps, when the
// metrics are asked for: its family is built by the caller at that moment.
//
// A label value is always from a bounded set: a status, a reason kind, an
// account, profile or backend name from the node's configuration. Never a
// task id, an agent name, a host, a secret's name or a value.
package metrics

import (
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Type is a family's metric type.
type Type string

// The metric types pao exposes.
const (
	Counter Type = "counter"
	Gauge   Type = "gauge"
)

// Sample is one value of a family, with its label values in the family's
// label order.
type Sample struct {
	Labels []string
	Value  float64
}

// Family is one metric name, its help text and its samples.
type Family struct {
	Name   string
	Help   string
	Type   Type
	Labels []string
	// Samples are written in the order given.
	Samples []Sample
}

// CounterVec is an event counter with labels. It is safe for concurrent use.
type CounterVec struct {
	name   string
	help   string
	labels []string

	mu     sync.Mutex
	values map[string]float64
}

// NewCounter returns a counter named name, with the given label names. A
// counter without labels starts with its one sample at zero.
func NewCounter(name, help string, labels ...string) *CounterVec {
	c := &CounterVec{name: name, help: help, labels: labels, values: map[string]float64{}}
	if len(labels) == 0 {
		c.values[key(nil)] = 0
	}
	return c
}

// Seed makes each of these label values a sample from the start, at zero
// unless it has already counted. A counter's first sample gives a scraper no
// baseline, so increase() over it misses the first event; a label from a
// fixed set is seeded where the set is defined. Seed takes the values of a
// counter with exactly one label.
func (c *CounterVec) Seed(values ...string) {
	if len(c.labels) != 1 {
		return
	}
	c.mu.Lock()
	for _, v := range values {
		if _, ok := c.values[key([]string{v})]; !ok {
			c.values[key([]string{v})] = 0
		}
	}
	c.mu.Unlock()
}

// key joins label values with a separator no label value carries.
func key(values []string) string { return strings.Join(values, "\x00") }

// Inc adds one to the sample with these label values.
func (c *CounterVec) Inc(values ...string) { c.Add(1, values...) }

// Add adds n to the sample with these label values. A wrong number of values,
// or a negative n, is a bug in the caller and is ignored rather than allowed
// to break the exposition.
func (c *CounterVec) Add(n float64, values ...string) {
	if len(values) != len(c.labels) || n < 0 {
		return
	}
	c.mu.Lock()
	c.values[key(values)] += n
	c.mu.Unlock()
}

// Value is the sample with these label values; zero if it was never counted.
func (c *CounterVec) Value(values ...string) float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.values[key(values)]
}

// Family is the counter's samples now, ordered by their label values.
func (c *CounterVec) Family() Family {
	c.mu.Lock()
	keys := make([]string, 0, len(c.values))
	for k := range c.values {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	f := Family{Name: c.name, Help: c.help, Type: Counter, Labels: c.labels}
	for _, k := range keys {
		var values []string
		if len(c.labels) > 0 {
			values = strings.Split(k, "\x00")
		}
		f.Samples = append(f.Samples, Sample{Labels: values, Value: c.values[k]})
	}
	c.mu.Unlock()
	return f
}

// The event counters. Their names and labels are documented in
// docs/metrics.md.
var (
	// TaskTransitions counts tasks entering a status, a new task included.
	TaskTransitions = NewCounter("pao_task_transitions_total",
		"Tasks that entered a status, since pao started.", "status")
	// DispatchOutcomes counts what dispatch did with an open task: assigned
	// it to a running or stopped agent that carries its tags, started a
	// one-off for it, or failed to start one.
	DispatchOutcomes = NewCounter("pao_dispatch_total",
		"Dispatch outcomes: assigned to an agent, one-off started, one-off failed to start.", "outcome")
	// DispatchWaits counts new waits: a task starting to wait, or waiting for
	// a new reason.
	DispatchWaits = NewCounter("pao_dispatch_waits_total",
		"Times an open task started to wait, or waited for a new reason, by kind of reason.", "reason")
	// BudgetEvents counts reads of an account's figure that failed, for a
	// reason that passes or not, and usage or rate limits its agents met.
	BudgetEvents = NewCounter("pao_budget_events_total",
		"Budget events by account: read_failed, read_retrying (a failure that passes, such as a rate limit on the read), limit_reached.", "account", "event")
	// AgentLifecycle counts agents spawned, started, stopped and removed.
	AgentLifecycle = NewCounter("pao_agent_lifecycle_total",
		"Agent lifecycle transitions: spawned, started, stopped, removed.", "event", "profile", "account", "backend")
	// EgressRequests counts what agents asked of the egress proxy: each
	// CONNECT and each plain HTTP request.
	EgressRequests = NewCounter("pao_egress_requests_total",
		"Requests agents made of the egress proxy: each CONNECT and each plain HTTP request.")
	// EgressRefused counts what the egress proxy refused: a destination it
	// blocks, or a placeholder sent where it may not be filled.
	EgressRefused = NewCounter("pao_egress_refused_total",
		"Requests the egress proxy refused, by reason: host (a blocked destination), placeholder.", "reason")
	// EgressSubstitutions counts secrets filled into an agent's request. It
	// counts; it never names the secret.
	EgressSubstitutions = NewCounter("pao_egress_secret_substitutions_total",
		"Secrets the egress proxy filled into agents' requests.")
)

// Events are the event counters' families now.
func Events() []Family {
	cs := []*CounterVec{TaskTransitions, DispatchOutcomes, DispatchWaits, BudgetEvents, AgentLifecycle, EgressRequests, EgressRefused, EgressSubstitutions}
	out := make([]Family, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Family())
	}
	return out
}

// ContentType is the exposition format's media type.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// Write writes fams in the Prometheus text exposition format (version 0.0.4),
// in the order given. A family with no samples is written with its HELP and
// TYPE lines only, so a scraper sees it exists.
func Write(w io.Writer, fams []Family) error {
	var b strings.Builder
	for _, f := range fams {
		b.WriteString("# HELP " + f.Name + " " + escapeHelp(f.Help) + "\n")
		b.WriteString("# TYPE " + f.Name + " " + string(f.Type) + "\n")
		for _, s := range f.Samples {
			b.WriteString(f.Name)
			if len(f.Labels) > 0 {
				b.WriteByte('{')
				for i, l := range f.Labels {
					if i > 0 {
						b.WriteByte(',')
					}
					v := ""
					if i < len(s.Labels) {
						v = s.Labels[i]
					}
					b.WriteString(l + `="` + escapeLabel(v) + `"`)
				}
				b.WriteByte('}')
			}
			b.WriteString(" " + formatValue(s.Value) + "\n")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func escapeHelp(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(s)
}

func escapeLabel(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`).Replace(s)
}

func formatValue(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	case math.IsNaN(v):
		return "NaN"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// Bool is 1 for true and 0 for false, a gauge's value for a yes or no.
func Bool(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
