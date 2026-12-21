package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

func mountConfig() config.Orchestrator {
	return config.Orchestrator{Tags: map[string]config.Bundle{
		"data-ro":  {Mounts: []config.TagMount{{Folder: "/srv/data", Mode: config.MountReadOnly}}},
		"data-rw":  {Mounts: []config.TagMount{{Folder: "/srv/data", Mode: config.MountReadWrite}}},
		"data-any": {Mounts: []config.TagMount{{Folder: "/srv/data", Mode: config.MountReadWrite, Concurrent: true}}},
		"docs":     {Mounts: []config.TagMount{{Folder: "/srv/docs", Mode: config.MountReadOnly}}},
	}}
}

// A confined agent sees every tag's folder hidden at its own path, and its
// own mounted inside its home, read-write or read-only (ADR-0112 points 1, 2
// and 7, ADR-0121 point 5).
func TestAConfinedAgentSeesOnlyItsTagsFoldersInsideItsHome(t *testing.T) {
	tm := newTagMounts(mountConfig())
	home := t.TempDir()
	spec := confine.Spec{Mask: []string{"/state"}, Keep: []string{home}}
	require.NoError(t, tm.apply(&spec, home, tm.of([]string{"data-rw", "data-ro"})))
	assert.Equal(t, []string{"/state", "/srv/data", "/srv/docs"}, spec.Mask, "every folder hidden at its own path, its own too")
	assert.Equal(t, []string{home}, spec.Keep)
	assert.Equal(t, []confine.Place{{From: "/srv/data", At: filepath.Join(home, "data"), Write: true}}, spec.Places, "read-write wins, inside the home")
	assert.DirExists(t, filepath.Join(home, "data"), "the place it goes is made")
	assert.Empty(t, spec.ReadOnly)

	spec = confine.Spec{}
	require.NoError(t, tm.apply(&spec, home, tm.of([]string{"docs"})))
	assert.Equal(t, []confine.Place{{From: "/srv/docs", At: filepath.Join(home, "docs")}}, spec.Places, "read-only")

	spec = confine.Spec{}
	require.NoError(t, tm.apply(&spec, home, nil))
	assert.Equal(t, []string{"/srv/data", "/srv/docs"}, spec.Mask, "an agent with no mount tag sees none of them")
	assert.Empty(t, spec.Places)
}

// A tag's at puts its folder elsewhere in the home.
func TestAMountGoesWhereItsTagSays(t *testing.T) {
	o := config.Orchestrator{Tags: map[string]config.Bundle{
		"vault": {Mounts: []config.TagMount{{Folder: "/srv/vault", Mode: config.MountReadWrite, At: "notes/vault"}}},
	}}
	tm := newTagMounts(o)
	home := t.TempDir()
	spec := confine.Spec{}
	require.NoError(t, tm.apply(&spec, home, tm.of([]string{"vault"})))
	assert.Equal(t, []confine.Place{{From: "/srv/vault", At: filepath.Join(home, "notes", "vault"), Write: true}}, spec.Places)
}

