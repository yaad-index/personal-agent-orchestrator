package egress

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
)

func mountConfig() config.Orchestrator {
	return mountConfigAt("/srv")
}

func mountConfigAt(root string) config.Orchestrator {
	return config.Orchestrator{Tags: map[string]config.Bundle{
		"data-ro":  {Mounts: []config.TagMount{{Folder: filepath.Join(root, "data"), Mode: config.MountReadOnly}}},
		"data-rw":  {Mounts: []config.TagMount{{Folder: filepath.Join(root, "data"), Mode: config.MountReadWrite}}},
		"data-any": {Mounts: []config.TagMount{{Folder: filepath.Join(root, "data"), Mode: config.MountReadWrite, Concurrent: true}}},
		"docs":     {Mounts: []config.TagMount{{Folder: filepath.Join(root, "docs"), Mode: config.MountReadOnly}}},
	}}
}

// A confined agent sees every tag's folder hidden at its own path, and its
// own mounted inside its home, read-write or read-only (ADR-0112 points 1, 2
// and 7, ADR-0121 point 5).
func TestAConfinedAgentSeesOnlyItsTagsFoldersInsideItsHome(t *testing.T) {
	root := t.TempDir()
	tm := NewTagMounts(fixed(mountConfigAt(root)))
	home := t.TempDir()
	spec := confine.Spec{Mask: []string{"/state"}, Keep: []string{home}}
	require.NoError(t, tm.apply(&spec, "a", home, "", tm.Of([]string{"data-rw", "data-ro"})))
	assert.Equal(t, []string{"/state", filepath.Join(root, "data"), filepath.Join(root, "docs")}, spec.Mask, "every folder hidden at its own path, its own too")
	assert.Equal(t, []string{home}, spec.Keep)
	assert.Equal(t, []confine.Place{{From: filepath.Join(root, "data"), At: filepath.Join(home, "data"), Write: true}}, spec.Places, "read-write wins, inside the home")
	assert.DirExists(t, filepath.Join(home, "data"), "the place it goes is made")
	assert.Empty(t, spec.ReadOnly)
	assert.DirExists(t, filepath.Join(root, "data"))
	assert.NoDirExists(t, filepath.Join(root, "docs"))

	spec = confine.Spec{}
	require.NoError(t, tm.apply(&spec, "a", home, "", tm.Of([]string{"docs"})))
	assert.Equal(t, []confine.Place{{From: filepath.Join(root, "docs"), At: filepath.Join(home, "docs")}}, spec.Places, "read-only")
	entries, err := os.ReadDir(filepath.Join(root, "docs"))
	require.NoError(t, err)
	assert.Empty(t, entries)

	spec = confine.Spec{}
	require.NoError(t, tm.apply(&spec, "a", home, "", nil))
	assert.Equal(t, []string{filepath.Join(root, "data"), filepath.Join(root, "docs")}, spec.Mask, "an agent with no mount tag sees none of them")
	assert.Empty(t, spec.Places)
}

// A tag's at puts its folder elsewhere in the home.
func TestAMountGoesWhereItsTagSays(t *testing.T) {
	root := t.TempDir()
	o := config.Orchestrator{Tags: map[string]config.Bundle{
		"vault": {Mounts: []config.TagMount{{Folder: filepath.Join(root, "vault"), Mode: config.MountReadWrite, At: "notes/vault"}}},
	}}
	tm := NewTagMounts(fixed(o))
	home := t.TempDir()
	spec := confine.Spec{}
	require.NoError(t, tm.apply(&spec, "a", home, "", tm.Of([]string{"vault"})))
	assert.Equal(t, []confine.Place{{From: filepath.Join(root, "vault"), At: filepath.Join(home, "notes", "vault"), Write: true}}, spec.Places)
}

