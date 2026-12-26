package task

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

func TestAPausedRunStopsItsOneOffAndAResumeDispatchesItAfresh(t *testing.T) {
	ctx := context.Background()
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	g := opGrants("r")
	d, s := oneOffDispatcher(t, g, &fakeFleet{}, headroomOf{"sub": true}, o)
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }
	tk := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	_, err := s.Report(ctx, access.Agent("writer-a"), tk.ID, Report{Status: Running})
	require.NoError(t, err)

	g["operator"] = nil
	d.PauseRun(ctx, tk.ID, "r")
	got := get(t, s, tk.ID)
	assert.Equal(t, Paused, got.Status)
	assert.Equal(t, "writer-a", got.Assignee, "kept until its one-off is removed")
	assert.Equal(t, `paused: its owner operator no longer holds tag "r"; its one-off is stopped`, got.Log[len(got.Log)-1].Text)
	_, ok := s.RunOf("writer-a")
	assert.False(t, ok, "a paused run is no run")
	require.Len(t, warned, 1)
	assert.Contains(t, warned[0], "is paused: its owner operator no longer holds tag \"r\"")
	d.PauseRun(ctx, tk.ID, "r")
	assert.Len(t, warned, 1, "a run already paused is not paused, nor told of, again")

	_, err = s.Report(ctx, access.Agent("writer-a"), tk.ID, Report{Status: Done})
	require.ErrorIs(t, err, ErrBadRequest, "a paused run takes no more reports")

	g["operator"] = opGrants("r")["operator"]
	_, err = s.Resume(ctx, access.Operator, tk.ID)
	require.ErrorIs(t, err, ErrBadRequest, "not resumed while its one-off is still there")

	passUntil(t, d, func() bool { return get(t, s, tk.ID).Removed })
	_, killed := o.snapshot()
	assert.Equal(t, []string{"operator writer-a"}, killed)

	resumed, err := s.Resume(ctx, access.Operator, tk.ID)
	require.NoError(t, err)
	assert.Equal(t, Open, resumed.Status)
	assert.Empty(t, resumed.Assignee)
	assert.False(t, resumed.OneOff)
	assert.False(t, resumed.Removed)
	assert.Empty(t, resumed.Transcript)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Equal(t, "writer-b", get(t, s, tk.ID).Assignee, "dispatched afresh, to a new one-off")
	_, killed = o.snapshot()
	assert.Len(t, killed, 1, "the new one-off is not removed")
}

func TestOnlyARunningOneOffsRunIsPaused(t *testing.T) {
	ctx := context.Background()
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"configured"}, Account: "sub", Running: true}}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r", "configured", "nowhere"), fleet, headroomOf{"sub": true}, o)
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }

	onAgent := create(t, s, access.Operator, "configured")
	done := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool {
		return get(t, s, onAgent.ID).Assignee == "bee" && get(t, s, done.ID).Assignee != ""
	})
	_, err := s.Report(ctx, access.Agent("writer-a"), done.ID, Report{Status: Done})
	require.NoError(t, err)
	// Made after the passes, so it is still open: any profile could start a
	// one-off for it (ADR-0068 point 6).
	open := create(t, s, access.Operator, "nowhere")

	for _, id := range []string{onAgent.ID, open.ID, done.ID} {
		before := get(t, s, id)
		_, paused, err := s.PauseRun(id, "r")
		require.NoError(t, err)
		assert.False(t, paused, id)
		d.PauseRun(ctx, id, "r")
		assert.Equal(t, before.Status, get(t, s, id).Status, id)
	}
	assert.Empty(t, warned, "nothing paused, no one told")
}

func TestAResumedRunForgetsItsLastOneOff(t *testing.T) {
	s, _ := service(t, opGrants("r"))
	tk := create(t, s, access.Operator, "r")
	tk.Status, tk.Assignee, tk.OneOff, tk.Removed, tk.Transcript = Paused, "writer-a", true, true, "/transcripts/writer-a"
	require.NoError(t, s.Store.Put(FolderOpen, tk))

	got, err := s.Resume(context.Background(), access.Operator, tk.ID)
	require.NoError(t, err)
	assert.Equal(t, Open, got.Status)
	assert.Empty(t, got.Assignee)
	assert.False(t, got.OneOff)
	assert.False(t, got.Removed)
	assert.Empty(t, got.Transcript, "the removed one-off's transcript is not the next run's")
}

