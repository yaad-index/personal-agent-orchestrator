package prompt

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// ErrNoSuchQuestion means an answer named a prompt question that is not
// waiting.
var ErrNoSuchQuestion = errors.New("no such prompt question")

// ErrChanged means the pane no longer showed the menu the operator answered,
// so nothing was sent (ADR-0067 point 6).
var ErrChanged = errors.New("the prompt changed since it was asked, so nothing was sent")

// ErrNoOption means an answer chose an option the question does not offer.
var ErrNoOption = errors.New("no such option")

// Choice is the operator's answer to a menu: one of its options, or to leave
// the agent as it is, or to stop it.
type Choice struct {
	// Option is the chosen option's index; meaningful only when neither Leave
	// nor Stop is set.
	Option int
	Leave  bool
	Stop   bool
}

// ParseChoice reads an answer as the operator types it: an option's number
// from 1, "leave" or "stop".
func ParseChoice(s string) (Choice, bool) {
	switch s {
	case "leave":
		return Choice{Leave: true}, true
	case "stop":
		return Choice{Stop: true}, true
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > maxOptions {
		return Choice{}, false
	}
	return Choice{Option: n - 1}, true
}

// Question is a menu an agent's backend waits on, put to the operator.
type Question struct {
	Agent string
	// Excerpt is the pane as the operator is shown it, raw.
	Excerpt string
	// Menu is what was read from the pane; Parsed is false when no one menu
	// could be read, and only leave and stop are offered.
	Menu   Menu
	Parsed bool
	// Apply carries out a choice: it re-checks the pane and sends the chosen
	// option's keys, or leaves or stops the agent. Its error is the answer's.
	Apply func(ctx context.Context, c Choice) error
}

// Waiting is a prompt question waiting for its answer.
type Waiting struct {
	ID    string
	Agent string
	Text  string
	Asked time.Time
}

type entry struct {
	q       Question
	waiting Waiting
	done    chan error
	// answering is set while an answer is carried out; the question stays
	// waiting until it has been.
	answering bool
}

// Pending puts prompt questions to the operator through the same notifier as
// the gate's, and holds them until answered.
type Pending struct {
	notify gate.Notifier

	mu      sync.Mutex
	node    string
	seq     int
	waiting map[string]*entry
	now     func() time.Time
	settled func(agent string)
}

// NewPending returns a Pending that announces through notify.
func NewPending(notify gate.Notifier) *Pending {
	return &Pending{notify: notify, waiting: make(map[string]*entry), now: time.Now}
}

// SetNode prefixes question ids with the node's id.
func (p *Pending) SetNode(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.node = id
}

// OnSettled has settled told of each question's agent as the question stops
// waiting, however it ends, before it leaves List.
func (p *Pending) OnSettled(settled func(agent string)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.settled = settled
}

// Ask puts q to the operator and waits until it is answered or ctx ends. It
// returns the answer's error: ErrChanged when the menu had gone.
func (p *Pending) Ask(ctx context.Context, q Question) error {
	p.mu.Lock()
	p.seq++
	id := fmt.Sprintf("p%d", p.seq)
	if p.node != "" {
		id = p.node + "." + id
	}
	text, actions := render(id, q)
	e := &entry{q: q, waiting: Waiting{ID: id, Agent: q.Agent, Text: text, Asked: p.now()}, done: make(chan error, 1)}
	p.waiting[id] = e
	settled := p.settled
	p.mu.Unlock()
	defer func() {
		if settled != nil {
			settled(q.Agent)
		}
		p.mu.Lock()
		delete(p.waiting, id)
		p.mu.Unlock()
	}()

	handle, err := p.notify.Announce(ctx, gate.Question{ID: id, Agent: q.Agent, Text: text, Actions: actions})
	if err != nil {
		if handle != "" {
			p.notify.Settled(handle, gate.OutcomeExpired)
		}
		return err
	}
	select {
	case err := <-e.done:
		outcome := "answered"
		if err != nil {
			outcome = "not sent: " + err.Error()
		}
		p.notify.Settled(handle, outcome)
		return err
	case <-ctx.Done():
		p.notify.Settled(handle, gate.OutcomeExpired)
		return ctx.Err()
	}
}

// Answer carries out the operator's choice on the question with the given id,
// and returns what came of it.
func (p *Pending) Answer(ctx context.Context, id string, c Choice) error {
	p.mu.Lock()
	e, ok := p.waiting[id]
	if !ok || e.answering {
		p.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrNoSuchQuestion, id)
	}
	if !c.Leave && !c.Stop && (!e.q.Parsed || c.Option < 0 || c.Option >= len(e.q.Menu.Options)) {
		p.mu.Unlock()
		return fmt.Errorf("%w: %s offers no option %d", ErrNoOption, id, c.Option+1)
	}
	e.answering = true
	p.mu.Unlock()
	err := e.q.Apply(ctx, c)
	e.done <- err
	return err
}

// List returns the questions waiting, oldest first.
func (p *Pending) List() []Waiting {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Waiting, 0, len(p.waiting))
	for _, e := range p.waiting {
		out = append(out, e.waiting)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Asked.Before(out[j].Asked) })
	return out
}

// render is the question's text and buttons: the raw excerpt as data, each
// option with the keys it would send, then leave and stop.
func render(id string, q Question) (string, []core.Action) {
	var b strings.Builder
	fmt.Fprintf(&b, "agent %q is waiting on a menu in its terminal:\n", q.Agent)
	for _, line := range strings.Split(q.Excerpt, "\n") {
		b.WriteString("> " + line + "\n")
	}
	var actions []core.Action
	if q.Parsed {
		b.WriteString("choose:\n")
		for i, o := range q.Menu.Options {
			keys := strings.Join(q.Menu.Keys(i), " ")
			fmt.Fprintf(&b, "  /pao choose %s %d   %s   (sends: %s)\n", id, i+1, o, keys)
			actions = append(actions, core.Action{Label: fmt.Sprintf("%d. %s (%s)", i+1, clipLabel(o), keys), Command: fmt.Sprintf("/pao choose %s %d", id, i+1)})
		}
	} else {
		b.WriteString("no one menu could be read from it, so no option is offered\n")
	}
	fmt.Fprintf(&b, "  /pao choose %s leave   (send nothing)\n  /pao choose %s stop   (stop the agent)", id, id)
	actions = append(actions,
		core.Action{Label: "LEAVE IT", Command: "/pao choose " + id + " leave"},
		core.Action{Label: "STOP", Command: "/pao choose " + id + " stop"})
	return b.String(), actions
}

func clipLabel(s string) string {
	if r := []rune(s); len(r) > 32 {
		return string(r[:31]) + "…"
	}
	return s
}
