package harvest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

func write(t *testing.T, root, rel, content string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte(content), mode))
}

func newStore(t *testing.T, a access.Authorizer, opts ...Option) (*Store, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "harvest")
	return New(root, a, opts...), root
}

func workdir(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "wd")
	require.NoError(t, os.Mkdir(d, 0o700))
	return d
}

func harvest(t *testing.T, s *Store, agent string, tags []string, wd string) Manifest {
	t.Helper()
	m, err := s.Harvest(context.Background(), agent, "", Origin{User: "owner"}, tags, wd, access.Operator)
	require.NoError(t, err)
	return m
}

func paths(m Manifest) []string {
	var out []string
	for _, f := range m.Files {
		out = append(out, f.Path)
	}
	return out
}

func TestHarvestCopiesTheWorkdirIncludingHiddenAndNested(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "out.txt", "result", 0o600)
	write(t, wd, "deep/er/x.md", "x", 0o600)
	write(t, wd, ".git/HEAD", "ref: refs/heads/main", 0o600)
	write(t, wd, "run.sh", "#!/bin/sh", 0o700)
	s, _ := newStore(t, nil)

	m := harvest(t, s, "tmp-a", []string{"x"}, wd)

	assert.True(t, m.Complete)
	assert.Equal(t, []string{".git/HEAD", "deep/er/x.md", "out.txt", "run.sh"}, paths(m), "unpushed commits live in .git, so it is harvested too")
	assert.Equal(t, int64(len("ref: refs/heads/main")+1+len("result")+len("#!/bin/sh")), m.Bytes)
	got, err := s.Read(access.Operator, m.ID, "deep/er/x.md")
	require.NoError(t, err)
	assert.Equal(t, "x", string(got))
	assert.Equal(t, "operator", m.Requester)
	assert.Equal(t, "tmp-a", m.Agent)
}

func TestHarvestKeepsTheExecutableBit(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "run.sh", "x", 0o755)
	write(t, wd, "data", "x", 0o644)
	s, root := newStore(t, nil)
	m := harvest(t, s, "a", nil, wd)

	sh, err := os.Stat(filepath.Join(root, m.ID, "files", "run.sh"))
	require.NoError(t, err)
	assert.NotZero(t, sh.Mode()&0o100)
	data, err := os.Stat(filepath.Join(root, m.ID, "files", "data"))
	require.NoError(t, err)
	assert.Zero(t, data.Mode()&0o177, "the store is private to the node's user")
}

func TestSymlinksAndSpecialFilesAreNeverFollowedOrCopied(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret.txt")
	require.NoError(t, os.WriteFile(secret, []byte("do not copy"), 0o600))
	outsideDir := t.TempDir()
	write(t, outsideDir, "inner.txt", "inner secret", 0o600)

	wd := workdir(t)
	write(t, wd, "real.txt", "real", 0o600)
	require.NoError(t, os.Symlink(secret, filepath.Join(wd, "link-file")))
	require.NoError(t, os.Symlink(outsideDir, filepath.Join(wd, "link-dir")))
	require.NoError(t, syscall.Mkfifo(filepath.Join(wd, "pipe"), 0o600))
	s, root := newStore(t, nil)

	m := harvest(t, s, "a", nil, wd)

	assert.Equal(t, []string{"real.txt"}, paths(m))
	assert.True(t, m.Complete, "links are not outputs; they do not make the harvest incomplete")
	assert.Equal(t, 3, m.SkippedTotal)
	reasons := map[string]string{}
	for _, sk := range m.Skipped {
		reasons[sk.Path] = sk.Reason
	}
	assert.Equal(t, map[string]string{"link-file": "symlink", "link-dir": "symlink", "pipe": "not a regular file"}, reasons)

	var copied []string
	_ = filepath.WalkDir(filepath.Join(root, m.ID), func(p string, d os.DirEntry, _ error) error {
		if !d.IsDir() {
			copied = append(copied, filepath.Base(p))
		}
		return nil
	})
	assert.ElementsMatch(t, []string{"real.txt", "manifest.json"}, copied)
}

