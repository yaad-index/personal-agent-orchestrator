package gate

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// ErrNoSuchQuestion means an answer named a question that is not waiting (it
// was already answered, or it timed out).
var ErrNoSuchQuestion = errors.New("no such pending question")

// Question is a gate question as it is put to the operator.
type Question struct {
	ID string
	// Agent is the agent whose call raised the question.
	Agent string
	Text  string
	// Actions are the answers the operator may give, each with the typed command
	// it stands for (ADR-0027 point 1).
	Actions []core.Action
	// Binaries are the programs an "always" may remember more widely than
	// exactly (ADR-0091); none when it may not.
	Binaries []string
}

// Outcomes a settled question is closed with (ADR-0027 point 6).
const (
	OutcomeAllowed    = "allowed"
	OutcomeRemembered = "allowed and remembered"
	OutcomeDenied     = "denied"
	OutcomeExpired    = "expired"
)

// Notifier puts questions to the operator. Settled is told when a question
// announced under handle is no longer waiting, so what showed its actions can
// close them; it must not block the decision.
type Notifier interface {
	Announce(ctx context.Context, q Question) (handle string, err error)
	Settled(handle, outcome string)
}

// NotifyFunc is a Notifier that announces only the question's text and has
// nothing to close.
type NotifyFunc func(ctx context.Context, text string) error

// Announce sends the question's text.
func (f NotifyFunc) Announce(ctx context.Context, q Question) (string, error) {
	return "", f(ctx, q.Text)
}

// Settled does nothing.
func (NotifyFunc) Settled(string, string) {}

// Pending is the Asker that puts a question to the operator through a Notifier
// and waits for an answer to arrive by id. The operator answers over whatever
// front they use: a typed command, or a button that stands for one.
type Pending struct {
	notify Notifier

	mu      sync.Mutex
	node    string
	seq     int
	waiting map[string]chan Answer
	// asked are the waiting questions themselves, for a surface that lists
	// them rather than being told of each as it is asked.
	asked   map[string]Waiting
	now     func() time.Time
	settled func(agent string)
}

// Waiting is a question waiting for its answer, and when it was asked.
type Waiting struct {
	Question
	Tool  string
	Asked time.Time
}

var _ Asker = (*Pending)(nil)

// NewPending returns a Pending that announces questions through notify.
func NewPending(notify Notifier) *Pending {
	return &Pending{notify: notify, waiting: make(map[string]chan Answer), asked: make(map[string]Waiting), now: time.Now}
}

// SetNode makes the questions asked from now on carry this node's id, "<node>.q3"
// (ADR-0017, G2), so an answer that reaches the master can be sent to the node that
// asked. Without it, as on a node that is not in a mesh, an id is "q3".
func (p *Pending) SetNode(id string) {
	p.mu.Lock()
	p.node = id
	p.mu.Unlock()
}

// Node returns the node id the questions carry, or "" when they carry none.
func (p *Pending) Node() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.node
}

// OnSettled has settled told of each question's agent as the question stops
// waiting, however it ends: as it is answered, before it leaves List, and
// again once its asker has the answer or gives up. settled must not call back
// into p.
func (p *Pending) OnSettled(settled func(agent string)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.settled = settled
}

