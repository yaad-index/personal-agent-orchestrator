// Package control is the node's control plane (ADR-0007): it owns agent
// lifecycle through the terminal driver. This file covers bringing an agent up,
// delivering input to it, and taking it down; context watch and liveness
// arrive with the milestones that read the backend's own signals.
package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
)

// Terminal is the terminal driver the control plane runs agents through. The
// tmux driver implements it (ADR-0002).
type Terminal interface {
	NewSession(ctx context.Context, agent, dir, command string, env []string) error
	HasSession(ctx context.Context, agent string) (bool, error)
	KillSession(ctx context.Context, agent string) error
	Capture(ctx context.Context, agent string) (string, error)
	Paste(ctx context.Context, agent, text string) error
	// SendKeys sends terminal keys, such as "Down" or "Enter", to the agent's
	// pane.
	SendKeys(ctx context.Context, agent string, keys ...string) error
}

// Prompt is a question an agent's backend may stop at while it starts, and the
// keys that answer it.
type Prompt struct {
	About   string
	Pattern *regexp.Regexp
	Keys    []string
	// Tries is how many times the keys may be sent while the question stays
	// shown; zero means once. A backend may draw a question before it takes
	// keys, so a key can be lost; a question whose pattern names the state its
	// keys apply in can safely be answered again.
	Tries int
}

// DefaultSettle is how long a question must have been shown before it is
// answered, and before it is answered again.
const DefaultSettle = time.Second

// ReadinessError reports that an agent did not reach readiness in time. Its
// Error text never carries the pane: the raw pane is for the operator alone
// (ADR-0007 point 2), reached only through Pane, so it cannot leak into a log
// line, a routed message or a reply by way of the error string.
type ReadinessError struct {
	Agent   string
	Timeout time.Duration
	pane    string
}

func (e *ReadinessError) Error() string {
	return fmt.Sprintf("agent %q not ready after %s", e.Agent, e.Timeout)
}

// Pane returns the raw terminal pane captured when readiness timed out.
func (e *ReadinessError) Pane() string { return e.pane }

// Plane implements core.Launcher and core.Deliverer over a Terminal.
type Plane struct {
	term  Terminal
	ready func(core.Profile) bool
	poll  time.Duration
	env   func(agent string) []string
	// command builds the shell command that starts an agent and the
	// environment entries it adds; nil runs the profile's own command.
	command func(core.Profile) (string, []string, error)
	// onStop is called when an agent's session is known to be over.
	onStop func(agent string)
	// prompts are the start-up questions to answer for an agent; nil answers none.
	prompts func(core.Profile) []Prompt
	// settle is how long a question must be shown before it is answered.
	settle time.Duration
	// glyphs are the glyphs that start an agent's idle input line, as its
	// backend's adapter declares them; nil reads none.
	glyphs func(core.Profile) []string
	// ask puts a menu no prompt answers to the operator; nil leaves it.
	ask func(ctx context.Context, q prompt.Question) error
	// clock tells the time start-up questions are timed by.
	clock func() time.Time
	// prefix is the node's message prefix, for an agent whose profile sets
	// none (ADR-0058 point 10).
	prefix string

	// held are the agents whose deliveries are held while they compact
	// (ADR-0069 point 4), each with what was delivered meanwhile, in order.
	heldMu sync.Mutex
	held   map[string][]heldMessage
}

// heldMessage is a delivery made while its agent was held.
type heldMessage struct {
	prof core.Profile
	m    core.Message
}

// WithReady checks the backend prerequisite alongside the launch prompt
// and again before each message paste. A running pane can lose its gate.
func WithReady(f func(core.Profile) bool) Option { return func(p *Plane) { p.ready = f } }

// WithInputGlyphs sets the glyphs that start an agent's idle input line, by
// which the plane reads it as ready for input: those its backend's adapter
// declares. Unset, an agent is ready only by its ready pattern or a boxed ">".
func WithInputGlyphs(f func(core.Profile) []string) Option {
	return func(p *Plane) { p.glyphs = f }
}

// inputGlyphs are the glyphs that start prof's idle input line.
func (p *Plane) inputGlyphs(prof core.Profile) []string {
	if p.glyphs == nil {
		return nil
	}
	return p.glyphs(prof)
}

// WithSettle sets how long a start-up question must have been shown before it
// is answered, and before an answer that did not take is sent again.
func WithSettle(d time.Duration) Option { return func(p *Plane) { p.settle = d } }

