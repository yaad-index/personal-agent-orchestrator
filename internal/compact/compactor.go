package compact

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Trigger is the moment that started a compaction (ADR-0069 point 3).
type Trigger string

const (
	// Idle is an idle agent whose usage is in the ok zone.
	Idle Trigger = "idle"
	// Due is an agent whose usage reached its must-compact limit.
	Due Trigger = "must"
)

// Env is what the compactor needs of the node, for one agent at a time.
type Env interface {
	// Usage is the agent's latest context reading.
	Usage(agent string) (Usage, bool)
	// Quiet reports whether the agent's last turn has ended and nothing has
	// reached it or come from it for the quiet interval.
	Quiet(agent string) bool
	// GateAsked reports whether a gate question about the agent is pending
	// (ADR-0004).
	GateAsked(agent string) bool
	// MenuAsked reports whether a menu question about the agent is pending
	// (ADR-0067 points 3 and 4).
	MenuAsked(agent string) bool
	// Blocked reports whether the agent's pane matches its template's
	// blocking pattern (ADR-0067 point 2). A pane that cannot be read is
	// blocked: what is sent could land anywhere.
	Blocked(ctx context.Context, agent string) bool
	// Notice sends text into the agent's session as an automated notice,
	// carrying the notice label (ADR-0061 point 3).
	Notice(ctx context.Context, agent, text string) error
	// Send types command into the agent's session.
	Send(ctx context.Context, agent, command string) error
	// Hold holds every other delivery to the agent until release is called.
	Hold(agent string) (release func())
}

// Record is one compaction, for the agent's log (ADR-0069 point 5).
type Record struct {
	Agent   string
	Started time.Time
	Trigger Trigger
	// Prepped is whether a prep turn ran before the compact command.
	Prepped bool
	// Before and After are the share of the window in use, in percent, when
	// the compaction started and when it was seen done or given up on.
	Before, After float64
	// Done is whether the backend's compaction was seen.
	Done bool
}

// String is the record as a log line.
func (r Record) String() string {
	prep := "no prep"
	if r.Prepped {
		prep = "after a prep turn"
	}
	if !r.Done {
		return fmt.Sprintf("compaction (%s, %s) started %s at %.1f%% was not seen to complete; usage now %.1f%%", r.Trigger, prep, r.Started.UTC().Format(time.RFC3339), r.Before, r.After)
	}
	return fmt.Sprintf("compacted (%s, %s) started %s: %.1f%% -> %.1f%%", r.Trigger, prep, r.Started.UTC().Format(time.RFC3339), r.Before, r.After)
}

// The defaults for a Compactor's timing.
const (
	DefaultEvery          = 5 * time.Second
	DefaultPrepTimeout    = 10 * time.Minute
	DefaultCompactTimeout = 5 * time.Minute
)

// Compactor prepares and compacts agents by their policy (ADR-0069 points 3
// and 4).
type Compactor struct {
	Env Env
	// Log takes each compaction's record; nil drops them.
	Log func(Record)
	// Tell tells the operator about agent; nil tells no one. It is called
	// only when a compaction did not complete.
	Tell func(agent, text string)
	// Every is how often an agent's usage is looked at; zero is DefaultEvery.
	Every time.Duration
	// PrepTimeout bounds the wait for the prep turn to end, and
	// CompactTimeout the wait for the backend's compaction; zero is the
	// default for each.
	PrepTimeout, CompactTimeout time.Duration
	// Now tells the time; nil is time.Now.
	Now func() time.Time
}

func (c *Compactor) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// errStopped is a compaction that sent nothing more, to be tried again.
var errStopped = errors.New("stopped")

// Watch watches p, which runs, until ctx ends, and compacts it at the moments
// its policy gives. A profile with no policy, or whose template cannot be
// compacted, is not watched. Compactions of one agent run one at a time,
// since one Watch runs them in turn.
func (c *Compactor) Watch(ctx context.Context, p core.Profile) {
	if !p.CompactPolicy.Set() || !p.Compact.Set() {
		return
	}
	every := orDefault(c.Every, DefaultEvery)
	// pausedAt holds the usage after a failure or a still-high result. The agent is
	// not tried again until its usage has moved from it, so a backend that
	// does not compact is not sent the command over and over.
	var pausedAt *int
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
		u, ok := c.Env.Usage(p.Name)
		if !ok {
			continue
		}
		if pausedAt != nil {
			if u.Tokens == *pausedAt {
				continue
			}
			pausedAt = nil
		}
		trigger, ok := c.due(p, u)
		if !ok {
			continue
		}
		if tokens, hold := c.run(ctx, p, trigger, u); hold {
			pausedAt = &tokens
		}
	}
}

// due reports whether usage u starts a compaction of p, and by which moment:
// at the must limit whether or not p is idle, and in the ok zone only when it
// is quiet.
func (c *Compactor) due(p core.Profile, u Usage) (Trigger, bool) {
	pct := u.Percent()
	switch {
	case pct >= p.CompactPolicy.Must:
		return Due, true
	case pct >= p.CompactPolicy.OK && c.Env.Quiet(p.Name):
		return Idle, true
	}
	return "", false
}