// The place a mount goes that already holds the agent's own files, or a
// file, is refused, so a mount never hides them; an empty one is used.
func TestAMountNeverHidesWhatIsAlreadyInTheHome(t *testing.T) {
	tm := newTagMounts(mountConfig())
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, "data"), 0o700))
	require.NoError(t, tm.apply(&confine.Spec{}, home, tm.of([]string{"data-rw"})), "an empty folder there is the mount's place")

	require.NoError(t, os.WriteFile(filepath.Join(home, "data", "mine.txt"), []byte("x"), 0o600))
	err := tm.apply(&confine.Spec{}, home, tm.of([]string{"data-rw"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the agent's own files are there")
	assert.FileExists(t, filepath.Join(home, "data", "mine.txt"), "nothing of it is removed")

	require.NoError(t, os.WriteFile(filepath.Join(home, "docs"), []byte("x"), 0o600))
	err = tm.apply(&confine.Spec{}, home, tm.of([]string{"docs"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a folder")
}

// An agent that would run unconfined does not start carrying a mount tag, and
// says which (point 5).
func TestAnUnconfinedAgentCarryingAMountTagDoesNotStart(t *testing.T) {
	tm := newTagMounts(mountConfig())
	assert.NoError(t, refuseUnconfined(core.Profile{Name: "a"}, tm.of([]string{"plain"})))
	err := refuseUnconfined(core.Profile{Name: "a"}, tm.of([]string{"docs", "data-rw", "data-ro"}))
	assert.EqualError(t, err, `agent "a" carries data-ro, data-rw, docs, which mounts folders only into a confined agent, and it would run unconfined: confine it or drop the tag`)
}

// One agent at a time holds a folder read-write, unless every tag that mounts
// it read-write allows more; readers are never held back (point 3).
func TestAReadWriteFolderIsHeldByOneAgentAtATime(t *testing.T) {
	tm := newTagMounts(mountConfig())
	require.NoError(t, tm.claim("a", "/home/a", tm.of([]string{"data-rw"})))
	assert.ErrorContains(t, tm.claim("b", "/home/b", tm.of([]string{"data-rw"})), `folder /srv/data is held read-write by agent "a", and one agent at a time holds it read-write: agent "b" waits until it lets go`)
	assert.ErrorContains(t, tm.claim("c", "/home/c", tm.of([]string{"data-any"})), `held read-write by agent "a"`, "a concurrent writer does not join one held alone")
	require.NoError(t, tm.claim("r", "/home/r", tm.of([]string{"data-ro"})), "a reader is not held back")
	require.NoError(t, tm.claim("a", "/home/a", tm.of([]string{"data-rw"})), "its own claim again is no conflict")
	assert.NotContains(t, tm.held, "b", "a refused claim holds nothing")

	tm.release("a")
	require.NoError(t, tm.claim("c", "/home/c", tm.of([]string{"data-any"})))
	require.NoError(t, tm.claim("d", "/home/d", tm.of([]string{"data-any"})), "concurrent writers share it")
	assert.ErrorContains(t, tm.claim("b", "/home/b", tm.of([]string{"data-rw"})), `folder /srv/data is held read-write by agent "c", so agent "b" cannot hold it read-write alone`)
	tm.release("c")
	tm.release("d")
	require.NoError(t, tm.claim("b", "/home/b", tm.of([]string{"data-rw"})))
}

// A running agent that loses a tag loses its folder at once, through its
// namespace: unmounted when no tag it carries names it, made read-only when
// one gives it only so (point 6). A tag it gained waits for its next start.
func TestALostTagsFolderIsTakenBackAtOnce(t *testing.T) {
	tm := newTagMounts(mountConfig())
	type call struct {
		op, path string
		pid      int
	}
	var calls []call
	tm.unmount = func(pid int, path string) error { calls = append(calls, call{"unmount", path, pid}); return nil }
	tm.readOnly = func(pid int, path string) error { calls = append(calls, call{"ro", path, pid}); return nil }
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, nsPidFile), []byte("4242"), 0o600))

	require.NoError(t, tm.retag("nobody", dir, nil), "an agent holding nothing has nothing to take back")
	require.NoError(t, tm.claim("a", "/home/a", tm.of([]string{"data-rw", "docs"})))
	require.NoError(t, tm.retag("a", dir, []string{"data-rw", "docs"}))
	assert.Empty(t, calls, "nothing lost, nothing done")

	require.NoError(t, tm.retag("a", dir, []string{"data-ro"}))
	assert.ElementsMatch(t, []call{{"ro", "/home/a/data", 4242}, {"unmount", "/home/a/docs", 4242}}, calls, "where they are mounted, inside its home")
	assert.Equal(t, []config.Mount{{Folder: "/srv/data", At: "data", Tags: []string{"data-ro"}}}, tm.held["a"])
	require.NoError(t, tm.claim("b", "/home/b", tm.of([]string{"data-rw"})), "it no longer holds it read-write")

	calls = nil
	tm.release("b")
	require.NoError(t, tm.retag("a", dir, []string{"data-ro", "docs"}))
	assert.Empty(t, calls, "a gained tag's folder waits for the next start")
	assert.Equal(t, []config.Mount{{Folder: "/srv/data", At: "data", Tags: []string{"data-ro"}}}, tm.held["a"])

	require.NoError(t, tm.retag("a", dir, nil))
	assert.Equal(t, []call{{"unmount", "/home/a/data", 4242}}, calls, "a later change still finds the home")
}

// A folder that cannot be taken back is said, and nothing is let go of.
func TestAFolderThatCannotBeTakenBackIsSaid(t *testing.T) {
	tm := newTagMounts(mountConfig())
	require.NoError(t, tm.claim("a", "/home/a", tm.of([]string{"data-rw"})))
	assert.ErrorContains(t, tm.retag("a", t.TempDir(), nil), `agent "a"'s namespace cannot be found`)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, nsPidFile), []byte("x"), 0o600))
	assert.ErrorContains(t, tm.retag("a", dir, nil), `agent "a"'s namespace cannot be found`)
	require.NoError(t, os.WriteFile(filepath.Join(dir, nsPidFile), []byte("4242\n"), 0o600))
	tm.unmount = func(int, string) error { return errors.New("busy") }
	assert.EqualError(t, tm.retag("a", dir, nil), "busy")
	assert.Equal(t, "a", tm.writer["/srv/data"], "still held: the caller stops the agent")
}