// Ask announces the question and blocks until it is answered, ctx ends, or the
// notification cannot be sent. The text names the agent and the action, and how
// to answer.
func (p *Pending) Ask(ctx context.Context, req Request, canonicalInput string) (Answer, error) {
	p.mu.Lock()
	p.seq++
	id := fmt.Sprintf("q%d", p.seq)
	if p.node != "" {
		id = p.node + "." + id
	}
	ch := make(chan Answer, 1)
	p.waiting[id] = ch
	settled := p.settled
	p.mu.Unlock()
	defer func() {
		if settled != nil {
			settled(req.Agent)
		}
		p.mu.Lock()
		delete(p.waiting, id)
		delete(p.asked, id)
		p.mu.Unlock()
	}()

	note := ""
	if req.Note != "" {
		note = "\n" + clip(req.Note, 500)
	}
	if req.Attached != "" {
		note += "\nit carries, quoted as data:\n" + quoteLines(clip(req.Attached, MaxAttached))
	}
	answer := fmt.Sprintf("answer:  /pao allow %s   |   /pao always %s  (allow and remember)   |   /pao deny %s [reason]", id, id, id)
	actions := []core.Action{
		{Label: "ALLOW", Command: "/pao allow " + id},
		{Label: "ALWAYS", Command: "/pao always " + id},
		{Label: "DENY", Command: "/pao deny " + id},
	}
	if len(req.Binaries) > 0 {
		// "always" alone remembers exactly this; a wider scope is named
		// with what it covers (ADR-0091).
		bins := clip(strings.Join(req.Binaries, ", "), 40)
		answer = fmt.Sprintf("answer:  /pao allow %s   |   /pao always %s  (allow and remember exactly this)   |   /pao always %s any  (remember %s with any arguments)   |   /pao deny %s [reason]",
			id, id, id, bins, id)
		actions = []core.Action{
			{Label: "ALLOW", Command: "/pao allow " + id},
			{Label: "ALWAYS", Command: "/pao always " + id},
			{Label: "ALWAYS: " + bins + ", ANY ARGS", Command: "/pao always " + id + " any"},
			{Label: "DENY", Command: "/pao deny " + id},
		}
	}
	what := "wants to run"
	if req.Once {
		// answered for this once alone: an upstream's form (ADR-0103), or a
		// red action (ADR-0105)
		answer = fmt.Sprintf("answer:  /pao allow %s  (this once)   |   /pao deny %s [reason]", id, id)
		actions = []core.Action{
			{Label: "ALLOW ONCE", Command: "/pao allow " + id},
			{Label: "DENY", Command: "/pao deny " + id},
		}
	}
	if req.Called {
		what = "has called"
	}
	// what allowing it does, in the operator's words, above the action
	// (ADR-0114 point 5)
	described := ""
	for _, d := range req.Described {
		described += clip(d, 300) + "\n"
	}
	q := Question{
		ID:       id,
		Agent:    req.Agent,
		Text:     fmt.Sprintf("%sagent %q %s %s: %s%s\n%s", described, req.Agent, what, req.Tool, clip(canonicalInput, 1000), note, answer),
		Actions:  actions,
		Binaries: req.Binaries,
	}
	p.mu.Lock()
	if _, open := p.waiting[id]; open {
		p.asked[id] = Waiting{Question: q, Tool: req.Tool, Asked: p.now()}
	}
	p.mu.Unlock()
	handle, err := p.notify.Announce(ctx, q)
	if err != nil {
		if handle != "" {
			p.notify.Settled(handle, OutcomeExpired)
		}
		return Answer{}, err
	}

	select {
	case ans := <-ch:
		if req.Once {
			// "always" on a question asked for this once allows it once
			ans.Remember, ans.Scope = false, ScopeExact
		}
		p.notify.Settled(handle, outcome(ans))
		return ans, nil
	case <-ctx.Done():
		p.notify.Settled(handle, OutcomeExpired)
		return Answer{}, ctx.Err()
	}
}

func outcome(a Answer) string {
	switch {
	case a.Allow && a.Remember:
		return OutcomeRemembered
	case a.Allow:
		return OutcomeAllowed
	}
	return OutcomeDenied
}

// Answer delivers the operator's answer to the question with the given id, in the
// form it was asked: another node's question is not found here.
func (p *Pending) Answer(id string, ans Answer) error {
	p.mu.Lock()
	ch, ok := p.waiting[id]
	if ok {
		if w, asked := p.asked[id]; asked && p.settled != nil {
			p.settled(w.Agent)
		}
		delete(p.waiting, id)
		delete(p.asked, id)
	}
	p.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %s", ErrNoSuchQuestion, id)
	}
	ch <- ans // buffered; the waiter may already have given up, which is harmless
	return nil
}

// List returns the questions waiting for an answer, oldest first.
func (p *Pending) List() []Waiting {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Waiting, 0, len(p.asked))
	for _, w := range p.asked {
		out = append(out, w)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Asked.Equal(out[j].Asked) {
			return out[i].Asked.Before(out[j].Asked)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Waiting returns how many questions are waiting for an answer.
func (p *Pending) Waiting() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.waiting)
}

// MaxAttached is how much of what an action carries, a script's text, a
// question shows.
const MaxAttached = 2000

// quoteLines marks each line of s as quoted.
func quoteLines(s string) string {
	return "> " + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n> ")
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}