// clear reports whether nothing sent to agent now could land on a prompt
// instead of in its session: no gate question and no menu question about it
// is pending, and its pane does not match its template's blocking pattern.
// Each is checked on its own.
func (c *Compactor) clear(ctx context.Context, agent string) bool {
	return !c.Env.GateAsked(agent) && !c.Env.MenuAsked(agent) && !c.Env.Blocked(ctx, agent)
}

// run reports whether to wait for usage to change before trying again.
// Even a successful compaction can leave usage above the threshold.
func (c *Compactor) run(ctx context.Context, p core.Profile, trigger Trigger, u Usage) (tokens int, pause bool) {
	rec := Record{Agent: p.Name, Started: c.now(), Trigger: trigger, Before: u.Percent()}
	seen := u.Seq
	if prep := p.CompactPolicy.Prep; prep != "" {
		if !c.clear(ctx, p.Name) {
			return 0, false
		}
		if err := c.Env.Notice(ctx, p.Name, prep); err != nil {
			slog.Warn("could not send an agent its prep prompt; it is not tried again until its usage moves", "agent", p.Name, "error", err)
			return u.Tokens, true
		}
		rec.Prepped = true
		last, err := c.prepared(ctx, p.Name, seen, trigger)
		if ctx.Err() != nil {
			return 0, false
		}
		if err != nil {
			// An ok-zone compaction whose prep turn did not end in time is
			// tried again the next time the agent is idle in the zone.
			slog.Info("an ok-zone compaction stopped: the prep turn did not end in time", "agent", p.Name)
			return 0, false
		}
		seen = last
	}
	// The pre-send re-check (ADR-0067 point 6): a must-limit compaction that
	// cannot send now waits, and the next look starts it again; an ok-zone
	// one is tried at the next idle moment.
	if !c.clear(ctx, p.Name) {
		slog.Info("a compaction stopped before its compact command: a question is pending or the pane is blocked", "agent", p.Name, "moment", trigger)
		return 0, false
	}
	release := c.Env.Hold(p.Name)
	after, done, err := c.compacted(ctx, p, seen)
	release()
	// The node stopping, or the agent, is not a compaction that failed: no
	// record and no one told.
	if ctx.Err() != nil {
		return 0, false
	}
	if err != nil {
		slog.Warn("could not send an agent its compact command", "agent", p.Name, "error", err)
		c.tell(p.Name, fmt.Sprintf("%s could not be sent its compact command at %.1f%% of its context; it is not tried again until its usage moves.", p.Name, rec.Before))
		return after.Tokens, true
	}
	rec.After, rec.Done = after.Percent(), done
	if c.Log != nil {
		c.Log(rec)
	}
	if done {
		return after.Tokens, after.Percent() >= p.CompactPolicy.OK
	}
	c.tell(p.Name, fmt.Sprintf("%s was sent its compact command at %.1f%% of its context, and its compaction was not seen; it is not tried again until its usage moves.", p.Name, rec.Before))
	return after.Tokens, true
}

func (c *Compactor) tell(agent, text string) {
	if c.Tell != nil {
		c.Tell(agent, text)
	}
}

// prepared waits until agent's turn in answer to its prep prompt has ended: a
// reading newer than seen that ends a turn. It returns the newest reading's
// Seq. At the must limit, the timeout passing does not stop the compaction;
// in the ok zone it does.
func (c *Compactor) prepared(ctx context.Context, agent string, seen uint64, trigger Trigger) (uint64, error) {
	deadline := c.now().Add(orDefault(c.PrepTimeout, DefaultPrepTimeout))
	for {
		if u, ok := c.Env.Usage(agent); ok && u.Seq > seen {
			seen = u.Seq
			if u.TurnEnded {
				return seen, nil
			}
		}
		if !c.now().Before(deadline) {
			if trigger == Due {
				return seen, nil
			}
			return seen, errStopped
		}
		if !c.sleep(ctx) {
			return seen, ctx.Err()
		}
	}
}

// compacted sends p's compact command and waits until the compaction is seen:
// a reading newer than seen that records the backend's own compaction, or that
// is below the ok threshold. It returns the latest reading and whether the
// compaction was seen; err is a command that could not be sent.
func (c *Compactor) compacted(ctx context.Context, p core.Profile, seen uint64) (Usage, bool, error) {
	latest := func() Usage {
		u, _ := c.Env.Usage(p.Name)
		return u
	}
	// Do not credit a boundary that arrived during the last pane check
	// or while acquiring the delivery hold.
	seen = max(seen, latest().Seq)
	if err := c.Env.Send(ctx, p.Name, p.Compact.Command); err != nil {
		return latest(), false, err
	}
	deadline := c.now().Add(orDefault(c.CompactTimeout, DefaultCompactTimeout))
	for {
		if u, ok := c.Env.Usage(p.Name); ok && u.Seq > seen && (u.Compacted || u.lastCompact > seen || u.Percent() < p.CompactPolicy.OK) {
			return u, true, nil
		}
		if !c.now().Before(deadline) || !c.sleep(ctx) {
			return latest(), false, nil
		}
	}
}

func (c *Compactor) sleep(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(orDefault(c.Every, DefaultEvery)):
		return true
	}
}
