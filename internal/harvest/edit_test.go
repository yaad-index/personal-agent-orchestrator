package harvest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

func edited(t *testing.T, opts ...Option) (*Store, string, Manifest) {
	t.Helper()
	wd := workdir(t)
	write(t, wd, "notes.md", "day one", 0o600)
	write(t, wd, "src/main.go", "package main", 0o600)
	s, root := newStore(t, nil, opts...)
	return s, root, harvest(t, s, "a", nil, wd)
}

func TestAHarvestRecordsTheHarvestItsWorkdirWasMadeFrom(t *testing.T) {
	s, _ := newStore(t, nil)
	m, err := s.Harvest(context.Background(), "a", "writer", Origin{Seed: "writer-1", Fresh: true}, nil, workdir(t), access.Operator)
	require.NoError(t, err)
	got, err := s.Get(access.Operator, m.ID)
	require.NoError(t, err)
	assert.Equal(t, "writer-1", got.Seed)
	assert.False(t, got.Fresh, "a seeded workdir is not fresh")
	assert.Empty(t, got.Changes, "what the run left, unchanged")
	assert.False(t, got.Curated())
}

func TestAnAddedFileIsReadRestoredAndMarksTheHarvestChanged(t *testing.T) {
	at := time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC)
	s, root, m := edited(t)
	s.now = func() time.Time { return at }

	got, err := s.AddFile(access.Operator, m.ID, "docs/plan.md", strings.NewReader("the plan"))
	require.NoError(t, err)
	assert.Equal(t, []string{"notes.md", "src/main.go", "docs/plan.md"}, paths(got))
	assert.Equal(t, m.Bytes+8, got.Bytes)
	assert.Equal(t, []Change{{Time: at, By: "operator", Op: ChangeAdd, Path: "docs/plan.md"}}, got.Changes)
	assert.True(t, got.Curated())
	require.NotNil(t, got.Files[2].Added, "the added file is told apart from the run's own")
	assert.Equal(t, at, *got.Files[2].Added)
	assert.Nil(t, got.Files[0].Added)

	again, err := s.Get(access.Operator, m.ID)
	require.NoError(t, err)
	assert.Equal(t, got, again, "the manifest on disk is the one returned")
	b, err := s.Read(access.Operator, m.ID, "docs/plan.md")
	require.NoError(t, err)
	assert.Equal(t, "the plan", string(b))

	dst := t.TempDir()
	_, err = s.Restore(access.Operator, m.ID, dst)
	require.NoError(t, err)
	b, err = os.ReadFile(filepath.Join(dst, "docs", "plan.md"))
	require.NoError(t, err)
	assert.Equal(t, "the plan", string(b), "a seed from it gets the added file")
	assert.NoFileExists(t, filepath.Join(root, m.ID, ".manifest.json.new"))
}

func TestAFileIsNeverAddedOverAnother(t *testing.T) {
	s, root, m := edited(t)
	for _, p := range []string{"notes.md", "src", "notes.md/x", "src/main.go/x"} {
		_, err := s.AddFile(access.Operator, m.ID, p, strings.NewReader("new"))
		assert.ErrorIs(t, err, ErrExists, p)
	}
	b, err := os.ReadFile(filepath.Join(root, m.ID, "files", "notes.md"))
	require.NoError(t, err)
	assert.Equal(t, "day one", string(b))
	got, err := s.Get(access.Operator, m.ID)
	require.NoError(t, err)
	assert.Equal(t, m, got)
}

func TestAnEmptyDirectoryTheRunLeftGivesWayToAnAddedFile(t *testing.T) {
	wd := workdir(t)
	require.NoError(t, os.MkdirAll(filepath.Join(wd, "empty"), 0o700))
	write(t, wd, "full/x", "x", 0o600)
	s, root := newStore(t, nil)
	m := harvest(t, s, "a", nil, wd)

	_, err := s.AddFile(access.Operator, m.ID, "empty", strings.NewReader("a file"))
	require.NoError(t, err)
	b, err := os.ReadFile(filepath.Join(root, m.ID, "files", "empty"))
	require.NoError(t, err)
	assert.Equal(t, "a file", string(b))
	_, err = s.AddFile(access.Operator, m.ID, "full", strings.NewReader("a file"))
	assert.ErrorIs(t, err, ErrExists, "a directory holding a file it lists stays")
	assert.FileExists(t, filepath.Join(root, m.ID, "files", "full", "x"))
}

func TestAFileIsAddedOnlyInsideTheHarvest(t *testing.T) {
	s, root, m := edited(t)
	for _, p := range []string{"", ".", "..", "../x", "/etc/x", "a/../b", "a//b", "a/", "./a", `a\b`} {
		_, err := s.AddFile(access.Operator, m.ID, p, strings.NewReader("x"))
		assert.ErrorIs(t, err, ErrBadPath, "%q", p)
	}
	assert.NoFileExists(t, filepath.Join(root, m.ID, "x"))
	assert.NoFileExists(t, filepath.Join(root, "x"))
}