// A tag change that takes a tag away asks for the agent's folders back with
// the tags it keeps; one that only adds does not (point 6).
func TestATagLostTakesItsFoldersBack(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "t", Tags: []string{"data-rw", "docs"}}, registry.TempInfo{}))
	var got [][]string
	a := agentTagger{reg: reg, unmount: func(_ context.Context, agent string, tags []string) {
		assert.Equal(t, "t", agent)
		got = append(got, tags)
	}}
	_, err := a.ChangeAgentTags(context.Background(), "t", local.TagChangeJSON{Add: []string{"books"}})
	require.NoError(t, err)
	assert.Empty(t, got, "a tag gained takes nothing back")
	_, err = a.ChangeAgentTags(context.Background(), "t", local.TagChangeJSON{Remove: []string{"docs"}})
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"data-rw", "books"}}, got)
}

// A node that cannot confine an agent does not start one carrying a mount
// tag, and its start error names the tag (point 5).
func TestANodeDoesNotStartAnUnconfinedAgentCarryingAMountTag(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Tags = map[string]config.Bundle{"data": {Mounts: []config.TagMount{{Folder: "/srv/data", Mode: config.MountReadOnly}}}}
		cfg.Profiles[0].Tags = append(cfg.Profiles[0].Tags, "data")
	})
	err := n.client.AgentAction(context.Background(), "a", "start")
	assert.ErrorContains(t, err, "carries data, which mounts folders only into a confined agent")
}

// A confined agent's command carries its tags' folders: every one hidden,
// its own put back, and where its namespace can be found; a second agent
// that would hold a folder read-write while the first does is not started,
// and starts once the first has stopped (ADR-0112 points 1, 3, 5 and 6).
func TestAConfinedAgentsCommandCarriesItsFolders(t *testing.T) {
	e, o := testPlane(t)
	e.mounts = newTagMounts(mountConfig())
	for _, a := range []string{"one-1", "one-2"} {
		require.NoError(t, e.register(a))
		t.Cleanup(func() { _ = e.stop(a) })
	}
	home1, home2 := t.TempDir(), t.TempDir()
	cmd, _, err := e.wrap(core.Profile{Name: "one-1", Workdir: home1, Tags: []string{"data-rw", "docs"}}, "claude", nil)
	require.NoError(t, err)
	for _, want := range []string{
		"--mask '/srv/data'", "--mask '/srv/docs'",
		"--place-rw '/srv/data=" + filepath.Join(home1, "data") + "'", "--place '/srv/docs=" + filepath.Join(home1, "docs") + "'",
		"--pid-file '" + filepath.Join(o.StateDir, "egress", "one-1", nsPidFile) + "'",
	} {
		assert.Contains(t, cmd, want)
	}
	_, _, err = e.wrap(core.Profile{Name: "one-2", Workdir: home2, Tags: []string{"data-rw"}}, "claude", nil)
	assert.ErrorContains(t, err, `folder /srv/data is held read-write by agent "one-1"`)
	_, statErr := os.Stat(filepath.Join(o.StateDir, "egress", "one-2"))
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "a refused agent's proxy is closed")

	require.NoError(t, e.stop("one-1"))
	require.NoError(t, e.register("one-2"))
	cmd, _, err = e.wrap(core.Profile{Name: "one-2", Workdir: home2, Tags: []string{"data-rw"}}, "claude", nil)
	require.NoError(t, err)
	assert.Contains(t, cmd, "--place-rw '/srv/data="+filepath.Join(home2, "data")+"'")
	assert.ErrorContains(t, e.retag("one-2", nil), `agent "one-2"'s namespace cannot be found`, "nothing ran in this test to write it")
}