// The place a mount goes that already holds the agent's own files, or a
// file, is refused, so a mount never hides them; an empty one is used.
func TestAMountNeverHidesWhatIsAlreadyInTheHome(t *testing.T) {
	root := t.TempDir()
	tm := NewTagMounts(fixed(mountConfigAt(root)))
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, "data"), 0o700))
	require.NoError(t, tm.apply(&confine.Spec{}, "a", home, "", tm.Of([]string{"data-rw"})), "an empty folder there is the mount's place")

	require.NoError(t, os.WriteFile(filepath.Join(home, "data", "mine.txt"), []byte("x"), 0o600))
	err := tm.apply(&confine.Spec{}, "a", home, "", tm.Of([]string{"data-rw"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the agent's own files are there")
	assert.Contains(t, err.Error(), "mine.txt")
	assert.FileExists(t, filepath.Join(home, "data", "mine.txt"), "nothing of it is removed")

	require.NoError(t, os.WriteFile(filepath.Join(home, "docs"), []byte("x"), 0o600))
	err = tm.apply(&confine.Spec{}, "a", home, "", tm.Of([]string{"docs"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a folder")
}

// On a node running every agent outside the sandbox, an agent does not start
// carrying a mount tag, and is told which (point 5).
func TestAnUnconfinedAgentCarryingAMountTagDoesNotStart(t *testing.T) {
	tm := NewTagMounts(fixed(mountConfig()))
	assert.NoError(t, refuseUnconfined(core.Profile{Name: "a"}, tm.Of([]string{"plain"})))
	err := refuseUnconfined(core.Profile{Name: "a"}, tm.Of([]string{"docs", "data-rw", "data-ro"}))
	assert.EqualError(t, err, `agent "a" carries data-ro, data-rw, docs, which mounts folders only into a sandboxed agent, and this node runs every agent outside the sandbox: drop the tag`)
}

// One agent at a time holds a folder read-write, unless every tag that mounts
// it read-write allows more; readers are never held back (point 3).
func TestAReadWriteFolderIsHeldByOneAgentAtATime(t *testing.T) {
	var held *core.MountHeld
	tm := NewTagMounts(fixed(mountConfig()))
	require.NoError(t, tm.claim("a", "/home/a", tm.Of([]string{"data-rw"})))
	err := tm.claim("b", "/home/b", tm.Of([]string{"data-rw"}))
	require.ErrorIs(t, err, core.ErrUnavailable)
	require.ErrorAs(t, err, &held)
	require.Equal(t, &core.MountHeld{Folder: "/srv/data", Holder: "a"}, held)
	assert.ErrorContains(t, err, `folder /srv/data is held read-write by agent "a", and one agent at a time holds it read-write: agent "b" waits until it lets go`)
	assert.ErrorContains(t, tm.claim("c", "/home/c", tm.Of([]string{"data-any"})), `held read-write by agent "a"`, "a concurrent writer does not join one held alone")
	require.NoError(t, tm.claim("r", "/home/r", tm.Of([]string{"data-ro"})), "a reader is not held back")
	require.NoError(t, tm.claim("a", "/home/a", tm.Of([]string{"data-rw"})), "its own claim again is no conflict")
	assert.NotContains(t, tm.held, "b", "a refused claim holds nothing")

	tm.release("a")
	require.NoError(t, tm.claim("c", "/home/c", tm.Of([]string{"data-any"})))
	require.NoError(t, tm.claim("d", "/home/d", tm.Of([]string{"data-any"})), "concurrent writers share it")
	err = tm.claim("b", "/home/b", tm.Of([]string{"data-rw"}))
	require.ErrorIs(t, err, core.ErrUnavailable)
	require.ErrorAs(t, err, &held)
	require.Equal(t, &core.MountHeld{Folder: "/srv/data", Holder: "c"}, held)
	assert.ErrorContains(t, err, `folder /srv/data is held read-write by agent "c", so agent "b" cannot hold it read-write alone`)
	tm.release("c")
	tm.release("d")
	require.NoError(t, tm.claim("b", "/home/b", tm.Of([]string{"data-rw"})))
}

// A confined agent's command carries its tags' folders: every one hidden,
// its own put back, and where its namespace can be found; a second agent
// that would hold a folder read-write while the first does is not started,
// and starts once the first has stopped (ADR-0112 points 1, 3, 5 and 6).
func TestAConfinedAgentsCommandCarriesItsFolders(t *testing.T) {
	root := t.TempDir()
	e, o := testPlane(t)
	e.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	for _, a := range []string{"one-1", "one-2"} {
		require.NoError(t, e.Register(a))
		t.Cleanup(func() { _ = e.Stop(a) })
	}
	home1, home2 := t.TempDir(), t.TempDir()
	cmd, _, err := e.wrap(core.Profile{Name: "one-1", Workdir: home1, Tags: []string{"data-rw", "docs"}}, "claude", nil)
	require.NoError(t, err)
	for _, want := range []string{
		"--mask '" + root + "/data'", "--mask '" + root + "/docs'",
		"--place-rw '" + root + "/data=" + filepath.Join(home1, "data") + "'", "--place '" + root + "/docs=" + filepath.Join(home1, "docs") + "'",
		"--pid-file '" + filepath.Join(o.StateDir, "egress", "one-1", nsPidFile) + "'",
	} {
		assert.Contains(t, cmd, want)
	}
	_, _, err = e.wrap(core.Profile{Name: "one-2", Workdir: home2, Tags: []string{"data-rw"}}, "claude", nil)
	assert.ErrorContains(t, err, `folder `+root+`/data is held read-write by agent "one-1"`)
	_, statErr := os.Stat(filepath.Join(o.StateDir, "egress", "one-2"))
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "a refused agent's proxy is closed")

	require.NoError(t, e.Stop("one-1"))
	require.NoError(t, e.Register("one-2"))
	cmd, _, err = e.wrap(core.Profile{Name: "one-2", Workdir: home2, Tags: []string{"data-rw"}}, "claude", nil)
	require.NoError(t, err)
	assert.Contains(t, cmd, "--place-rw '"+root+"/data="+filepath.Join(home2, "data")+"'")
}

// An agent with no home has nowhere to mount its tags' folders, so it does
// not start carrying one, and nothing is made where it would run.
func TestAnAgentWithNoHomeDoesNotStartCarryingAMountTag(t *testing.T) {
	e, _ := testPlane(t)
	e.mounts = NewTagMounts(fixed(mountConfig()))
	require.NoError(t, e.Register("nohome"))
	t.Cleanup(func() { _ = e.Stop("nohome") })
	wd, err := os.Getwd()
	require.NoError(t, err)
	_, _, err = e.wrap(core.Profile{Name: "nohome", Workdir: "relative", Tags: []string{"docs"}}, "claude", nil)
	assert.ErrorContains(t, err, "it has no home to mount them in")
	assert.NoDirExists(t, filepath.Join(wd, "docs"))
	assert.NotContains(t, e.mounts.held, "nohome", "a refused agent holds nothing")

	e.off = true
	_, _, err = e.wrap(core.Profile{Name: "loose", Workdir: t.TempDir(), Tags: []string{"docs"}}, "claude", nil)
	assert.ErrorContains(t, err, "outside the sandbox: drop the tag", "on a node running agents unconfined there is no sandbox to mount into")
	assert.NoDirExists(t, filepath.Join(wd, "docs"))
	assert.NotContains(t, e.mounts.held, "nohome", "a refused agent holds nothing")
}

// A pao started again while a confined agent runs takes it as holding what is
// mounted in it, not what its tags now say: a folder a tag it gained names is
// mounted, and told, only at its next start. One with no record of what is
// mounted, as an older pao started, holds what its tags say, so no other agent
// takes those folders, but none is told to it.
func TestAnAgentTakenBackHoldsWhatIsMountedInItNotWhatItsTagsSay(t *testing.T) {
	root := t.TempDir()
	e, _ := autoPlane(t)
	e.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	p := core.Profile{Name: "auto-1", Workdir: t.TempDir(), Tags: []string{"docs"}}
	_, _, err := e.wrap(p, "claude", nil)
	require.NoError(t, err)
	legacy := core.Profile{Name: "auto-2", Workdir: t.TempDir(), Tags: []string{"data-rw"}}
	_, _, err = e.wrap(legacy, "claude", nil)
	require.NoError(t, err)
	docs := e.mounts.Of([]string{"docs"})
	ms, _, ok := e.HeldMounts("auto-1")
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
	next.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	p.Tags = []string{"docs", "data-ro"} // gained while pao was down, or just before
	adopted, err := next.Adopt(p)
	require.NoError(t, err)
	require.True(t, adopted)
	t.Cleanup(func() { _ = next.Stop("auto-1") })
	ms, _, ok = next.HeldMounts("auto-1")
	require.True(t, ok)
	assert.Equal(t, docs, ms, "the folder its new tag names is not mounted in it yet")

	adopted, err = next.Adopt(legacy)
	require.NoError(t, err)
	require.True(t, adopted)
	t.Cleanup(func() { _ = next.Stop("auto-2") })
	_, _, ok = next.HeldMounts("auto-2")
	assert.False(t, ok, "no record: nothing told")
	assert.Equal(t, "auto-2", next.mounts.writer[filepath.Join(root, "data")], "but held, so no other agent takes it read-write")
}

// restartPlane leaves agents' egress directories as a dying pao leaves them,
// keeping what each recorded, and gives the pao started again.
func restartPlane(t *testing.T, e *Plane, o config.Orchestrator, agents ...string) *Plane {
	t.Helper()
	for _, a := range agents {
		dir := filepath.Join(e.drv.Dir, a)
		b, err := os.ReadFile(filepath.Join(dir, heldFile))
		recorded := err == nil
		// A real daemon restart leaves the live namespace's home intact.
		home := filepath.Join(dir, "home")
		saved := dir + ".saved-home"
		move := os.Rename(home, saved)
		if move != nil {
			require.ErrorIs(t, move, os.ErrNotExist)
		}
		require.NoError(t, e.drv.Close(a))
		require.NoError(t, os.MkdirAll(dir, 0o700))
		if move == nil {
			require.NoError(t, os.Rename(saved, home))
		}
		require.NoError(t, os.WriteFile(filepath.Join(dir, againMarker), nil, 0o600))
		if recorded {
			require.NoError(t, os.WriteFile(filepath.Join(dir, heldFile), b, 0o600))
		}
	}
	next, _ := autoPlane(t)
	next.drv.Dir = e.drv.Dir
	next.mounts = NewTagMounts(fixed(o))
	return next
}

// An agent's memory folder is the one its session started with, while the
// read-write folder it is in is still mounted: a tag gained later that names
// a memory folder gives none until its next start, even where that tag also
// names a folder already mounted, and a memory folder whose folder is taken
// back, or made read-only, is not one any more. It is recorded with the
// folders, for a pao started again.
func TestAnAgentsMemoryIsTheOneItsSessionStartedWith(t *testing.T) {
	root := t.TempDir()
	o := mountConfigAt(root)
	o.Tags["notes"] = config.Bundle{Mounts: []config.TagMount{
		{Folder: filepath.Join(root, "docs"), Mode: config.MountReadOnly},
		{Folder: filepath.Join(root, "vault"), Mode: config.MountReadWrite, Memory: ".memory"},
	}}
	o.Tags["vault-ro"] = config.Bundle{Mounts: []config.TagMount{{Folder: filepath.Join(root, "vault"), Mode: config.MountReadOnly}}}
	e, _ := autoPlane(t)
	e.mounts = NewTagMounts(fixed(o))
	start := func(name string, tags ...string) {
		t.Helper()
		_, _, err := e.wrap(core.Profile{Name: name, Workdir: t.TempDir(), Tags: tags}, "claude", nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = e.Stop(name) })
	}
	memory := filepath.Join("vault", ".memory")

	start("auto-1", "docs", "data-rw")
	ms, got, ok := e.HeldMounts("auto-1")
	require.True(t, ok)
	assert.Equal(t, []string{filepath.Join(root, "data"), filepath.Join(root, "docs")}, folders(ms))
	assert.Empty(t, got)
	assert.Equal(t, []MountChange{{Kind: "add", Tags: []string{"notes"}, Folder: filepath.Join(root, "vault"), At: "vault", Write: true}},
		e.PendingMounts("auto-1", []string{"docs", "data-rw", "notes"}), "vault, and its memory, wait for its next start")

	start("auto-2", "notes")
	_, got, _ = e.HeldMounts("auto-2")
	assert.Equal(t, memory, got)
	assert.NotEmpty(t, e.PendingMounts("auto-2", []string{"docs"}), "its tag taken away")
	_, got, _ = e.HeldMounts("auto-2")
	assert.Equal(t, memory, got, "its folder, and so its memory, kept until its next start")
	h, known := readHeld(filepath.Join(e.drv.Dir, "auto-2"))
	require.True(t, known)
	assert.Equal(t, memory, h.Memory, "recorded")
	require.NoError(t, e.Stop("auto-2"))

	p := core.Profile{Name: "auto-5", Workdir: t.TempDir(), Tags: []string{"notes"}}
	_, _, err := e.wrap(p, "claude", nil)
	require.NoError(t, err)
	next := restartPlane(t, e, o, "auto-5")
	adopted, err := next.Adopt(p)
	require.NoError(t, err)
	require.True(t, adopted)
	t.Cleanup(func() { _ = next.Stop("auto-5") })
	_, got, ok = next.HeldMounts("auto-5")
	require.True(t, ok)
	assert.Equal(t, memory, got, "a pao started again reads it back")
}

func folders(ms []config.Mount) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.Folder)
	}
	return out
}