func TestOverTheLimitIsIncompleteAndSaysSo(t *testing.T) {
	wd := workdir(t)
	for _, n := range []string{"a", "b", "c", "d"} {
		write(t, wd, n, "12345", 0o600)
	}
	s, _ := newStore(t, nil, WithLimits(100, 12))

	m := harvest(t, s, "a", nil, wd)

	assert.False(t, m.Complete)
	assert.Equal(t, []string{"a", "b"}, paths(m), "as much as fits, in order")
	assert.Equal(t, int64(10), m.Bytes)
	assert.Equal(t, []Skip{{Path: "c", Reason: "over limit"}, {Path: "d", Reason: "over limit"}}, m.Skipped)
	assert.Contains(t, m.Summary(), "INCOMPLETE")
}

func TestFileCountLimit(t *testing.T) {
	wd := workdir(t)
	for i := 0; i < 5; i++ {
		write(t, wd, fmt.Sprintf("f%d", i), "x", 0o600)
	}
	s, _ := newStore(t, nil, WithLimits(3, 1<<20))
	m := harvest(t, s, "a", nil, wd)
	assert.False(t, m.Complete)
	assert.Len(t, m.Files, 3)
}

func TestExactlyAtTheLimitIsComplete(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "a", "12345", 0o600)
	write(t, wd, "b", "12345", 0o600)
	s, _ := newStore(t, nil, WithLimits(2, 10))
	m := harvest(t, s, "a", nil, wd)
	assert.True(t, m.Complete)
	assert.Len(t, m.Files, 2)
}

func TestSkippedPathsListedAreBoundedButCounted(t *testing.T) {
	wd := workdir(t)
	for i := 0; i < maxSkipped+10; i++ {
		require.NoError(t, os.Symlink("/nonexistent", filepath.Join(wd, fmt.Sprintf("l%03d", i))))
	}
	s, _ := newStore(t, nil)
	m := harvest(t, s, "a", nil, wd)
	assert.Len(t, m.Skipped, maxSkipped)
	assert.Equal(t, maxSkipped+10, m.SkippedTotal)
}

func TestAFailedHarvestIsNeverListedAndLeavesNoStaging(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read anything")
	}
	wd := workdir(t)
	write(t, wd, "a-ok", "x", 0o600)
	write(t, wd, "z-locked", "x", 0o000)
	s, root := newStore(t, nil)

	_, err := s.Harvest(context.Background(), "a", "", Origin{}, nil, wd, access.Operator)
	require.Error(t, err, "a file that cannot be read is an error, not a silent gap")

	list, err := s.List(access.Operator)
	require.NoError(t, err)
	assert.Empty(t, list)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	assert.Empty(t, entries, "the staging directory is removed")
}

func TestCancelledContextAbortsCleanly(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "a", "x", 0o600)
	s, root := newStore(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := s.Harvest(ctx, "a", "", Origin{}, nil, wd, access.Operator)
	require.Error(t, err)
	entries, _ := os.ReadDir(root)
	assert.Empty(t, entries)
}

func TestHarvestRefusesABadAgentName(t *testing.T) {
	s, root := newStore(t, nil)
	for _, name := range []string{"", "../x", "a/b", "A"} {
		_, err := s.Harvest(context.Background(), name, "", Origin{}, nil, workdir(t), access.Operator)
		require.Error(t, err, name)
	}
	_, err := os.Stat(root)
	assert.True(t, os.IsNotExist(err), "nothing was created")
}

func TestHarvestOfAMissingWorkdirFails(t *testing.T) {
	s, _ := newStore(t, nil)
	_, err := s.Harvest(context.Background(), "a", "", Origin{}, nil, filepath.Join(t.TempDir(), "nope"), access.Operator)
	require.Error(t, err, "a workdir that is gone is an error, so a caller never believes it was harvested")
}

func TestTwoHarvestsOfOneAgentGetDistinctIDs(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "a", "x", 0o600)
	fixed := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	s, _ := newStore(t, nil, WithClock(func() time.Time { return fixed }))
	a, b := harvest(t, s, "t", nil, wd), harvest(t, s, "t", nil, wd)
	assert.NotEqual(t, a.ID, b.ID)
	assert.True(t, strings.HasPrefix(a.ID, "t-20261113t120000z-"))
}