// An agent with no home has nowhere to mount its tags' folders, so it does
// not start carrying one, and nothing is made where it would run.
func TestAnAgentWithNoHomeDoesNotStartCarryingAMountTag(t *testing.T) {
	e, _ := testPlane(t)
	e.mounts = newTagMounts(mountConfig())
	require.NoError(t, e.register("nohome"))
	t.Cleanup(func() { _ = e.stop("nohome") })
	wd, err := os.Getwd()
	require.NoError(t, err)
	_, _, err = e.wrap(core.Profile{Name: "nohome", Tags: []string{"docs"}}, "claude", nil)
	assert.ErrorContains(t, err, "it has no home to mount them in")
	assert.NoDirExists(t, filepath.Join(wd, "docs"))
	assert.NotContains(t, e.mounts.held, "nohome", "a refused agent holds nothing")
}

// A pao started again while a confined agent runs takes it as holding what is
// mounted in it, not what its tags now say: a folder a tag it gained names is
// mounted, and told, only at its next start. One with no record of what is
// mounted, as an older pao started, holds what its tags say, so no other agent
// takes those folders, but none is told to it.
func TestAnAgentTakenBackHoldsWhatIsMountedInItNotWhatItsTagsSay(t *testing.T) {
	e, _ := autoPlane(t)
	e.mounts = newTagMounts(mountConfig())
	p := core.Profile{Name: "auto-1", Workdir: t.TempDir(), Tags: []string{"docs"}}
	_, _, err := e.wrap(p, "claude", nil)
	require.NoError(t, err)
	legacy := core.Profile{Name: "auto-2", Workdir: t.TempDir(), Tags: []string{"data-rw"}}
	_, _, err = e.wrap(legacy, "claude", nil)
	require.NoError(t, err)
	docs := e.mounts.of([]string{"docs"})
	ms, ok := e.heldMounts("auto-1")
	require.True(t, ok)
	assert.Equal(t, docs, ms)

	// a restart: the egress directories are left as a dying pao leaves them.
	kept := map[string][]byte{}
	for _, a := range []string{"auto-1", "auto-2"} {
		dir := filepath.Join(e.drv.Dir, a)
		b, err := os.ReadFile(filepath.Join(dir, heldFile))
		require.NoError(t, err, "recorded at its start")
		kept[a] = b
		require.NoError(t, e.drv.Close(a))
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, againMarker), nil, 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(e.drv.Dir, "auto-1", heldFile), kept["auto-1"], 0o600))

	next, _ := autoPlane(t)
	next.drv.Dir = e.drv.Dir
	next.mounts = newTagMounts(mountConfig())
	p.Tags = []string{"docs", "data-ro"} // gained while pao was down, or just before
	adopted, err := next.adopt(p)
	require.NoError(t, err)
	require.True(t, adopted)
	t.Cleanup(func() { _ = next.stop("auto-1") })
	ms, ok = next.heldMounts("auto-1")
	require.True(t, ok)
	assert.Equal(t, docs, ms, "the folder its new tag names is not mounted in it yet")

	adopted, err = next.adopt(legacy)
	require.NoError(t, err)
	require.True(t, adopted)
	t.Cleanup(func() { _ = next.stop("auto-2") })
	_, ok = next.heldMounts("auto-2")
	assert.False(t, ok, "no record: nothing told")
	assert.Equal(t, "auto-2", next.mounts.writer["/srv/data"], "but held, so no other agent takes it read-write")
}

// Taking a folder back records what is left mounted, for a pao started again.
func TestTakingAFolderBackRecordsWhatIsLeft(t *testing.T) {
	tm := newTagMounts(mountConfig())
	tm.unmount = func(int, string) error { return nil }
	require.NoError(t, tm.claim("a", "/home/a", tm.of([]string{"data-rw", "docs"})))
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, nsPidFile), []byte("4242\n"), 0o600))
	require.NoError(t, tm.retag("a", dir, []string{"data-rw"}))
	ms, ok := readHeld(dir)
	require.True(t, ok)
	assert.Equal(t, tm.of([]string{"data-rw"}), ms)
}
