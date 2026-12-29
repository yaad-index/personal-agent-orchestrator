package trigger

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

func TestTriggerTargetSurvivesRestartAndTaskEdits(t *testing.T) {
	ctx := t.Context()
	root, dir := t.TempDir(), t.TempDir()
	start := func() (*Engine, *task.Store) {
		store := &task.Store{Root: root}
		return &Engine{Tasks: &task.Service{Store: store}, Store: &Store{Dir: dir}}, store
	}
	e, store := start()
	tr := report("review", Signal{Kind: SignalCall})
	_, _, err := e.Set(access.Operator, tr)
	require.NoError(t, err)
	key, err := e.RotateKey(tr.Name)
	require.NoError(t, err)
	first, err := e.FireCall(ctx, tr.Name, key, FireInput{Payload: "https://example.org/team/project/pull/42#comment-1"})
	require.NoError(t, err)
	other, err := e.FireCall(ctx, tr.Name, key, FireInput{Payload: "https://example.org/team/project/pull/43"})
	require.NoError(t, err)
	require.NotEqual(t, first.ID, other.ID)
	first.Description = "edited after creation"
	require.NoError(t, store.Put(task.FolderOpen, first))
	e, store = start()
	in := FireInput{Payload: "https://example.org/team/project/pull/42?tab=files#comment-2"}
	for _, status := range []task.Status{task.Open, task.Assigned, task.Running, task.Blocked, task.Paused} {
		first.Status = status
		require.NoError(t, store.Put(task.FolderOpen, first))
		got, err := e.Fire(ctx, tr.Name, in)
		require.NoError(t, err)
		assert.True(t, got.Duplicate)
		assert.Equal(t, first.ID, got.ID)
		assert.Empty(t, got.Description)
	}
	saved, err := e.Store.Get(tr.Name)
	require.NoError(t, err)
	assert.Equal(t, other.ID, saved.LastTask)
	assert.Contains(t, saved.Log[len(saved.Log)-1].Text, "skipped duplicate")
	unchanged, _, err := store.Get(first.ID)
	require.NoError(t, err)
	assert.Equal(t, first.Description, unchanged.Description)
	for _, status := range []task.Status{task.Done, task.Canceled, task.Failed} {
		first.Status = status
		require.NoError(t, store.Put(task.FolderOpen, first))
		next, err := e.Fire(ctx, tr.Name, in)
		require.NoError(t, err)
		require.NotEqual(t, first.ID, next.ID)
		first = next
	}
	tr.Task.AllowDuplicates = true
	_, _, err = e.Set(access.Operator, tr)
	require.NoError(t, err)
	for range 2 {
		got, err := e.FireCall(ctx, tr.Name, key, in)
		require.NoError(t, err)
		assert.False(t, got.Duplicate)
		assert.NotEqual(t, first.ID, got.ID)
	}
}

func TestConcurrentSignalsReuseOnlyTheSameTemplateAndTarget(t *testing.T) {
	ctx := t.Context()
	store := &task.Store{Root: t.TempDir()}
	e := &Engine{Store: &Store{Dir: t.TempDir()}, Tasks: &task.Service{Store: store}}
	for _, name := range []string{"review", "follow-up"} {
		_, _, err := e.Set(access.Operator, report(name, Signal{Kind: SignalManual}))
		require.NoError(t, err)
	}
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			_, err := e.Fire(ctx, "review", FireInput{Target: "item-1", Payload: []string{"first", "updated"}[i%2]})
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	entries, err := store.In(task.FolderOpen)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	for _, in := range []FireInput{{Target: "item-2"}, {Payload: "same note"}, {Title: "item 3"}} {
		made, err := e.Fire(ctx, "review", in)
		require.NoError(t, err)
		assert.False(t, made.Duplicate)
		again, err := e.Fire(ctx, "review", in)
		require.NoError(t, err)
		assert.True(t, again.Duplicate)
		assert.Equal(t, made.ID, again.ID)
	}
	separate, err := e.Fire(ctx, "follow-up", FireInput{Target: "item-1"})
	require.NoError(t, err)
	assert.NotEqual(t, entries[0].Task.ID, separate.ID)
}
