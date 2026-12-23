package mirror

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// lineReader turns each line into one message entry; the line BAD is an error.
type lineReader struct{}

func (lineReader) Parse(line []byte) ([]core.Entry, error) {
	if string(line) == "BAD" {
		return nil, errors.New("bad line")
	}
	return []core.Entry{{Kind: core.KindMessage, Text: string(line)}}, nil
}

type sink struct {
	mu   sync.Mutex
	got  []string
	errs []error
}

func (s *sink) emit(e core.Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, e.Text)
}

func (s *sink) onError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errs = append(s.errs, err)
}

func (s *sink) texts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.got...)
}

func (s *sink) errCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.errs)
}

// follow runs Follow in the background and returns the sink and a stop func
// that cancels it and checks it returned cleanly.
func follow(t *testing.T, path string, start Start) (*sink, func()) {
	t.Helper()
	s := &sink{}
	m := &Mirror{Reader: lineReader{}, Poll: pollEvery, OnError: s.onError}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- m.Follow(ctx, path, start, s.emit) }()
	return s, func() {
		cancel()
		select {
		case err := <-done:
			assert.NoError(t, err)
		case <-time.After(2 * time.Second):
			t.Fatal("Follow did not return after cancel")
		}
	}
}

// pollEvery is how often a test's mirror looks at the transcript.
const pollEvery = 5 * time.Millisecond

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString(text)
	require.NoError(t, err)
	require.NoError(t, f.Close())
}

// eventually waits for the sink to hold exactly want. On a timeout it reports
// what the sink held last, not what it held when the wait began.
func eventually(t *testing.T, s *sink, want ...string) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, want, s.texts())
	}, 3*time.Second, 5*time.Millisecond)
}

func TestFollowDeliversAppendedLinesInOrder(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	appendTo(t, p, "one\n")
	s, stop := follow(t, p, FromStart)
	defer stop()
	eventually(t, s, "one")

	appendTo(t, p, "two\nthree\n")
	eventually(t, s, "one", "two", "three")
}

func TestFollowFromEndSkipsExistingContent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	appendTo(t, p, "old\n")
	s, stop := follow(t, p, FromEnd)
	defer stop()
	time.Sleep(50 * time.Millisecond) // let Follow take its first look at the file

	appendTo(t, p, "new\n")
	eventually(t, s, "new")
}

func TestHistoryEndsAtLiveOffset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	appendTo(t, path, "old\npar")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var history, live []string
	m := Mirror{Reader: lineReader{}, Poll: pollEvery, History: func(file string) func(core.Entry) {
		require.Equal(t, path, file)
		// The boundary must already be fixed when reconciliation starts.
		appendTo(t, path, "tial\nnew\n")
		return func(e core.Entry) { history = append(history, e.Text) }
	}}
	require.NoError(t, m.Follow(ctx, path, FromEnd, func(e core.Entry) {
		live = append(live, e.Text)
		if e.Text == "new" {
			cancel()
		}
	}))
	require.Equal(t, []string{"old"}, history)
	require.Equal(t, []string{"partial", "new"}, live)
}

func TestFollowWaitsForAFileThatDoesNotExistYet(t *testing.T) {
	p := filepath.Join(t.TempDir(), "later.jsonl")
	s, stop := follow(t, p, FromEnd)
	defer stop()

	time.Sleep(30 * time.Millisecond)
	appendTo(t, p, "hello\n")
	eventually(t, s, "hello")
}

func TestFollowNeverReadsAHalfWrittenLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	s, stop := follow(t, p, FromStart)
	defer stop()

	appendTo(t, p, "par")
	time.Sleep(50 * time.Millisecond)
	assert.Empty(t, s.texts(), "no newline yet, so no line")
	assert.Zero(t, s.errCount())

	appendTo(t, p, "tial\n")
	eventually(t, s, "partial")
}

func TestFollowSkipsAnUnparseableLineAndContinues(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	s, stop := follow(t, p, FromStart)
	defer stop()

	appendTo(t, p, "a\nBAD\nb\n")
	eventually(t, s, "a", "b")
	assert.Equal(t, 1, s.errCount())
}

func TestFollowRereadsAFileThatShrank(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	appendTo(t, p, "first line\nsecond line\n")
	s, stop := follow(t, p, FromStart)
	defer stop()
	eventually(t, s, "first line", "second line")

	require.NoError(t, os.WriteFile(p, []byte("new\n"), 0o600))
	eventually(t, s, "first line", "second line", "new")
}