func TestTagsAreCopiedNotShared(t *testing.T) {
	wd := workdir(t)
	tags := []string{"x"}
	s, _ := newStore(t, nil)
	m := harvest(t, s, "a", tags, wd)
	tags[0] = "mutated"
	assert.Equal(t, []string{"x"}, m.Tags)
}

func TestRequesterIsRecorded(t *testing.T) {
	wd := workdir(t)
	s, _ := newStore(t, nil)
	m, err := s.Harvest(context.Background(), "a", "", Origin{}, nil, wd, access.Agent("boss"))
	require.NoError(t, err)
	assert.Equal(t, "agent:boss", m.Requester)
	m, err = s.Harvest(context.Background(), "a", "", Origin{}, nil, wd, access.Subject{})
	require.NoError(t, err)
	assert.Equal(t, "unknown", m.Requester)
}

// tagReader allows reading harvests whose tags include scope, for one agent.
type tagReader struct{ agent, scope string }

func (r tagReader) Allow(s access.Subject, a access.Action, res access.Resource) bool {
	if s.Kind == access.KindOperator {
		return true
	}
	if s.Kind != access.KindAgent || s.Name != r.agent || a != access.ReadHarvest {
		return false
	}
	for _, t := range res.Tags {
		if t == r.scope {
			return true
		}
	}
	return false
}

func TestDefaultIsOperatorOnly(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "f", "x", 0o600)
	s, _ := newStore(t, nil)
	m := harvest(t, s, "a", []string{"x"}, wd)

	_, err := s.Get(access.Agent("peer"), m.ID)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = s.Read(access.Agent("peer"), m.ID, "f")
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = s.Get(access.Subject{}, m.ID)
	assert.ErrorIs(t, err, ErrNotFound)
	list, err := s.List(access.Agent("peer"))
	require.NoError(t, err)
	assert.Empty(t, list)

	_, err = s.Get(access.Operator, m.ID)
	assert.NoError(t, err)
}

func TestReadsAreScopedBySlice(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "f", "x", 0o600)
	s, _ := newStore(t, tagReader{agent: "reader", scope: "team"})
	in := harvest(t, s, "in", []string{"team"}, wd)
	out := harvest(t, s, "out", []string{"other"}, wd)

	list, err := s.List(access.Agent("reader"))
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, in.ID, list[0].ID)

	_, err = s.Read(access.Agent("reader"), in.ID, "f")
	assert.NoError(t, err)
	_, err = s.Read(access.Agent("reader"), out.ID, "f")
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = s.Read(access.Agent("stranger"), in.ID, "f")
	assert.ErrorIs(t, err, ErrNotFound)

	all, err := s.List(access.Operator)
	require.NoError(t, err)
	assert.Len(t, all, 2)
}

func TestADeniedReadIsIndistinguishableFromAMissingOne(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "f", "x", 0o600)
	s, _ := newStore(t, nil)
	m := harvest(t, s, "a", nil, wd)
	peer := access.Agent("peer")

	_, denied := s.Get(peer, m.ID)
	_, missing := s.Get(peer, "a-20200101t000000z-000000")
	assert.Equal(t, missing, denied)
	_, deniedRead := s.Read(peer, m.ID, "f")
	_, missingRead := s.Read(peer, "a-20200101t000000z-000000", "f")
	assert.Equal(t, missingRead, deniedRead)
	_, missingPath := s.Read(access.Operator, m.ID, "nope")
	assert.Equal(t, missing, missingPath, "an unlisted path is also just not found")
}

func TestReadCannotReachOutsideTheHarvest(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "f", "x", 0o600)
	s, root := newStore(t, nil)
	m := harvest(t, s, "a", nil, wd)
	write(t, filepath.Dir(root), "outside.txt", "secret", 0o600)

	for _, p := range []string{"../manifest.json", "manifest.json", "../../outside.txt", "/etc/passwd", "f/../f", ""} {
		_, err := s.Read(access.Operator, m.ID, p)
		assert.ErrorIs(t, err, ErrNotFound, "path %q", p)
	}
	// A manifest outside the store that names itself by a traversal id: only
	// the id check stands between Get and it.
	planted := filepath.Join(filepath.Dir(root), "planted")
	require.NoError(t, os.MkdirAll(planted, 0o700))
	write(t, planted, "manifest.json", `{"id":"../planted","agent":"a","files":[]}`, 0o600)

	for _, id := range []string{"../a", "..", ".", "", "a/b", ".partial-x", "../planted"} {
		_, err := s.Get(access.Operator, id)
		assert.ErrorIs(t, err, ErrNotFound, "id %q", id)
	}
}