// A folder is shown in the home a sandbox hides too, at the path its tag
// names under it, so that a path written from that home, such as ~/<at>,
// reaches it rather than the small empty mount hiding the home (#629). One
// whose place there is, holds or lies inside something else the agent sees
// is shown only in its own home.
func TestAMountIsShownInTheHiddenHomeToo(t *testing.T) {
	o := mountConfig()
	o.Tags["settings"] = config.Bundle{Mounts: []config.TagMount{{Folder: "/srv/settings", Mode: config.MountReadWrite, At: ".claude/extra"}}}
	o.Tags["keys"] = config.Bundle{Mounts: []config.TagMount{{Folder: "/srv/keys", Mode: config.MountReadOnly, At: ".ssh"}}}
	o.Tags["over"] = config.Bundle{Mounts: []config.TagMount{{Folder: "/srv/over", Mode: config.MountReadOnly, At: "config"}}}
	tm := NewTagMounts(fixed(o))
	spec := confine.Spec{
		Keep:   []string{"/home/pao/.claude"},
		Places: []confine.Place{{From: "/state/ssh", At: "/home/pao/.ssh"}},
		Hide:   []string{"/home/pao/config/user"},
	}
	tm.showInHidden(&spec, "a", "/home/pao/", tm.Of([]string{"data-rw", "docs", "settings", "keys", "over"}))
	assert.Equal(t, []confine.Place{
		{From: "/state/ssh", At: "/home/pao/.ssh"},
		{From: "/srv/data", At: "/home/pao/data", Write: true},
		{From: "/srv/docs", At: "/home/pao/docs"},
	}, spec.Places, "inside a kept folder, over a placed one or over a hidden one, it is left out")
	assert.Equal(t, map[string]string{"/srv/data": "/home/pao/data", "/srv/docs": "/home/pao/docs"}, tm.shown["a"])

	tm.showInHidden(&confine.Spec{}, "b", "/home/pao", nil)
	assert.NotContains(t, tm.shown, "b", "nothing shown, nothing recorded")
}

