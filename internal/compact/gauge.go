// Package compact prepares and compacts an agent by its policy, through its
// template's backend how-to (ADR-0069).
package compact

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
)

// Usage is an agent's latest context reading.
type Usage struct {
	core.ContextReading
	// Window is the context size the reading is a share of: the agent's
	// template's.
	Window int
	// At is when the reading was taken.
	At time.Time
	// Seq counts the agent's readings, so a caller can tell a new one from the
	// one it last saw.
	Seq uint64
	// A boundary can be followed by token and turn-end records in the same
	// transcript read, before the next compactor poll.
	lastCompact uint64
}

// Percent is the share of the window in use.
func (u Usage) Percent() float64 {
	if u.Window <= 0 {
		return 0
	}
	return float64(u.Tokens) / float64(u.Window) * 100
}

// Gauge keeps each agent's latest context reading, taken as the agent's
// transcript is followed (ADR-0069 point 3).
type Gauge struct {
	// Clock tells the time a reading is taken at; nil is time.Now.
	Clock func() time.Time

	mu sync.Mutex
	by map[string]Usage
}

// Record takes reading r of agent's context, of a window of window tokens.
func (g *Gauge) Record(agent string, window int, r core.ContextReading) {
	now := time.Now
	if g.Clock != nil {
		now = g.Clock
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.by == nil {
		g.by = make(map[string]Usage)
	}
	prev := g.by[agent]
	r = withUsage(prev.ContextReading, r)
	u := Usage{ContextReading: r, Window: window, At: now(), Seq: prev.Seq + 1, lastCompact: prev.lastCompact}
	if r.Compacted {
		u.lastCompact = u.Seq
	}
	g.by[agent] = u
}

// Latest returns agent's latest reading; ok is false when it has none.
func (g *Gauge) Latest(agent string) (u Usage, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	u, ok = g.by[agent]
	return u, ok
}

// Forget drops agent's readings, once it is no longer followed.
func (g *Gauge) Forget(agent string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.by, agent)
}

// Tap returns a transcript reader that parses each line as rd does and, first,
// hands what cr reads of the context in use to record. It is how the gauge is
// fed by the follower that already reads the agent's transcript, without a
// second read of it.
func Tap(rd core.TranscriptReader, cr core.ContextReader, record func(core.ContextReading)) core.TranscriptReader {
	t := tap{rd: rd, cr: cr, record: record}
	if l, ok := rd.(core.TranscriptLocator); ok {
		return struct {
			tap
			core.TranscriptLocator
		}{t, l}
	}
	return t
}

type tap struct {
	rd     core.TranscriptReader
	cr     core.ContextReader
	record func(core.ContextReading)
}

func (t tap) Parse(line []byte) ([]core.Entry, error) {
	if r, ok := t.cr.Read(line); ok {
		t.record(r)
	}
	return t.rd.Parse(line)
}

// Last returns the last reading cr takes from the live transcript at path (a
// file, or a directory whose newest .jsonl is it): the context in use when
// following begins at the transcript's end. ok is false when the transcript
// has none; a transcript that is not there yet is not an error.
func Last(path string, cr core.ContextReader) (r core.ContextReading, ok bool, err error) {
	file, err := mirror.LocateFor(path, cr)
	if errors.Is(err, os.ErrNotExist) {
		return core.ContextReading{}, false, nil
	}
	if err != nil {
		return core.ContextReading{}, false, err
	}
	f, err := os.Open(file)
	if err != nil {
		return core.ContextReading{}, false, err
	}
	defer func() { _ = f.Close() }()
	br := bufio.NewReader(f)
	for {
		line, err := br.ReadBytes('\n')
		// A last line with no newline is still being written; the follower
		// reads it once it is whole.
		if err == nil {
			if got, has := cr.Read(bytes.TrimSpace(line)); has {
				r, ok = withUsage(r, got), true
			}
			continue
		}
		if errors.Is(err, io.EOF) {
			return r, ok, nil
		}
		return core.ContextReading{}, false, err
	}
}

// Some transcripts report a turn boundary separately from the token count.
func withUsage(prev, next core.ContextReading) core.ContextReading {
	if next.TurnEnded && next.Tokens == 0 && !next.Compacted {
		next.Tokens = prev.Tokens
	}
	return next
}