func TestListIsNewestFirstAndIgnoresStaging(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "f", "x", 0o600)
	clock := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	s, root := newStore(t, nil, WithClock(func() time.Time { clock = clock.Add(time.Minute); return clock }))
	first := harvest(t, s, "a", nil, wd)
	second := harvest(t, s, "b", nil, wd)
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".partial-crashed", "files"), 0o700))

	list, err := s.List(access.Operator)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, second.ID, list[0].ID)
	assert.Equal(t, first.ID, list[1].ID)
}

func TestListOnAnEmptyOrMissingStoreIsEmpty(t *testing.T) {
	s, _ := newStore(t, nil)
	list, err := s.List(access.Operator)
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestDeleteIsOperatorOnly(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "f", "x", 0o600)
	s, root := newStore(t, tagReader{agent: "reader", scope: "team"})
	m := harvest(t, s, "a", []string{"team"}, wd)

	require.ErrorIs(t, s.Delete(access.Agent("reader"), m.ID), ErrNotFound, "an agent that can read cannot delete")
	assert.DirExists(t, filepath.Join(root, m.ID))

	require.NoError(t, s.Delete(access.Operator, m.ID))
	assert.NoDirExists(t, filepath.Join(root, m.ID))
	assert.ErrorIs(t, s.Delete(access.Operator, m.ID), ErrNotFound)
}

func TestDeleteWithATraversalIDRemovesNothingElse(t *testing.T) {
	s, root := newStore(t, nil)
	require.NoError(t, os.MkdirAll(root, 0o700))
	victim := filepath.Join(filepath.Dir(root), "victim")
	require.NoError(t, os.MkdirAll(victim, 0o700))

	assert.ErrorIs(t, s.Delete(access.Operator, "../victim"), ErrNotFound)
	assert.DirExists(t, victim)
}

func TestSummary(t *testing.T) {
	m := Manifest{ID: "a-1", Agent: "a", Complete: true, Bytes: 7}
	for i := 0; i < 25; i++ {
		m.Files = append(m.Files, File{Path: fmt.Sprintf("f%02d", i), Size: 1})
	}
	got := m.Summary()
	assert.Contains(t, got, `harvested 25 file(s), 7 bytes, from "a" as a-1`)
	assert.Contains(t, got, "f19 (1 bytes)")
	assert.NotContains(t, got, "f20")
	assert.Contains(t, got, "... and 5 more")
	assert.NotContains(t, got, "INCOMPLETE")
}