func TestAFileOverTheLimitsIsNotAdded(t *testing.T) {
	s, root, m := edited(t, WithLimits(3, 30))
	_, err := s.AddFile(access.Operator, m.ID, "big", strings.NewReader(strings.Repeat("x", 30)))
	assert.ErrorIs(t, err, ErrTooBig)
	assert.NoFileExists(t, filepath.Join(root, m.ID, "files", "big"), "nothing is left of it")

	_, err = s.AddFile(access.Operator, m.ID, "fits", strings.NewReader(strings.Repeat("x", 30-int(m.Bytes))))
	require.NoError(t, err, "exactly up to the byte limit")
	_, err = s.AddFile(access.Operator, m.ID, "more", strings.NewReader(""))
	assert.ErrorIs(t, err, ErrTooBig, "over the file limit")
	got, err := s.Get(access.Operator, m.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"notes.md", "src/main.go", "fits"}, paths(got))
}

func TestADeletedFileIsGoneFromTheHarvestAndItsSeeds(t *testing.T) {
	s, root, m := edited(t)
	got, err := s.DeleteFile(access.Operator, m.ID, "src/main.go")
	require.NoError(t, err)
	assert.Equal(t, []string{"notes.md"}, paths(got))
	assert.Equal(t, int64(len("day one")), got.Bytes)
	require.Len(t, got.Changes, 1)
	assert.Equal(t, Change{Time: got.Changes[0].Time, By: "operator", Op: ChangeDelete, Path: "src/main.go"}, got.Changes[0])
	assert.True(t, got.Curated(), "what the run left is no longer all there")
	assert.NoDirExists(t, filepath.Join(root, m.ID, "files", "src"), "the directory it emptied goes too")
	_, err = s.AddFile(access.Operator, m.ID, "src", strings.NewReader("now a file"))
	require.NoError(t, err)
	_, err = s.DeleteFile(access.Operator, m.ID, "src")
	require.NoError(t, err)

	_, err = s.Read(access.Operator, m.ID, "src/main.go")
	assert.ErrorIs(t, err, ErrNotFound)
	dst := t.TempDir()
	_, err = s.Restore(access.Operator, m.ID, dst)
	require.NoError(t, err)
	assert.NoFileExists(t, filepath.Join(dst, "src", "main.go"))

	_, err = s.DeleteFile(access.Operator, m.ID, "src/main.go")
	assert.ErrorIs(t, err, ErrNotFound, "only a file it lists")
	_, err = s.DeleteFile(access.Operator, m.ID, "../"+m.ID+"/manifest.json")
	assert.ErrorIs(t, err, ErrNotFound)
	assert.FileExists(t, filepath.Join(root, m.ID, "manifest.json"))
}

func TestALabelNamesTheHarvestWithoutChangingIt(t *testing.T) {
	s, _, m := edited(t)
	got, err := s.SetLabel(access.Operator, m.ID, "  first draft  ")
	require.NoError(t, err)
	assert.Equal(t, "first draft", got.Label)
	require.Len(t, got.Changes, 1, "a name is recorded")
	assert.Equal(t, Change{Time: got.Changes[0].Time, By: "operator", Op: ChangeLabel, Label: "first draft"}, got.Changes[0])
	assert.False(t, got.Curated(), "but changes nothing a seed restores")
	assert.Equal(t, m.ID, got.ID)

	for _, bad := range []string{strings.Repeat("x", MaxLabel+1), "two\nlines"} {
		_, err = s.SetLabel(access.Operator, m.ID, bad)
		assert.ErrorIs(t, err, ErrBadLabel)
	}
	_, err = s.SetLabel(access.Operator, m.ID, strings.Repeat("é", MaxLabel))
	require.NoError(t, err, "counted in characters")

	got, err = s.SetLabel(access.Operator, m.ID, "")
	require.NoError(t, err)
	assert.Empty(t, got.Label)
	assert.Equal(t, ChangeLabel, got.Changes[len(got.Changes)-1].Op)
	assert.Empty(t, got.Changes[len(got.Changes)-1].Label, "taken away")
}

func TestOnlyTheOperatorChangesAHarvest(t *testing.T) {
	s, _, m := edited(t)
	for _, who := range []access.Subject{access.Agent("a"), {}} {
		_, err := s.AddFile(who, m.ID, "x", strings.NewReader("x"))
		assert.ErrorIs(t, err, ErrNotFound)
		_, err = s.DeleteFile(who, m.ID, "notes.md")
		assert.ErrorIs(t, err, ErrNotFound)
		_, err = s.SetLabel(who, m.ID, "x")
		assert.ErrorIs(t, err, ErrNotFound)
	}
	got, err := s.Get(access.Operator, m.ID)
	require.NoError(t, err)
	assert.Equal(t, m, got)

	_, err = s.AddFile(access.Operator, "nope", "x", strings.NewReader("x"))
	assert.ErrorIs(t, err, ErrNotFound)
}
