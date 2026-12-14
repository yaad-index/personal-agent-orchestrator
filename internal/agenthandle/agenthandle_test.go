package agenthandle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ledger(t *testing.T) (*Ledger, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent-handles.json")
	l, err := Load(path)
	require.NoError(t, err)
	return l, path
}

func TestAnAgentsHandleIsStableAndOutlivesARestart(t *testing.T) {
	l, path := ledger(t)
	h, err := l.Handle("boss")
	require.NoError(t, err)
	assert.Regexp(t, `^boss-[0-9a-f]{16}$`, h)
	again, err := l.Handle("boss")
	require.NoError(t, err)
	assert.Equal(t, h, again)

	reloaded, err := Load(path)
	require.NoError(t, err)
	after, err := reloaded.Handle("boss")
	require.NoError(t, err)
	assert.Equal(t, h, after, "the same agent reaches the same state after a restart")

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestANameUsedAgainIsNeverGivenTheOldHandle(t *testing.T) {
	l, _ := ledger(t)
	old, err := l.Handle("boss")
	require.NoError(t, err)
	require.NoError(t, l.Retire("boss"))
	fresh, err := l.Handle("boss")
	require.NoError(t, err)
	assert.NotEqual(t, old, fresh, "a new agent under a used name does not inherit the old one's state")
	assert.Equal(t, map[string]string{old: "boss"}, l.Retiring(), "the old handle waits to be dropped")
}

func TestKeptFindsAHandleAndNeverMakesOne(t *testing.T) {
	l, path := ledger(t)
	_, ok := l.Kept("boss")
	assert.False(t, ok)
	assert.Empty(t, l.Agents(), "looking made no handle")
	h, err := l.Handle("boss")
	require.NoError(t, err)
	got, ok := l.Kept("boss")
	assert.True(t, ok)
	assert.Equal(t, h, got)
	require.NoError(t, l.Retire("boss"))
	_, ok = l.Kept("boss")
	assert.False(t, ok, "a retired agent's handle is no longer its")
	reloaded, err := Load(path)
	require.NoError(t, err)
	_, ok = reloaded.Kept("boss")
	assert.False(t, ok)
}

func TestEveryHandleIsOneAServerCanTakeAsAName(t *testing.T) {
	l, _ := ledger(t)
	long := strings.Repeat("a", 200)
	h, err := l.Handle(long)
	require.NoError(t, err)
	assert.Regexp(t, Pattern, h)
	assert.LessOrEqual(t, len(h), 63)
	assert.True(t, strings.HasPrefix(h, strings.Repeat("a", prefixLen)+"-"))

	for _, bad := range []string{"", "Boss", "../x", "a/b", "a b", "-a"} {
		_, err := l.Handle(bad)
		assert.Error(t, err, "%q is refused, never bent into a handle", bad)
	}
	assert.Equal(t, []string{long}, l.Agents(), "and nothing is kept for one")
}

func TestARetiringHandleIsForgottenOnlyOnceDropped(t *testing.T) {
	l, path := ledger(t)
	h, err := l.Handle("boss")
	require.NoError(t, err)
	require.NoError(t, l.Retire("boss"))
	require.NoError(t, l.Retire("nobody"), "an agent with no handle has nothing to retire")

	reloaded, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{h: "boss"}, reloaded.Retiring(), "a retirement under way outlives a restart")
	require.NoError(t, reloaded.Retired(h))
	assert.Empty(t, reloaded.Retiring())
}

// upstreams records what the retirer asks of the per-agent servers.
type upstreams struct {
	mu       sync.Mutex
	fail     map[string]bool
	forgot   []string
	retired  []string
	attempts int
}

func (u *upstreams) Forget(h string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.forgot = append(u.forgot, h)
}

func (u *upstreams) Retire(_ context.Context, h string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.attempts++
	if u.fail[h] {
		return errors.New("the server is down")
	}
	u.retired = append(u.retired, h)
	return nil
}

func TestAGoneAgentsStateIsDroppedAndAFailureIsTriedAgain(t *testing.T) {
	l, _ := ledger(t)
	a, _ := l.Handle("a")
	b, _ := l.Handle("b")
	u := &upstreams{fail: map[string]bool{b: true}}
	r := &Retirer{Ledger: l, Upstreams: u}

	r.Gone("a")
	r.Gone("b")
	assert.Empty(t, l.Agents(), "both handles were taken from their agents at once")
	r.Once(context.Background())
	assert.Equal(t, []string{a}, u.retired)
	assert.Equal(t, map[string]string{b: "b"}, l.Retiring(), "the one the server did not confirm waits")

	u.mu.Lock()
	u.fail = nil
	u.mu.Unlock()
	r.Once(context.Background())
	assert.Equal(t, []string{a, b}, u.retired)
	assert.Empty(t, l.Retiring())
}

func TestASweepRetiresOnlyTheAgentsTheNodeNoLongerHas(t *testing.T) {
	l, _ := ledger(t)
	_, _ = l.Handle("kept")
	gone, _ := l.Handle("gone")
	r := &Retirer{Ledger: l, Upstreams: &upstreams{}}

	r.Sweep(func(agent string) bool { return agent == "kept" })
	assert.Equal(t, []string{"kept"}, l.Agents())
	assert.Equal(t, map[string]string{gone: "gone"}, l.Retiring())
}

func TestAStoppedAgentsSessionsEndAndItsStateIsKept(t *testing.T) {
	l, _ := ledger(t)
	h, _ := l.Handle("a")
	u := &upstreams{}
	r := &Retirer{Ledger: l, Upstreams: u}

	r.Stopped("a")
	r.Stopped("never-used")
	r.Once(context.Background())
	assert.Equal(t, []string{h}, u.forgot)
	assert.Zero(t, u.attempts, "nothing was retired")
	assert.Equal(t, []string{"a"}, l.Agents())
}

func TestRunRetiresAfterGoneWithoutWaitingForTheInterval(t *testing.T) {
	l, _ := ledger(t)
	down, _ := l.Handle("down")
	h, _ := l.Handle("a")
	u := &upstreams{fail: map[string]bool{down: true}}
	require.NoError(t, l.Retire("down"))
	r := &Retirer{Ledger: l, Upstreams: u, Interval: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	// Run has made its first pass and is waiting, an hour from its next one
	require.Eventually(t, func() bool { u.mu.Lock(); defer u.mu.Unlock(); return u.attempts == 1 }, testTimeout, testTick)

	r.Gone("a")
	require.Eventually(t, func() bool { _, waiting := l.Retiring()[h]; return !waiting }, testTimeout, testTick)
	cancel()
	<-done
	u.mu.Lock()
	defer u.mu.Unlock()
	assert.Equal(t, []string{h}, u.retired)
}

const (
	testTimeout = 5 * time.Second
	testTick    = 10 * time.Millisecond
)