// A profile's lineage is the harvests of agents spawned from it, newest first:
// those that record the profile, and older ones, which record none, whose
// agent has a name generated from it (ADR-0089). Only those who may read.
func TestALineageIsTheHarvestsOfOneProfileTheReaderMayRead(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "f", "x", 0o600)
	clock := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	s, _ := newStore(t, tagReader{agent: "reader", scope: "team"}, WithClock(func() time.Time { clock = clock.Add(time.Minute); return clock }))
	of := func(agent, profile string, tags ...string) Manifest {
		t.Helper()
		m, err := s.Harvest(context.Background(), agent, profile, Origin{User: "owner"}, tags, wd, access.Operator)
		require.NoError(t, err)
		return m
	}
	old := of("writer-0a1b2c", "", "team")
	named := of("scribe", "writer", "team")
	of("scribe-old", "", "team")          // no profile recorded, and no generated name
	of("writer-0a1b2c", "editor", "team") // another profile's, though the name looks like writer's
	of("writer-x-0a1b2c", "", "team")     // a name generated from profile writer-x
	of("writerz-0a1b2c", "", "team")
	hidden := of("writer-ffffff", "writer", "other")
	latest := of("writer-123abc", "writer", "team")

	ids := func(ms []Manifest) []string {
		var out []string
		for _, m := range ms {
			out = append(out, m.ID)
		}
		return out
	}
	got, err := s.Lineage(access.Agent("reader"), "writer")
	require.NoError(t, err)
	assert.Equal(t, []string{latest.ID, named.ID, old.ID}, ids(got))
	assert.Equal(t, "writer", got[0].Profile, "the profile is recorded")

	got, err = s.Lineage(access.Operator, "writer")
	require.NoError(t, err)
	assert.Equal(t, []string{latest.ID, hidden.ID, named.ID, old.ID}, ids(got), "the operator reads them all")

	got, err = s.Lineage(access.Agent("stranger"), "writer")
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestAGeneratedNameIsTheProfileADashAndSixHexDigits(t *testing.T) {
	assert.True(t, GeneratedFrom("writer-0a1b2c", "writer"))
	assert.True(t, GeneratedFrom("a-b-0a1b2c", "a-b"))
	for _, name := range []string{"writer", "writer-", "writer-0a1b2", "writer-0a1b2c3", "writer-0A1B2C", "writer-0a1b2g", "writerx-0a1b2c", "a-b-0a1b2c"} {
		assert.False(t, GeneratedFrom(name, "writer"), name)
	}
	assert.False(t, GeneratedFrom("a-b-0a1b2c", "a"), "profile a's names have only six hex digits after the dash")
}