func TestATaskTakenBackFromItsOneOffHasNoRunToPause(t *testing.T) {
	s, _ := service(t, opGrants("r"))
	tk := create(t, s, access.Operator, "r")
	tk.OneOff = true // what a failed handoff to a one-off leaves
	require.NoError(t, s.Store.Put(FolderOpen, tk))
	_, paused, err := s.PauseRun(tk.ID, "r")
	require.NoError(t, err)
	assert.False(t, paused)
	assert.Equal(t, Open, get(t, s, tk.ID).Status)
}

func TestRunOfIsTheTaskAOneOffWasStartedForWhileItRuns(t *testing.T) {
	ctx := context.Background()
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"configured"}, Account: "sub", Running: true}}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r", "configured"), fleet, headroomOf{"sub": true}, o)
	onAgent := create(t, s, access.Operator, "configured")
	run := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return get(t, s, onAgent.ID).Assignee == "bee" && get(t, s, run.ID).Assignee != "" })

	got, ok := s.RunOf("writer-a")
	require.True(t, ok)
	assert.Equal(t, run.ID, got.ID)
	_, ok = s.RunOf("bee")
	assert.False(t, ok, "a configured agent's session is not its task's alone")

	_, err := s.Report(ctx, access.Agent("writer-a"), run.ID, Report{Status: Done})
	require.NoError(t, err)
	_, ok = s.RunOf("writer-a")
	assert.False(t, ok, "a run that is over is no run")
}

func TestInReadsOneFolderAlone(t *testing.T) {
	s, _ := service(t, opGrants("r"))
	open := create(t, s, access.Operator, "r")
	over := create(t, s, access.Operator, "r")
	_, err := s.Cancel(context.Background(), access.Operator, over.ID, "")
	require.NoError(t, err)

	in, err := s.Store.In(FolderOpen)
	require.NoError(t, err)
	require.Len(t, in, 1)
	assert.Equal(t, open.ID, in[0].Task.ID)
	assert.Equal(t, FolderOpen, in[0].Folder)
	_, err = s.Store.In("../archive")
	assert.Error(t, err, "a folder is one word, never a path")
}

func TestRunOfFindsTheRunWhateverTheArchiveHolds(t *testing.T) {
	s, _ := service(t, opGrants("r"))
	for range 50 {
		over := create(t, s, access.Operator, "r")
		over.Status, over.Assignee, over.OneOff = Done, "writer-a", true // an earlier run of the same name, over
		require.NoError(t, s.Store.Put(FolderArchive, over))
	}
	run := create(t, s, access.Operator, "r")
	run.Status, run.Assignee, run.OneOff = Running, "writer-a", true
	require.NoError(t, s.Store.Put(FolderOpen, run))

	got, ok := s.RunOf("writer-a")
	require.True(t, ok)
	assert.Equal(t, run.ID, got.ID, "the live run, never an archived one of the same agent")
}

// A one-off's run is paused for a reason pao gives, such as its memory folder
// lost (ADR-0116 point 5), and the operator is told; an agent working no run
// pauses nothing.
func TestAOneOffsRunIsPausedForAGivenReason(t *testing.T) {
	ctx := context.Background()
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), &fakeFleet{}, headroomOf{"sub": true}, o)
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }
	tk := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })

	assert.False(t, d.PauseRunOf(ctx, "nobody", "a reason"))
	assert.True(t, d.PauseRunOf(ctx, "writer-a", "its memory folder is gone"))
	got := get(t, s, tk.ID)
	assert.Equal(t, Paused, got.Status)
	assert.Equal(t, "paused: its memory folder is gone; its one-off is stopped", got.Log[len(got.Log)-1].Text)
	require.Len(t, warned, 1)
	assert.Contains(t, warned[0], "is paused: its memory folder is gone. Resume it")
	assert.False(t, d.PauseRunOf(ctx, "writer-a", "again"), "a paused run is no run")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Removed })
}