// Only an agent whose sandbox hides pao's home has its folders shown there;
// a pao started again while it runs takes back where they are shown from
// its record.
func TestAnAgentWhoseHomeIsHiddenFindsItsFoldersThere(t *testing.T) {
	root := t.TempDir()
	e, _ := autoPlane(t)
	e.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	p := core.Profile{Name: "auto-1", Workdir: t.TempDir(), Tags: []string{"data-rw"}}
	cmd, _, err := e.wrap(p, "claude", nil)
	require.NoError(t, err)
	assert.Contains(t, cmd, "--place-rw '"+root+"/data="+filepath.Join(p.Workdir, "data")+"'")
	assert.Contains(t, cmd, "--place-rw '"+root+"/data="+filepath.Join(e.home, "data")+"'", "and in the home it does not see")
	assert.NoDirExists(t, filepath.Join(e.home, "data"), "nothing is made in pao's home: the place is made inside the sandbox")

	dir := filepath.Join(e.drv.Dir, "auto-1")
	kept, err := os.ReadFile(filepath.Join(dir, heldFile))
	require.NoError(t, err)
	require.NoError(t, e.drv.Close("auto-1"))
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, againMarker), nil, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, heldFile), kept, 0o600))
	next, _ := autoPlane(t)
	next.drv.Dir = e.drv.Dir
	next.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	adopted, err := next.Adopt(p)
	require.NoError(t, err)
	require.True(t, adopted)
	t.Cleanup(func() { _ = next.Stop("auto-1") })
	assert.Equal(t, map[string]string{filepath.Join(root, "data"): filepath.Join(e.home, "data")}, next.mounts.shown["auto-1"])

	task, _ := testPlane(t)
	task.mounts = NewTagMounts(fixed(mountConfigAt(root)))
	require.NoError(t, task.Register("one-1"))
	t.Cleanup(func() { _ = task.Stop("one-1") })
	cmd, _, err = task.wrap(core.Profile{Name: "one-1", Workdir: t.TempDir(), Tags: []string{"docs"}}, "claude", nil)
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(cmd, "'"+root+"/docs="), "a task-agent's home is hidden too, and its folders shown there")
	assert.Contains(t, task.mounts.shown, "one-1")
}