func TestFollowDirectoryMovesToANewerTranscript(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.jsonl")
	appendTo(t, a, "from a\n")
	require.NoError(t, os.Chtimes(a, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)))

	s, stop := follow(t, dir, FromEnd)
	defer stop()
	time.Sleep(30 * time.Millisecond)

	b := filepath.Join(dir, "b.jsonl")
	appendTo(t, b, "from b 1\nfrom b 2\n")
	eventually(t, s, "from b 1", "from b 2")

	// a is no longer the live transcript once b exists. Written again, it is for a
	// while the newest file, and following looks at least once in that while.
	appendTo(t, a, "late a\n")
	time.Sleep(20 * pollEvery)
	appendTo(t, b, "from b 3\n")
	eventually(t, s, "from b 1", "from b 2", "from b 3")
	time.Sleep(20 * pollEvery)
	assert.Equal(t, []string{"from b 1", "from b 2", "from b 3"}, s.texts(), "nothing shown twice")
}

func TestLocate(t *testing.T) {
	dir := t.TempDir()
	_, err := Locate(dir)
	assert.ErrorIs(t, err, os.ErrNotExist, "an empty directory has no transcript")

	old := filepath.Join(dir, "old.jsonl")
	appendTo(t, old, "x\n")
	require.NoError(t, os.Chtimes(old, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)))
	appendTo(t, filepath.Join(dir, "new.jsonl"), "y\n")
	appendTo(t, filepath.Join(dir, "notes.txt"), "z\n")

	got, err := Locate(dir)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "new.jsonl"), got)

	got, err = Locate(old)
	require.NoError(t, err)
	assert.Equal(t, old, got, "a file is its own transcript")

	_, err = Locate(filepath.Join(dir, "missing.jsonl"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestReplayReadsEverythingAndIsLoudOnAFormatChange(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	appendTo(t, p, "a\n\nb\nunfinished")

	got, err := Replay(p, lineReader{})
	require.NoError(t, err)
	var texts []string
	for _, e := range got {
		texts = append(texts, e.Text)
	}
	assert.Equal(t, []string{"a", "b"}, texts, "blank lines and the unfinished tail are not entries")

	appendTo(t, p, "\nBAD\n")
	_, err = Replay(p, lineReader{})
	assert.ErrorContains(t, err, "line 5")
}

func TestFilter(t *testing.T) {
	es := []core.Entry{
		{Kind: core.KindMessage, Text: "m"},
		{Kind: core.KindToolCall, Text: "c"},
		{Kind: core.KindReasoning, Text: "r"},
		{Kind: core.KindMessage, Text: "m2"},
	}
	l := core.DefaultLevels()

	texts := func(n int) []string {
		var out []string
		for _, e := range Filter(es, l, n) {
			out = append(out, e.Text)
		}
		return out
	}
	assert.Equal(t, []string{"m", "m2"}, texts(1))
	assert.Equal(t, []string{"m", "c", "m2"}, texts(2))
	assert.Equal(t, []string{"m", "c", "r", "m2"}, texts(3), "a higher level re-renders the same entries with more shown")
}

type retryLocator struct {
	lineReader
	first error
}

func (r *retryLocator) LocateTranscript(path string) (string, error) {
	if r.first != nil {
		err := r.first
		r.first = nil
		return "", err
	}
	return path, nil
}

func TestFromEndDistinguishesUnresolvedFromAbsent(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first         error
		history, live []string
	}{
		{"unresolved", errors.New("ambiguous session"), []string{"old"}, []string{"new"}},
		{"absent", os.ErrNotExist, nil, []string{"old"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "log")
			appendTo(t, path, "old\n")
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			var history, live []string
			m := Mirror{Reader: &retryLocator{first: tc.first}, Poll: pollEvery,
				OnError: func(err error) { require.ErrorIs(t, err, tc.first) },
				History: func(file string) func(core.Entry) {
					appendTo(t, file, "new\n")
					return func(e core.Entry) { history = append(history, e.Text) }
				}}
			require.NoError(t, m.Follow(ctx, path, FromEnd, func(e core.Entry) {
				live = append(live, e.Text)
				cancel()
			}))
			assert.Equal(t, tc.history, history)
			assert.Equal(t, tc.live, live)
		})
	}
}

func TestFollowFileKeepsBatchSource(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.jsonl"), filepath.Join(dir, "second.jsonl")
	appendTo(t, first, "one\ntwo\n")
	require.NoError(t, os.Chtimes(first, time.Unix(1, 0), time.Unix(1, 0)))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var files []string
	m := Mirror{Reader: lineReader{}, Poll: pollEvery}
	require.NoError(t, m.FollowFile(ctx, dir, FromStart, func(file string, e core.Entry) {
		files = append(files, file)
		switch e.Text {
		case "one":
			appendTo(t, second, "three\n")
		case "three":
			cancel()
		}
	}))
	require.Equal(t, []string{first, first, second}, files)
}