// A harvest is restored into an empty directory as it was taken: every file,
// nested ones and hidden ones, each with its mode (ADR-0089).
func TestARestoreMakesTheHarvestedWorkdirAgain(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "out.txt", "result", 0o600)
	write(t, wd, "deep/er/x.md", "x", 0o600)
	write(t, wd, ".git/HEAD", "ref: refs/heads/main", 0o600)
	write(t, wd, "run.sh", "#!/bin/sh", 0o700)
	s, _ := newStore(t, nil)
	m := harvest(t, s, "a", nil, wd)

	dst := t.TempDir()
	got, err := s.Restore(access.Operator, m.ID, dst)
	require.NoError(t, err)
	assert.Equal(t, m.ID, got.ID)
	for rel, want := range map[string]string{"out.txt": "result", "deep/er/x.md": "x", ".git/HEAD": "ref: refs/heads/main", "run.sh": "#!/bin/sh"} {
		b, err := os.ReadFile(filepath.Join(dst, filepath.FromSlash(rel)))
		require.NoError(t, err, rel)
		assert.Equal(t, want, string(b), rel)
	}
	info, err := os.Stat(filepath.Join(dst, "run.sh"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	info, err = os.Stat(filepath.Join(dst, "out.txt"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	_, err = s.Restore(access.Operator, m.ID, dst)
	assert.Error(t, err, "never over a file already there")
}

// A restore is the reader's: one who may not read the harvest finds none, and
// nothing is written.
func TestARestoreIsScopedLikeARead(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "f", "x", 0o600)
	s, _ := newStore(t, tagReader{agent: "reader", scope: "team"})
	in := harvest(t, s, "in", []string{"team"}, wd)
	out := harvest(t, s, "out", []string{"other"}, wd)

	dst := t.TempDir()
	_, err := s.Restore(access.Agent("reader"), out.ID, dst)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = s.Restore(access.Agent("stranger"), in.ID, dst)
	assert.ErrorIs(t, err, ErrNotFound)
	entries, err := os.ReadDir(dst)
	require.NoError(t, err)
	assert.Empty(t, entries)
	_, err = s.Restore(access.Agent("reader"), in.ID, dst)
	assert.NoError(t, err)
}

// Nothing a restore writes lands outside the directory it restores into,
// whatever the manifest lists, and a link in the store is not followed.
func TestARestoreWritesNothingOutsideItsDirectory(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "f", "x", 0o600)
	s, root := newStore(t, nil)
	m := harvest(t, s, "a", nil, wd)
	base := t.TempDir()
	dst := filepath.Join(base, "dst")

	for _, bad := range []string{"../escape", "/abs", "a/../../escape"} {
		require.NoError(t, os.RemoveAll(dst))
		require.NoError(t, os.Mkdir(dst, 0o700))
		tampered := m
		tampered.Files = []File{{Path: bad, Size: 1}}
		require.NoError(t, writeManifest(filepath.Join(root, m.ID, "manifest.json"), tampered))
		_, err := s.Restore(access.Operator, m.ID, dst)
		assert.Error(t, err, bad)
		assert.NoFileExists(t, filepath.Join(base, "escape"), bad)
	}

	secret := filepath.Join(base, "secret")
	require.NoError(t, os.WriteFile(secret, []byte("not the harvest's"), 0o600))
	require.NoError(t, os.Remove(filepath.Join(root, m.ID, "files", "f")))
	require.NoError(t, os.Symlink(secret, filepath.Join(root, m.ID, "files", "f")))
	require.NoError(t, writeManifest(filepath.Join(root, m.ID, "manifest.json"), m))
	require.NoError(t, os.RemoveAll(dst))
	require.NoError(t, os.Mkdir(dst, 0o700))
	_, err := s.Restore(access.Operator, m.ID, dst)
	assert.Error(t, err, "a link in the store is not followed")
	assert.NoFileExists(t, filepath.Join(dst, "f"))
}

// grantsOf is a fixed set of grants, as the node's grants file holds them.
type grantsOf []access.Grant

func (g grantsOf) Of(s access.Subject) []access.Grant {
	var out []access.Grant
	for _, x := range g {
		if x.Subject == s {
			out = append(out, x)
		}
	}
	return out
}

// A harvest that carries no tags, as one a restart left of an agent pao had no
// record of, is the operator's alone to read (ADR-0084): no grant can name it
// by tag, so under the node's access matrix the operator reads it all the same,
// and no one else does. A tagged one is read as its grants say.
func TestAnUntaggedHarvestIsTheOperatorsToReadUnderTheAccessMatrix(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "f", "x", 0o600)
	auth := access.Matrix{Grants: grantsOf{
		{Subject: access.Operator, Kind: access.ResourceAgent, Tag: "owner"},
		{Subject: access.Agent("peer"), Kind: access.ResourceAgent, Tag: "owner"},
	}}
	s, _ := newStore(t, auth)
	tagged := harvest(t, s, "tagged", []string{"owner"}, wd)
	untagged := harvest(t, s, "left", nil, wd)
	other := harvest(t, s, "other", []string{"elsewhere"}, wd)

	list, err := s.List(access.Operator)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{tagged.ID, untagged.ID}, ids(list), "the untagged one is listed; a tag no grant names is not")
	_, err = s.Get(access.Operator, untagged.ID)
	assert.NoError(t, err)
	_, err = s.Read(access.Operator, untagged.ID, "f")
	assert.NoError(t, err)
	dst := t.TempDir()
	_, err = s.Restore(access.Operator, untagged.ID, dst)
	assert.NoError(t, err)
	_, err = s.Get(access.Operator, other.ID)
	assert.ErrorIs(t, err, ErrNotFound, "the operator is granted no more than it was given (ADR-0012)")

	peer, err := s.List(access.Agent("peer"))
	require.NoError(t, err)
	assert.Equal(t, []string{tagged.ID}, ids(peer), "an agent never reads an untagged harvest")
	_, err = s.Get(access.Agent("peer"), untagged.ID)
	assert.ErrorIs(t, err, ErrNotFound)
}

func ids(ms []Manifest) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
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

func TestRetainKeepsATranscriptBesideTheFilesForAudit(t *testing.T) {
	wd := workdir(t)
	write(t, wd, "out.txt", "result", 0o600)
	s, root := newStore(t, nil)
	m := harvest(t, s, "rev-1", nil, wd)
	tr := filepath.Join(t.TempDir(), "session.jsonl")
	require.NoError(t, os.WriteFile(tr, []byte(`{"role":"assistant"}`+"\n"), 0o600))

	require.NoError(t, s.Retain(m.ID, tr))

	got, err := s.ReadTranscript(access.Operator, m.ID)
	require.NoError(t, err)
	assert.Equal(t, `{"role":"assistant"}`+"\n", string(got))
	again, err := s.Get(access.Operator, m.ID)
	require.NoError(t, err)
	require.NotNil(t, again.Transcript)
	assert.Equal(t, int64(len(got)), *again.Transcript)
	assert.Equal(t, []string{"out.txt"}, paths(again), "the transcript is not one of the files a restore would copy")
	assert.NoFileExists(t, filepath.Join(root, m.ID, "files", "transcript"))
}