func TestAHeldFolderRefusalIsMarkedUnavailable(t *testing.T) {
	tm := NewTagMounts(fixed(mountConfig()))
	require.NoError(t, tm.claim("a", "/home/a", tm.Of([]string{"data-rw"})))
	assert.ErrorIs(t, tm.claim("b", "/home/b", tm.Of([]string{"data-rw"})), core.ErrUnavailable)
}

func TestAMountSourceCannotBeAFile(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "docs")
	require.NoError(t, os.WriteFile(source, []byte("keep"), 0o600))
	tm := NewTagMounts(fixed(mountConfigAt(root)))
	var spec confine.Spec
	err := tm.apply(&spec, "a", t.TempDir(), "", tm.Of([]string{"docs"}))
	require.ErrorContains(t, err, source)
	assert.Empty(t, spec.Places)
	assert.FileExists(t, source)
}

func TestMain(m *testing.M) {
	if confine.IsInner() {
		os.Exit(confine.Inner())
	}
	code := m.Run()
	egresstest.CleanupSandboxBinary()
	os.Exit(code)
}

func TestMountEnv(t *testing.T) {
	for _, mode := range []string{"confined", "unconfined"} {
		t.Run(mode, func(t *testing.T) {
			e, _ := testPlane(t)
			e.off = mode == "unconfined"
			folder := t.TempDir()
			o := config.Orchestrator{Tags: map[string]config.Bundle{
				"dev":    {Env: map[string]string{"GOCACHE": "${mount:cache}/go"}},
				"shared": {Mounts: []config.TagMount{{Folder: folder, At: "cache", Mode: "rw", Concurrent: true}}},
			}}
			e.mounts = NewTagMounts(fixed(o))
			p := core.Profile{Name: "a", Workdir: t.TempDir(), Tags: []string{"dev"}}
			_, _, err := e.wrap(p, "true", nil)
			require.ErrorContains(t, err, `GOCACHE: unknown mount "cache"`)
			p.Tags = append(p.Tags, "shared")
			const script = `mkdir "$GOCACHE" && touch "$GOCACHE/probe"`
			cmd, env, err := e.wrap(p, script, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = e.Stop(p.Name) })
			cache := envVars(env)["GOCACHE"]
			t.Setenv("GOCACHE", cache)
			if e.off {
				require.Equal(t, filepath.Join(folder, "go"), cache)
				require.NoError(t, exec.Command("sh", "-c", cmd).Run())
			} else {
				at := filepath.Join(p.Workdir, "cache")
				require.Equal(t, filepath.Join(at, "go"), cache)
				require.Contains(t, cmd, "--place-rw '"+folder+"="+at+"'")
				self, err := os.Executable()
				require.NoError(t, err)
				if err := confine.Available(self); err != nil {
					t.Skip(err)
				}
				spec := confine.Spec{Socket: filepath.Join(e.drv.Dir, p.Name, "proxy.sock"), Mask: []string{folder}, Keep: []string{p.Workdir}, Places: []confine.Place{{From: folder, At: at, Write: true}}, Command: []string{"/bin/sh", "-c", script}}
				code, err := confine.Run(self, spec)
				require.NoError(t, err)
				require.Zero(t, code)
			}
			assert.FileExists(t, filepath.Join(folder, "go", "probe"))
		})
	}
}