// WithAsk sets how a menu no start-up prompt answers is put to the operator
// (ADR-0067 point 3): ask returns once the question is answered, with the
// answer's error, or once ctx ends.
func WithAsk(ask func(ctx context.Context, q prompt.Question) error) Option {
	return func(p *Plane) { p.ask = ask }
}

// WithPrompts sets the start-up questions the plane answers for an agent while
// waiting for it to be ready. Each is answered at most once per start: one that
// comes back is left, and the start times out as any other that is not ready.
func WithPrompts(f func(core.Profile) []Prompt) Option { return func(p *Plane) { p.prompts = f } }

// WithMessagePrefix sets how a message an agent reads carries its sender when
// the agent's profile does not say: core.PrefixOff, the default, PrefixName or
// PrefixChannel.
func WithMessagePrefix(prefix string) Option { return func(p *Plane) { p.prefix = prefix } }

// Option configures a Plane.
type Option func(*Plane)

// WithPollInterval sets how often startup checks the pane for readiness.
func WithPollInterval(d time.Duration) Option { return func(p *Plane) { p.poll = d } }

// WithEnv sets the environment (KEY=value entries) every agent is started with;
// f is called with the agent's name. It is how an agent learns who it is and
// where its node's gate is.
func WithEnv(f func(agent string) []string) Option { return func(p *Plane) { p.env = f } }

// WithCommand sets the function that builds, from an agent's profile, the shell
// command it is started with and the environment entries (KEY=value) it gets
// besides those of WithEnv. It is how a backend adapter adds what it owns
// (ADR-0025 point 2). An error starts nothing.
func WithCommand(f func(core.Profile) (string, []string, error)) Option {
	return func(p *Plane) { p.command = f }
}

// WithOnStop sets a function called with an agent's name once its session is
// ended by Kill or confirmed absent by ReleaseIfGone. It is how what
// is tied to a live session (an agent's credential) ends with it.
func WithOnStop(f func(agent string)) Option { return func(p *Plane) { p.onStop = f } }

// New returns a Plane.
func New(term Terminal, opts ...Option) *Plane {
	p := &Plane{term: term, poll: 500 * time.Millisecond, settle: DefaultSettle, clock: time.Now}
	for _, o := range opts {
		o(p)
	}
	return p
}

var (
	_ core.Launcher  = (*Plane)(nil)
	_ core.Deliverer = (*Plane)(nil)
)

