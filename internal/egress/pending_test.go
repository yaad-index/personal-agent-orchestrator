package egress

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
)

// A running agent's mounts never change while it runs: a tag gained, taken
// away or changed is a change that waits for its next start, said in one
// line each (ADR-0143).
func TestARunningAgentsMountChangesWaitForItsRestart(t *testing.T) {
	tm := NewTagMounts(fixed(mountConfig()))
	require.NoError(t, tm.claim("a", "/home/a", tm.Of([]string{"data-rw", "docs"})))
	held := tm.held["a"]

	assert.Empty(t, tm.pending("a", []string{"data-rw", "docs"}), "nothing changed")
	assert.Empty(t, tm.pending("nobody", []string{"docs"}), "an agent holding nothing has nothing waiting")

	add := tm.pending("a", []string{"data-rw", "docs", "books"})
	assert.Empty(t, add, "a tag that mounts nothing changes no mount")

	removed := tm.pending("a", []string{"data-rw"})
	require.Len(t, removed, 1)
	assert.Equal(t, "Tag docs was removed. a keeps /srv/docs at docs until its next restart.", removed[0].Message("a"))

	down := tm.pending("a", []string{"data-ro", "docs"})
	require.Len(t, down, 1)
	assert.Equal(t, "Tag data-rw was removed. a keeps /srv/data at data read-write until its next restart, then has it read-only.", down[0].Message("a"))

	require.NoError(t, tm.claim("b", "/home/b", tm.Of([]string{"docs"})))
	gained := tm.pending("b", []string{"docs", "data-rw"})
	require.Len(t, gained, 1)
	assert.Equal(t, "Tag data-rw adds /srv/data at data. b is running, so the folder appears after its next restart.", gained[0].Message("b"))

	assert.Equal(t, held, tm.held["a"], "nothing it holds changed")
	assert.Equal(t, "a", tm.writer["/srv/data"], "it still holds data read-write alone")
}

// A change to a tag's mounts in the configuration, the tag still carried,
// waits as well and is said as the tag's own.
func TestATagsMountsChangedOnReloadWait(t *testing.T) {
	o := mountConfig()
	tm := NewTagMounts(func() config.Orchestrator { return o })
	require.NoError(t, tm.claim("a", "/home/a", tm.Of([]string{"docs"})))
	o.Tags = maps.Clone(o.Tags)
	o.Tags["docs"] = config.Bundle{Mounts: []config.TagMount{{Folder: "/srv/docs", Mode: config.MountReadWrite}, {Folder: "/srv/more", Mode: config.MountReadOnly}}}
	var lines []string
	for _, c := range tm.pending("a", []string{"docs"}) {
		lines = append(lines, c.Message("a"))
	}
	assert.Equal(t, []string{
		"Tag docs now mounts /srv/docs at docs read-write. a is running, so it keeps it read-only until its next restart.",
		"Tag docs adds /srv/more at more. a is running, so the folder appears after its next restart.",
	}, lines)
	o.Tags["docs"] = config.Bundle{}
	lines = nil
	for _, c := range tm.pending("a", []string{"docs"}) {
		lines = append(lines, c.Message("a"))
	}
	assert.Equal(t, []string{"Tag docs no longer mounts /srv/docs. a keeps it at docs until its next restart."}, lines)
}

// Each waiting change is said once, and said again only in a later session.
func TestAWaitingMountChangeIsSaidOnce(t *testing.T) {
	e, _ := autoPlane(t)
	e.mounts = NewTagMounts(fixed(mountConfigAt(t.TempDir())))
	p := core.Profile{Name: "auto-1", Workdir: t.TempDir(), Tags: []string{"docs"}}
	_, _, err := e.wrap(p, "claude", nil)
	require.NoError(t, err)
	assert.Empty(t, e.AnnounceMounts("auto-1", p.Tags))
	assert.Len(t, e.AnnounceMounts("auto-1", nil), 1)
	assert.Empty(t, e.AnnounceMounts("auto-1", nil), "said already")
	assert.Len(t, e.PendingMounts("auto-1", nil), 1, "and still waiting")
	assert.Empty(t, e.AnnounceMounts("auto-1", p.Tags), "taken back before the restart")
	assert.Len(t, e.AnnounceMounts("auto-1", nil), 1, "a new change")
	require.NoError(t, e.Stop("auto-1"))
	assert.Empty(t, e.AnnounceMounts("auto-1", nil), "an agent not running has nothing waiting")
}