func TestMountEnvDoesNotBypassMountRestrictions(t *testing.T) {
	o := mountConfig()
	o.Tags["dev"] = config.Bundle{Env: map[string]string{"CACHE": "${mount:data}"}}
	tm := NewTagMounts(fixed(o))
	for _, tag := range []string{"data-ro", "data-rw"} {
		p := core.Profile{Name: "a", Tags: []string{"dev", tag}}
		_, err := tm.launchEnv(p, tm.Of(p.Tags), true)
		require.ErrorContains(t, err, "outside the sandbox")
	}
}

func TestOpenFileRoot(t *testing.T) {
	dir := t.TempDir()
	base := t.TempDir()
	e := &Plane{drv: &proxy.Driver{Dir: base}, confined: map[string]bool{"a": true}, mounts: &tagMounts{held: map[string][]config.Mount{"a": nil}, unsure: map[string]bool{"a": true}}}
	_, err := e.OpenFileRoot("a", dir)
	require.ErrorContains(t, err, "restart")
	delete(e.mounts.unsure, "a")
	root, err := e.OpenFileRoot("a", dir)
	require.NoError(t, err)
	require.NoError(t, root.Close())
	ms := []config.Mount{{At: "data", Folder: t.TempDir()}}
	e.mounts.held["a"] = ms
	require.NoError(t, os.Mkdir(filepath.Join(base, "a"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(base, "a", nsPidFile), []byte("99999999"), 0600))
	_, err = e.OpenFileRoot("a", dir)
	require.ErrorIs(t, err, os.ErrNotExist)

	// The current process supplies a real namespace root without a mounted workdir.
	state := t.TempDir()
	link := filepath.Join(t.TempDir(), "state")
	require.NoError(t, os.Symlink(state, link))
	e.inbox = filepath.Join(link, "inbox")
	inbox := filepath.Join(state, "inbox", "a")
	require.NoError(t, os.MkdirAll(inbox, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(base, "a", nsPidFile), []byte(strconv.Itoa(os.Getpid())), 0600))
	root, err = e.OpenFileRoot("a", inbox)
	require.NoError(t, err)
	require.NoError(t, root.Close())

	root, err = os.OpenRoot(dir)
	require.NoError(t, err)
	_, err = checkedFileRoot(root, t.TempDir(), nil)
	require.ErrorContains(t, err, "root changed")
	require.NoError(t, os.Mkdir(filepath.Join(dir, "data"), 0700))
	root, err = os.OpenRoot(dir)
	require.NoError(t, err)
	_, err = checkedFileRoot(root, dir, ms)
	require.ErrorContains(t, err, "unavailable")
}