// Launch runs the profile's startup procedure and returns once the pane rests
// at an input prompt, recognized by its shape and not by banner wording, or
// matches the profile's ready pattern if it has one. If the agent's session already exists (an
// earlier launch that timed out) it is not started a second time; readiness is
// checked again. A session that does not become ready is left running for the
// operator to inspect, not killed: removing an agent is always explicit
// (ADR-0007 point 5).
func (p *Plane) Launch(ctx context.Context, prof core.Profile) error {
	// The ready pattern is optional and only an extra way to be ready: the
	// agent is ready once its pane rests at an input prompt, by shape (ADR-0067).
	var ready *regexp.Regexp
	var err error
	if prof.Startup.ReadyPattern != "" {
		if ready, err = regexp.Compile(prof.Startup.ReadyPattern); err != nil {
			return fmt.Errorf("startup.ready_pattern: %w", err)
		}
	}
	var blocking *regexp.Regexp
	if prof.Blocking != "" && p.ask != nil {
		if blocking, err = regexp.Compile(prof.Blocking); err != nil {
			return fmt.Errorf("blocking: %w", err)
		}
	}

	exists, err := p.term.HasSession(ctx, prof.Name)
	if err != nil {
		return err
	}
	if !exists {
		command := prof.Startup.Command
		var extra []string
		if p.command != nil {
			if command, extra, err = p.command(prof); err != nil {
				return fmt.Errorf("agent %q: %w", prof.Name, err)
			}
		}
		var env []string
		if p.env != nil {
			env = p.env(prof.Name)
		}
		env = append(env, extra...)
		if err := p.term.NewSession(ctx, prof.Name, prof.Workdir, command, env); err != nil {
			return err
		}
	}

	var prompts []Prompt
	if p.prompts != nil {
		prompts = p.prompts(prof)
	}
	// For each question: how often it was answered, since when it has been
	// shown without a break, and when it was last answered.
	answered := make([]int, len(prompts))
	shown := make([]time.Time, len(prompts))
	last := make([]time.Time, len(prompts))
	deadline := time.Now().Add(prof.Startup.ReadyTimeout)

	// A menu no prompt answers, asked of the operator: one question at a time,
	// and the same menu not asked again unless its answer found it gone. The
	// question expires when Launch returns.
	askCtx, cancelAsk := context.WithCancel(ctx)
	defer cancelAsk()
	answers := make(chan error, 1)
	var (
		asking       bool
		asked        *prompt.Menu
		askedParsed  bool
		blockedSince time.Time
		stopped      atomic.Bool
	)
	// once the operator chose to stop it, Launch returns only after the stop
	// is done, which the question's return tells
	stoppedErr := func() error {
		if asking {
			select {
			case <-answers:
			case <-ctx.Done():
			}
		}
		return fmt.Errorf("agent %q: the operator stopped it while it waited on a menu", prof.Name)
	}
	glyphs := p.inputGlyphs(prof)
	var before string
	for {
		if stopped.Load() {
			return stoppedErr()
		}
		pane, err := p.term.Capture(ctx, prof.Name)
		if err != nil {
			if stopped.Load() {
				return stoppedErr()
			}
			return err
		}
		// at its input prompt and not still drawing: the pane is the same as at
		// the last look
		atInput := pane == before && prompt.AtInput(pane, glyphs)
		before = pane
		if (atInput || (ready != nil && ready.MatchString(pane))) && (p.ready == nil || p.ready(prof)) {
			return nil
		}
		now := p.clock()
		for i, q := range prompts {
			if !q.Pattern.MatchString(pane) {
				shown[i] = time.Time{}
				continue
			}
			if shown[i].IsZero() {
				shown[i] = now
			}
			tries := max(q.Tries, 1)
			// Answered only once it has been shown a while, so its keys reach a
			// question that takes them; again only a while after an answer that
			// left it shown.
			if answered[i] >= tries || now.Sub(shown[i]) < p.settle || (answered[i] > 0 && now.Sub(last[i]) < p.settle) {
				continue
			}
			answered[i]++
			last[i] = now
			slog.Info("answering a start-up question", "agent", prof.Name, "question", q.About, "try", answered[i])
			if err := p.term.SendKeys(ctx, prof.Name, q.Keys...); err != nil {
				return fmt.Errorf("agent %q: answering %q: %w", prof.Name, q.About, err)
			}
		}
		if blocking != nil {
			known := false
			for _, q := range prompts {
				known = known || q.Pattern.MatchString(pane)
			}
			if !known && blocking.MatchString(pane) {
				if blockedSince.IsZero() {
					blockedSince = now
				}
				m, parsed := prompt.Parse(pane)
				fresh := asked == nil || askedParsed != parsed || !asked.Same(m)
				if !asking && fresh && now.Sub(blockedSince) >= p.settle {
					asking, asked, askedParsed = true, &m, parsed
					q := p.question(prof, blocking, pane, m, parsed, func(ctx context.Context) error {
						stopped.Store(true)
						return p.Kill(ctx, prof)
					})
					slog.Info("asking the operator about a menu no prompt answers", "agent", prof.Name, "options", len(m.Options))
					go func() { answers <- p.ask(askCtx, q) }()
				}
			} else {
				blockedSince = time.Time{}
			}
			select {
			case err := <-answers:
				asking = false
				if errors.Is(err, prompt.ErrChanged) {
					asked = nil
				}
			default:
			}
		}
		if !time.Now().Before(deadline) {
			return &ReadinessError{Agent: prof.Name, Timeout: prof.Startup.ReadyTimeout, pane: pane}
		}
		select {
		case <-time.After(p.poll):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Deliver pastes the message into the agent's terminal, with its sender before
// it as the agent's profile, or else the node, sets (ADR-0058 point 10). While
// the agent is held, the message is kept and pasted, in the order it came,
// once the hold is released.
func (p *Plane) Deliver(ctx context.Context, prof core.Profile, m core.Message) error {
	p.heldMu.Lock()
	if q, ok := p.held[prof.Name]; ok {
		p.held[prof.Name] = append(q, heldMessage{prof: prof, m: m})
		p.heldMu.Unlock()
		return nil
	}
	p.heldMu.Unlock()
	return p.paste(ctx, prof, m)
}

func (p *Plane) paste(ctx context.Context, prof core.Profile, m core.Message) error {
	// Check here so a hold cannot carry stale readiness through compaction.
	// The backend checks its own state without waiting for an idle prompt.
	if p.ready != nil && !p.ready(prof) {
		return fmt.Errorf("agent %q failed its backend readiness check before delivery", prof.Name)
	}
	prefix := prof.MessagePrefix
	if prefix == "" {
		prefix = p.prefix
	}
	return p.term.Paste(ctx, prof.Name, m.LineWith(prefix))
}

// Hold holds every delivery to agent, so nothing is typed into a session that
// is compacting (ADR-0069 point 4), until release is called. Messages
// delivered meanwhile are pasted on release, in the order they came, and the
// hold lasts until they all are, so none overtakes another. A hold on an agent
// already held is not taken again; its release does nothing.
func (p *Plane) Hold(agent string) (release func()) {
	p.heldMu.Lock()
	defer p.heldMu.Unlock()
	if _, ok := p.held[agent]; ok {
		return func() {}
	}
	if p.held == nil {
		p.held = make(map[string][]heldMessage)
	}
	p.held[agent] = []heldMessage{}
	var once sync.Once
	return func() { once.Do(func() { p.flush(agent) }) }
}

// heldPasteTimeout bounds each paste of a held message, which has no caller
// left to bound it.
const heldPasteTimeout = 30 * time.Second

// flush pastes what was held for agent, one at a time, then lifts the hold.
func (p *Plane) flush(agent string) {
	for {
		p.heldMu.Lock()
		q := p.held[agent]
		if len(q) == 0 {
			delete(p.held, agent)
			p.heldMu.Unlock()
			return
		}
		next := q[0]
		p.held[agent] = q[1:]
		p.heldMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), heldPasteTimeout)
		if err := p.paste(ctx, next.prof, next.m); err != nil {
			slog.Warn("could not deliver a message held while its agent compacted", "agent", agent, "error", err)
		}
		cancel()
	}
}

// Type pastes text into agent's session and submits it, past any hold: it is
// how pao sends its own command into a session it holds (ADR-0069 point 4).
func (p *Plane) Type(ctx context.Context, agent, text string) error {
	return p.term.Paste(ctx, agent, text)
}

// Pane returns what agent's terminal shows now.
func (p *Plane) Pane(ctx context.Context, agent string) (string, error) {
	return p.term.Capture(ctx, agent)
}

// Kill ends the agent's session. It is an explicit act, never automatic
// (ADR-0007 point 5). Killing an agent that has no session is not an error.
func (p *Plane) Kill(ctx context.Context, prof core.Profile) error {
	exists, err := p.term.HasSession(ctx, prof.Name)
	if err != nil {
		return err
	}
	if exists {
		if err := p.term.KillSession(ctx, prof.Name); err != nil {
			return err
		}
	}
	if p.onStop != nil {
		p.onStop(prof.Name)
	}
	return nil
}

// ReleaseIfGone releases resources left by a failed launch only when
// the terminal confirms there is no session. It never kills a pane.
func (p *Plane) ReleaseIfGone(ctx context.Context, agent string) bool {
	if !p.Gone(ctx, agent) {
		return false
	}
	if p.onStop != nil {
		p.onStop(agent)
	}
	return true
}

// Gone reports whether the agent is known to have no session: an error
// counts as not gone, so a question that cannot be answered takes nothing
// away from an agent that may still be working.
func (p *Plane) Gone(ctx context.Context, agent string) bool {
	ok, err := p.term.HasSession(ctx, agent)
	return err == nil && !ok
}

// Alive reports whether the agent has a session. An error counts as not alive:
// it is asked to decide whether something may be trusted, and a question that
// cannot be answered is not a yes.
func (p *Plane) Alive(ctx context.Context, agent string) bool {
	ok, err := p.term.HasSession(ctx, agent)
	return err == nil && ok
}

// Restart kills the agent's session and launches it again.
func (p *Plane) Restart(ctx context.Context, prof core.Profile) error {
	if err := p.Kill(ctx, prof); err != nil {
		return err
	}
	return p.Launch(ctx, prof)
}

// AsReadinessError extracts a *ReadinessError from err, for a caller that
// wants to show the operator the pane.
func AsReadinessError(err error) (*ReadinessError, bool) {
	var re *ReadinessError
	if errors.As(err, &re) {
		return re, true
	}
	return nil, false
}

// question is the operator's question about menu m on prof's pane. Its answer
// sends an option's keys only if the pane still shows m with its cursor in
// place (ADR-0067 point 6); stop is how the agent is stopped.
func (p *Plane) question(prof core.Profile, blocking *regexp.Regexp, pane string, m prompt.Menu, parsed bool, stop func(context.Context) error) prompt.Question {
	return prompt.Question{Agent: prof.Name, Excerpt: excerpt(pane), Menu: m, Parsed: parsed, Apply: func(ctx context.Context, c prompt.Choice) error {
		switch {
		case c.Leave:
			return nil
		case c.Stop:
			return stop(ctx)
		}
		pane, err := p.term.Capture(ctx, prof.Name)
		if err != nil {
			return err
		}
		now, ok := prompt.Parse(pane)
		if !blocking.MatchString(pane) || !ok || !now.Same(m) {
			return prompt.ErrChanged
		}
		keys := m.Keys(c.Option)
		slog.Info("answering a menu as the operator chose", "agent", prof.Name, "option", m.Options[c.Option], "keys", keys)
		return p.term.SendKeys(ctx, prof.Name, keys...)
	}}
}

// WatchMenus watches a running agent's pane for a menu while the agent seems
// stuck (ADR-0067 point 4), until ctx ends: every interval, if stalled says
// nothing has moved for a while and the pane matches the template's blocking
// pattern with one menu read from it, that menu is put to the operator. A menu
// is asked once while it stays shown; if it goes and comes back it is asked
// again. Unlike at start, a pane no menu can be read from is not asked about:
// a running agent's own input line is the likelier match. Nor is a menu with
// the agent's ready pattern below it: the agent went on past it, so it is an
// answered menu still on screen. stop is how the operator's stop is carried
// out.
func (p *Plane) WatchMenus(ctx context.Context, prof core.Profile, interval time.Duration, stalled func() bool, stop func(context.Context) error) {
	if prof.Blocking == "" || p.ask == nil {
		return
	}
	blocking, err := regexp.Compile(prof.Blocking)
	if err != nil {
		slog.Warn("a template's blocking pattern does not compile, so its menus are not watched", "agent", prof.Name, "error", err)
		return
	}
	var ready *regexp.Regexp
	if prof.Startup.ReadyPattern != "" {
		if ready, err = regexp.Compile(prof.Startup.ReadyPattern); err != nil {
			slog.Warn("a template's ready pattern does not compile, so its menus are not watched", "agent", prof.Name, "error", err)
			return
		}
	}
	glyphs := p.inputGlyphs(prof)
	answers := make(chan error, 1)
	var (
		asking bool
		asked  *prompt.Menu
	)
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case err := <-answers:
			asking = false
			if errors.Is(err, prompt.ErrChanged) {
				asked = nil
			}
			continue
		case <-tick.C:
		}
		if asking || !stalled() {
			continue
		}
		pane, err := p.term.Capture(ctx, prof.Name)
		if err != nil {
			continue
		}
		if !blocking.MatchString(pane) || readyBelow(pane, blocking, ready, glyphs) {
			asked = nil
			continue
		}
		m, ok := prompt.Parse(pane)
		if !ok || (asked != nil && asked.Same(m)) {
			continue
		}
		asking, asked = true, &m
		q := p.question(prof, blocking, pane, m, true, stop)
		slog.Info("asking the operator about a menu a running agent waits on", "agent", prof.Name, "options", len(m.Options))
		go func() { answers <- p.ask(ctx, q) }()
	}
}

// readyBelow reports whether ready matches, or an input prompt starting at one
// of glyphs shows, below the last line blocking matches: the agent drew its
// ready screen after the menu.
func readyBelow(pane string, blocking, ready *regexp.Regexp, glyphs []string) bool {
	at := blocking.FindAllStringIndex(pane, -1)
	if len(at) == 0 {
		return false
	}
	_, below, ok := strings.Cut(pane[at[len(at)-1][1]:], "\n")
	return ok && ((ready != nil && ready.MatchString(below)) || prompt.AtInput(below, glyphs))
}

// excerptLines is how much of the pane's foot a menu question shows.
const excerptLines = 24

// excerpt is the foot of the pane, where a menu is, without trailing blank
// lines.
func excerpt(pane string) string {
	lines := strings.Split(strings.TrimRight(pane, " \n"), "\n")
	if len(lines) > excerptLines {
		lines = lines[len(lines)-excerptLines:]
	}
	return strings.Join(lines, "\n")
}