// An agent that ends lets go of every folder and removes the mount points
// pao made for it, never one with anything in it.
func TestAnAgentThatEndsLeavesNoMountBehind(t *testing.T) {
	root := t.TempDir()
	e, _ := autoPlane(t)
	e.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	p := core.Profile{Name: "auto-1", Workdir: t.TempDir(), Tags: []string{"data-rw", "docs"}}
	_, _, err := e.wrap(p, "claude", nil)
	require.NoError(t, err)
	require.DirExists(t, filepath.Join(p.Workdir, "data"))
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "docs", "own"), nil, 0o600), "as if the agent wrote there once unmounted")
	require.NoError(t, e.Stop("auto-1"))
	assert.NoDirExists(t, filepath.Join(p.Workdir, "data"), "its empty mount point is removed")
	assert.FileExists(t, filepath.Join(p.Workdir, "docs", "own"), "what is in a folder is never touched")
	assert.NotContains(t, e.mounts.held, "auto-1")
	assert.NotContains(t, e.mounts.writer, filepath.Join(root, "data"))
	assert.Empty(t, e.Mounted())
}

// An empty folder that was already where a mount goes is the agent's: an
// agent that ends keeps it, and it is never listed as a leftover.
func TestAnAgentThatEndsKeepsAnEmptyFolderPaoDidNotMake(t *testing.T) {
	root := t.TempDir()
	e, _ := autoPlane(t)
	e.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	p := core.Profile{Name: "auto-1", Workdir: t.TempDir(), Tags: []string{"data-rw", "docs"}}
	require.NoError(t, os.Mkdir(filepath.Join(p.Workdir, "data"), 0o700))
	_, _, err := e.wrap(p, "claude", nil)
	require.NoError(t, err)
	require.NoError(t, e.Stop("auto-1"))
	assert.DirExists(t, filepath.Join(p.Workdir, "data"), "the folder it had before is kept")
	assert.NoDirExists(t, filepath.Join(p.Workdir, "docs"), "the one pao made is removed")
	assert.Empty(t, e.Leftovers(func(string) bool { return false }), "nor is the kept one a leftover")
}

// What pao made is known across its restart: an agent taken back by a new
// pao removes, when it ends, the mount points the old one made for it, and
// keeps a folder it had before.
func TestTheMountPointsPaoMadeAreKnownAfterItRestarts(t *testing.T) {
	root := t.TempDir()
	e, _ := autoPlane(t)
	e.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	p := core.Profile{Name: "auto-1", Workdir: t.TempDir(), Tags: []string{"data-rw", "docs"}}
	require.NoError(t, os.Mkdir(filepath.Join(p.Workdir, "data"), 0o700))
	_, _, err := e.wrap(p, "claude", nil)
	require.NoError(t, err)

	// a restart: the egress directory is left as a dying pao leaves it, and
	// the new pao knows nothing but what is on disk.
	dir := filepath.Join(e.drv.Dir, "auto-1")
	rec, err := os.ReadFile(filepath.Join(dir, heldFile))
	require.NoError(t, err)
	require.NoError(t, e.drv.Close("auto-1"))
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, againMarker), nil, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, heldFile), rec, 0o600))
	next, _ := autoPlane(t)
	next.drv.Dir = e.drv.Dir
	next.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	adopted, err := next.Adopt(p)
	require.NoError(t, err)
	require.True(t, adopted)
	require.NoError(t, next.Stop("auto-1"))
	assert.DirExists(t, filepath.Join(p.Workdir, "data"), "the folder it had before is kept")
	assert.NoDirExists(t, filepath.Join(p.Workdir, "docs"), "the one the old pao made is removed")
}

