package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

func claudeProfile(workdir, path string) core.Profile {
	return core.Profile{Name: "a", Workdir: workdir, Transcript: core.Transcript{Format: "claude-code", Path: path}}
}

func TestResolveTranscriptDerivesFromHome(t *testing.T) {
	nb := compiledBackends()
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	wd := "/srv/pao/homes/abc"
	for name, stored := range map[string]string{
		"blank": "",
		"stale": filepath.Join(home, ".claude", "projects", "-srv-pao-homes-abc"),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := nb.resolveTranscript(claudeProfile(wd, stored))
			require.NoError(t, err)
			want, ok := nb.locate("claude-code", claudeProfile(wd, ""))
			require.True(t, ok)
			assert.Equal(t, want, got.Transcript.Path)
			assert.NotEqual(t, stored, got.Transcript.Path)
		})
	}
}

func TestResolveTranscriptRefusesUnresolvable(t *testing.T) {
	nb := compiledBackends()
	_, err := nb.resolveTranscript(claudeProfile("", ""))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "transcript path cannot be resolved")
	got, err := nb.resolveTranscript(claudeProfile("", "/explicit/dir"))
	require.NoError(t, err)
	assert.Equal(t, "/explicit/dir", got.Transcript.Path)
}

// The call sites of resolveTranscript each get one case, so dropping any of them
// fails a test.

func TestLaunchRefusesAnAgentWhoseTranscriptPathCannotBeResolved(t *testing.T) {
	rt := &nodeRuntime{nb: compiledBackends()}
	err := rt.Launch(t.Context(), claudeProfile("", ""))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "transcript path cannot be resolved")
}

func TestAdoptionLeavesAnAgentWhoseTranscriptPathCannotBeResolvedUnknown(t *testing.T) {
	nb := compiledBackends()
	follow := &fakeFollow{}
	found, err := adopter{
		sessions: func(context.Context) ([]string, error) { return []string{"a"}, nil },
		follow:   follow,
		files:    egress.AgentTokenFiles{Dir: t.TempDir()},
		resolve:  nb.resolveTranscript,
		running:  func(string) error { return nil },
		temps:    fakeRecords{"a": claudeProfile("", "")},
	}.adopt(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, found.unknown)
	assert.Empty(t, found.adopted)
	assert.Empty(t, follow.started)
}

func TestBacktrackReadsTheResolvedPathNotTheStoredOne(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", "chat", 0, "alice"))
	r.write(t, `{"type":"assistant","uuid":"a1","message":{"role":"assistant","content":[{"type":"text","text":"stored answer"}]}}`)
	derived := filepath.Join(t.TempDir(), "derived.jsonl")
	require.NoError(t, os.WriteFile(derived, []byte(`{"type":"assistant","uuid":"d1","message":{"role":"assistant","content":[{"type":"text","text":"derived answer"}]}}`+"\n"), 0o600))
	r.sc.resolve = func(p core.Profile) (core.Profile, error) {
		p.Transcript.Path = derived
		return p, nil
	}
	require.NoError(t, r.sc.Backtrack(t.Context(), "bee", "alice", 2, 0))
	got := strings.Join(r.other.texts(), "")
	assert.Contains(t, got, "derived answer")
	assert.NotContains(t, got, "stored answer")

	r.sc.resolve = func(p core.Profile) (core.Profile, error) { return p, errors.New("no home") }
	before := len(r.other.texts())
	require.Error(t, r.sc.Backtrack(t.Context(), "bee", "alice", 2, 0))
	assert.Len(t, r.other.texts(), before, "an unresolvable agent is not replayed from the stored path")
}

func TestWatchReadsTheResolvedPathNotTheStoredOne(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	nb := compiledBackends()
	wd := filepath.Join(home, "homes", "abc")
	// The stored path is blank, as an agent configured before the fix has it.
	stored := claudeProfile(wd, "")
	derived, err := nb.resolveTranscript(stored)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(derived.Transcript.Path, 0o755))
	reg := registry.New()
	require.NoError(t, reg.AddTemp(stored, registry.TempInfo{}))
	w := newWatcher(reg, time.Millisecond)
	w.formats = nb.formats
	w.resolve = nb.resolveTranscript

	line := `{"type":"assistant","uuid":"w1","timestamp":"2026-11-14T10:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"found in the derived place"}]}}` + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(derived.Transcript.Path, "s.jsonl"), []byte(line), 0o600))

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	got := make(chan watchLine, 4)
	go func() {
		_ = w.watch(ctx, access.Operator, "a", 1, 0, func() {}, func(l watchLine) error { got <- l; return nil })
	}()
	select {
	case l := <-got:
		assert.Contains(t, l.text, "found in the derived place")
	case <-time.After(5 * time.Second):
		t.Fatal("the watch did not read the derived transcript")
	}
}

func TestResolveTranscriptFailsWithoutAHomeAndNeverKeepsTheStalePath(t *testing.T) {
	nb := compiledBackends()
	t.Setenv("HOME", "")
	stale := "/old/shared/.claude/projects/x"
	got, err := nb.resolveTranscript(claudeProfile("/srv/pao/homes/abc", stale))
	require.Error(t, err)
	assert.Equal(t, stale, got.Transcript.Path)
	assert.Contains(t, err.Error(), "home directory")
}

func TestResolveTranscriptFailsOnALocatorThatReturnsNoPath(t *testing.T) {
	nb := nodeBackends{locators: map[string]func(string, core.Profile) string{
		"claude-code": func(string, core.Profile) string { return "" },
	}}
	_, err := nb.resolveTranscript(claudeProfile("/srv/pao/homes/abc", "/old/stale"))
	require.Error(t, err)
}

func TestWatchRefusesAnUnresolvableAgentWithoutReadingTheStoredFile(t *testing.T) {
	dir := t.TempDir()
	line := `{"type":"assistant","uuid":"w1","timestamp":"2026-11-14T10:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"stale"}]}}` + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "s.jsonl"), []byte(line), 0o600))
	reg := registry.New()
	require.NoError(t, reg.AddTemp(claudeProfile("/srv/pao/homes/abc", dir), registry.TempInfo{}))
	w := newWatcher(reg, time.Millisecond)
	w.formats = compiledBackends().formats
	w.resolve = func(p core.Profile) (core.Profile, error) { return p, errors.New("no home") }
	var seen int
	err := w.watch(t.Context(), access.Operator, "a", 1, 0, func() {}, func(watchLine) error { seen++; return nil })
	require.Error(t, err)
	assert.Zero(t, seen)
}