func TestRetainRefusesWhatIsNotARegularFile(t *testing.T) {
	s, _ := newStore(t, nil)
	m := harvest(t, s, "rev-2", nil, workdir(t))
	assert.Error(t, s.Retain(m.ID, filepath.Join(t.TempDir(), "missing")))
	assert.Error(t, s.Retain(m.ID, t.TempDir()))
	_, err := s.ReadTranscript(access.Operator, m.ID)
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestRetainAgainKeepsTheFirstCopyReadable(t *testing.T) {
	s, _ := newStore(t, nil)
	m := harvest(t, s, "rev-3", nil, workdir(t))
	tr := filepath.Join(t.TempDir(), "session.jsonl")
	require.NoError(t, os.WriteFile(tr, []byte("first\n"), 0o600))
	require.NoError(t, s.Retain(m.ID, tr))

	assert.Error(t, s.Retain(m.ID, tr), "a second write is rejected")

	got, err := s.ReadTranscript(access.Operator, m.ID)
	require.NoError(t, err)
	assert.Equal(t, "first\n", string(got))
}

func TestHarvestProfileAndHistoricalLineage(t *testing.T) {
	s, root := newStore(t, nil)
	m, err := s.Harvest(t.Context(), "writer-123abc", "writer", Origin{Seed: "parent"}, []string{"reports"}, workdir(t), access.Operator)
	require.NoError(t, err)
	path := filepath.Join(root, m.ID, "manifest.json")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"profile"`)
	assert.NotContains(t, string(data), `"recipe"`)

	// A historical name and even a matching generated name cannot override
	// an explicit origin. Migration can assign a different profile.
	m.Profile, m.LegacyOrigin = "", "writer"
	require.NoError(t, writeManifest(path, m))
	ms, err := s.Lineage(access.Operator, "writer")
	require.NoError(t, err)
	assert.Empty(t, ms)
	old, err := s.Get(access.Operator, m.ID)
	require.NoError(t, err)
	assert.Equal(t, "writer", old.LegacyOrigin)
	old.Profile = "editor"
	require.NoError(t, writeManifest(path, old))
	ms, err = s.Lineage(access.Operator, "editor")
	require.NoError(t, err)
	require.Len(t, ms, 1)
	assert.Equal(t, "parent", ms[0].Seed)
	assert.Equal(t, m.Agent, ms[0].Agent)
	assert.False(t, ms[0].InLineage("writer"))
	assert.True(t, ms[0].InLineage("editor"))
}

func TestHistoricalOriginIsReadWithoutReintroducingTheOldAPIField(t *testing.T) {
	var m Manifest
	require.NoError(t, json.Unmarshal([]byte(`{"id":"h","recipe":"old","agent":"writer-123abc"}`), &m))
	assert.Equal(t, "old", m.LegacyOrigin)
	assert.False(t, m.InLineage("writer"))
	data, err := json.Marshal(m)
	require.NoError(t, err)
	assert.NotContains(t, string(data), `"recipe"`)
	var restored Manifest
	require.NoError(t, json.Unmarshal(data, &restored))
	assert.Equal(t, m, restored)
}

func TestHarvestOwnershipDoesNotRequireTags(t *testing.T) {
	s, _ := newStore(t, tagReader{agent: "reader", scope: "team"})
	own := harvest(t, s, "worker", nil, workdir(t))
	_, err := s.Get(access.Person("owner"), own.ID)
	require.NoError(t, err)
	_, err = s.Get(access.Person("other"), own.ID)
	require.ErrorIs(t, err, ErrNotFound)
	old, err := s.Harvest(t.Context(), "worker", "", Origin{}, []string{"team"}, workdir(t), access.Operator)
	require.NoError(t, err)
	for _, who := range []access.Subject{access.Person("owner"), access.Agent("reader")} {
		_, err = s.Get(who, old.ID)
		require.ErrorIs(t, err, ErrNotFound)
	}
}