// What mounts left behind that no live agent owns is listed, and cleaned
// up without touching what is in a folder. A mount point is one pao made,
// not any empty folder where a tag's mount would go.
func TestLeftoversAreListedAndCleaned(t *testing.T) {
	root := t.TempDir()
	e, _ := autoPlane(t)
	e.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	idle := core.Profile{Name: "idle", Workdir: t.TempDir(), Tags: []string{"data-rw", "docs"}}
	leaveMountPoints(t, e, idle)
	require.NoError(t, os.MkdirAll(filepath.Join(idle.Workdir, "docs", "kept"), 0o700))
	other := core.Profile{Name: "other", Workdir: t.TempDir(), Tags: []string{"data-rw"}}
	require.NoError(t, os.Mkdir(filepath.Join(other.Workdir, "data"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(e.drv.Dir, "gone"), 0o700))
	require.NoError(t, writeHeld(filepath.Join(e.drv.Dir, "gone"), held{}))
	require.NoError(t, e.mounts.claim("lost", "/home/lost", e.mounts.Of([]string{"docs"})))
	live := core.Profile{Name: "auto-1", Workdir: t.TempDir(), Tags: []string{"docs"}}
	_, _, err := e.wrap(live, "claude", nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = e.Stop("auto-1") })

	isLive := func(a string) bool { return a == "auto-1" }
	ls := e.Leftovers(isLive)
	assert.ElementsMatch(t, []Leftover{
		{Kind: "hold", Agent: "lost", Folder: filepath.Join(root, "docs")},
		{Kind: "mount point", Agent: "idle", Folder: filepath.Join(root, "data"), Path: filepath.Join(idle.Workdir, "data")},
		{Kind: "record", Agent: "gone", Path: filepath.Join(e.drv.Dir, "gone", heldFile)},
	}, ls, "a mount point with anything in it is not one, nor an empty folder pao did not make, nor anything of a live agent")

	done, err := e.Clean(ls)
	require.NoError(t, err)
	assert.Len(t, done, 3)
	assert.NoDirExists(t, filepath.Join(idle.Workdir, "data"))
	assert.DirExists(t, filepath.Join(idle.Workdir, "docs", "kept"))
	assert.DirExists(t, filepath.Join(other.Workdir, "data"), "an empty folder pao did not make is kept")
	assert.NoFileExists(t, filepath.Join(e.drv.Dir, "gone", heldFile))
	assert.NotContains(t, e.mounts.held, "lost")
	assert.Contains(t, e.mounts.held, "auto-1", "a live agent's mounts are kept")
	assert.Empty(t, e.Leftovers(isLive))

	require.NoError(t, os.Mkdir(filepath.Join(idle.Workdir, "data"), 0o700))
	_, err = e.Clean([]Leftover{{Kind: "mount point", Agent: "idle", Folder: filepath.Join(root, "data"), Path: filepath.Join(idle.Workdir, "data")}})
	assert.ErrorContains(t, err, "is not a mount point pao made")
	assert.DirExists(t, filepath.Join(idle.Workdir, "data"), "a folder made again since is not pao's")

	require.NoError(t, os.Remove(filepath.Join(idle.Workdir, "data")))
	idle.Tags = []string{"data-rw"}
	leaveMountPoints(t, e, idle)
	ls = e.Leftovers(func(string) bool { return false })
	require.NoError(t, os.WriteFile(filepath.Join(idle.Workdir, "data", "new"), nil, 0o600))
	_, err = e.Clean(ls)
	assert.ErrorContains(t, err, "is no longer an empty folder")
	assert.FileExists(t, filepath.Join(idle.Workdir, "data", "new"))
}

// leaveMountPoints starts p and leaves the mount points pao made for it, as
// a pao that ended while p ran would.
func leaveMountPoints(t *testing.T, e *Plane, p core.Profile) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	ms := e.mounts.Of(p.Tags)
	require.NoError(t, e.mounts.claim(p.Name, p.Workdir, ms))
	require.NoError(t, e.mounts.apply(&confine.Spec{}, p.Name, p.Workdir, e.ledger(), ms))
	e.mounts.release(p.Name)
}