func TestHistoryRotationKeepsFollowing(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.jsonl")
	second := filepath.Join(dir, "second.jsonl")
	appendTo(t, first, "old\n")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var live []string
	m := Mirror{Reader: lineReader{}, Poll: pollEvery, History: func(file string) func(core.Entry) {
		require.Equal(t, first, file)
		require.NoError(t, os.Remove(first))
		appendTo(t, second, "next\n")
		return func(e core.Entry) { require.Equal(t, "old", e.Text) }
	}}
	require.NoError(t, m.Follow(ctx, dir, FromEnd, func(e core.Entry) {
		live = append(live, e.Text)
		cancel()
	}))
	require.Equal(t, []string{"next"}, live)
}

func TestFollowFromEndHandsWhatWasThereToTheBacklog(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	appendTo(t, p, "old\nolder\nhalf")
	written := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	require.NoError(t, os.Chtimes(p, written, written))

	s, backlog := &sink{}, &sink{}
	caught := make(chan time.Time, 2)
	m := &Mirror{Reader: lineReader{}, Poll: pollEvery, History: func(string) func(core.Entry) { return backlog.emit }, CaughtUp: func(at time.Time) {
		assert.Equal(t, []string{"old", "older"}, backlog.texts(), "the backlog comes first")
		caught <- at
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = m.Follow(ctx, p, FromEnd, s.emit) }()

	select {
	case at := <-caught:
		assert.True(t, written.Equal(at), "when the transcript was last written")
	case <-time.After(3 * time.Second):
		t.Fatal("never caught up")
	}
	appendTo(t, p, " done\nnew\n")
	eventually(t, s, "half done", "new")
	assert.Equal(t, []string{"old", "older"}, backlog.texts())
	time.Sleep(30 * time.Millisecond)
	assert.Empty(t, caught, "caught up once")
}

func TestFollowCatchesUpAtOnceOnATranscriptNotWrittenYet(t *testing.T) {
	p := filepath.Join(t.TempDir(), "later.jsonl")
	caught := make(chan time.Time, 2)
	m := &Mirror{Reader: lineReader{}, Poll: pollEvery, CaughtUp: func(at time.Time) { caught <- at }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &sink{}
	go func() { _ = m.Follow(ctx, p, FromEnd, s.emit) }()
	select {
	case at := <-caught:
		assert.True(t, at.IsZero())
	case <-time.After(3 * time.Second):
		t.Fatal("never caught up")
	}
	appendTo(t, p, "hello\n")
	eventually(t, s, "hello")
	assert.Empty(t, caught, "caught up once")
}

func TestFollowCatchesUpBeforeAnythingWrittenDuringTheBacklog(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	appendTo(t, p, "old\n")
	var mu sync.Mutex
	var order []string
	note := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	m := &Mirror{Reader: lineReader{}, Poll: pollEvery,
		History: func(string) func(core.Entry) {
			return func(e core.Entry) {
				note("backlog " + e.Text)
				appendTo(t, p, "during\n")
			}
		},
		CaughtUp: func(time.Time) { note("caught up") },
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = m.Follow(ctx, p, FromEnd, func(e core.Entry) { note("live " + e.Text) }) }()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		mu.Lock()
		defer mu.Unlock()
		assert.Equal(c, []string{"backlog old", "caught up", "live during"}, order)
	}, 3*time.Second, 5*time.Millisecond)
}

// prefixReader is lineReader with each text prefixed.
type prefixReader string

func (r prefixReader) Parse(line []byte) ([]core.Entry, error) {
	return []core.Entry{{Kind: core.KindMessage, Text: string(r) + string(line)}}, nil
}

func TestFollowReadsTheBacklogWithItsOwnReader(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	appendTo(t, p, "old\n")
	s, backlog := &sink{}, &sink{}
	caught := make(chan struct{})
	m := &Mirror{Reader: prefixReader("live:"), BacklogReader: prefixReader("plain:"), Poll: pollEvery, History: func(string) func(core.Entry) { return backlog.emit }, CaughtUp: func(time.Time) { close(caught) }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = m.Follow(ctx, p, FromEnd, s.emit) }()
	<-caught
	appendTo(t, p, "new\n")
	eventually(t, s, "live:new")
	assert.Equal(t, []string{"plain:old"}, backlog.texts())
}