// A start that claims a mount point between Leftovers and Clean keeps it:
// Clean rechecks, under the plane's lock, that no agent holds it now.
func TestCleanLeavesAMountPointClaimedSinceItWasListed(t *testing.T) {
	root := t.TempDir()
	e, _ := autoPlane(t)
	e.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	idle := core.Profile{Name: "idle", Workdir: t.TempDir(), Tags: []string{"data-rw"}}
	at := filepath.Join(idle.Workdir, "data")
	leaveMountPoints(t, e, idle)
	ls := e.Leftovers(func(string) bool { return false })
	require.Equal(t, []Leftover{{Kind: "mount point", Agent: "idle", Folder: filepath.Join(root, "data"), Path: at}}, ls)

	e.mu.Lock()
	require.NoError(t, e.mounts.claim("idle", idle.Workdir, e.mounts.Of(idle.Tags)))
	e.mu.Unlock()
	done, err := e.Clean(ls)
	assert.Empty(t, done)
	assert.ErrorContains(t, err, "now belongs to a starting agent")
	assert.DirExists(t, at, "a mount point claimed since it was listed is kept")

	e.mu.Lock()
	e.mounts.release("idle")
	require.NoError(t, e.mounts.claim("other", idle.Workdir, e.mounts.Of(idle.Tags)))
	e.mu.Unlock()
	_, err = e.Clean(ls)
	assert.ErrorContains(t, err, "now belongs to a starting agent")
	assert.DirExists(t, at, "nor is one another agent's mount goes at")
}

// A folder put where a mount point pao made was, after the original was
// moved away, is not pao's: it is neither cleaned, listed, nor removed when
// an agent ends, and the stale record is retired.
func TestAFolderSwappedInForAMountPointIsKept(t *testing.T) {
	root := t.TempDir()
	e, _ := autoPlane(t)
	e.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	idle := core.Profile{Name: "idle", Workdir: t.TempDir(), Tags: []string{"data-rw"}}
	at := filepath.Join(idle.Workdir, "data")
	leaveMountPoints(t, e, idle)
	ls := e.Leftovers(func(string) bool { return false })
	require.Equal(t, []Leftover{{Kind: "mount point", Agent: "idle", Folder: filepath.Join(root, "data"), Path: at}}, ls)

	require.NoError(t, os.Rename(at, at+".old"))
	require.NoError(t, os.Mkdir(at, 0o700))
	done, err := e.Clean(ls)
	assert.Empty(t, done)
	assert.ErrorContains(t, err, "is no longer the folder pao made there")
	assert.DirExists(t, at, "the folder swapped in is kept")
	assert.DirExists(t, at+".old")
	assert.Empty(t, e.Leftovers(func(string) bool { return false }), "nor is it listed again")
	assert.NotContains(t, e.mounts.made, "idle", "the stale record is retired")

	// The same at the end of an agent's run.
	p := core.Profile{Name: "auto-1", Workdir: t.TempDir(), Tags: []string{"data-rw"}}
	_, _, err = e.wrap(p, "claude", nil)
	require.NoError(t, err)
	pat := filepath.Join(p.Workdir, "data")
	require.NoError(t, os.Rename(pat, pat+".old"))
	require.NoError(t, os.Mkdir(pat, 0o700))
	require.NoError(t, e.Stop("auto-1"))
	assert.DirExists(t, pat, "the folder swapped in is kept when the agent ends")
	assert.NotContains(t, e.mounts.made, "auto-1")

	// A record made before identities were kept is never acted on.
	e.mu.Lock()
	e.mounts.made["idle"] = []madePoint{{At: at, Folder: filepath.Join(root, "data")}}
	e.mu.Unlock()
	assert.Empty(t, e.Leftovers(func(string) bool { return false }))
	assert.DirExists(t, at)
}
