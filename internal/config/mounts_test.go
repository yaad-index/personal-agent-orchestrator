package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An agent's mounts are the union of its tags', each folder once,
// read-write if any of its tags mounts it so, concurrent only if every tag
// that mounts it read-write allows that (ADR-0112 point 2).
func TestAnAgentsMountsAreItsTagsUnionReadWriteWinning(t *testing.T) {
	o := Orchestrator{Tags: map[string]Bundle{
		"data-ro":  {Mounts: []TagMount{{Folder: "/srv/data", Mode: MountReadOnly}}},
		"data-rw":  {Mounts: []TagMount{{Folder: "/srv/data", Mode: MountReadWrite}}},
		"data-any": {Mounts: []TagMount{{Folder: "/srv/data", Mode: MountReadWrite, Concurrent: true}, {Folder: "/srv/cache", Mode: MountReadWrite, Concurrent: true}}},
		"docs":     {Mounts: []TagMount{{Folder: "/srv/docs", Mode: MountReadOnly}}},
		"plain":    {},
	}}
	assert.Equal(t, []Mount{{Folder: "/srv/data", At: "data", Tags: []string{"data-ro"}}, {Folder: "/srv/docs", At: "docs", Tags: []string{"docs"}}}, o.Mounts([]string{"docs", "data-ro", "plain"}))
	assert.Equal(t, []Mount{{Folder: "/srv/data", At: "data", Write: true, Tags: []string{"data-ro", "data-rw"}}}, o.Mounts([]string{"data-rw", "data-ro"}), "read-write wins")
	assert.Equal(t, []Mount{{Folder: "/srv/cache", At: "cache", Write: true, Concurrent: true, Tags: []string{"data-any"}}, {Folder: "/srv/data", At: "data", Write: true, Concurrent: true, Tags: []string{"data-any"}}}, o.Mounts([]string{"data-any"}))
	assert.Equal(t, []Mount{{Folder: "/srv/cache", At: "cache", Write: true, Concurrent: true, Tags: []string{"data-any"}}, {Folder: "/srv/data", At: "data", Write: true, Tags: []string{"data-any", "data-rw"}}}, o.Mounts([]string{"data-any", "data-rw"}),
		"a tag that holds it read-write alone keeps it so")
	assert.Empty(t, o.Mounts([]string{"plain", "nope"}))
	assert.Equal(t, []string{"/srv/cache", "/srv/data", "/srv/docs"}, o.MountFolders())
}

func TestATagsMountsAreLoadedAndResolved(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  data:\n    mounts:\n      - {folder: /srv/data, mode: rw, concurrent: true}\n      - {folder: /srv/docs/, mode: ro}\n")
	write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
	cfg, err := Load(filepath.Join(dir, "pao.yaml"))
	require.NoError(t, err)
	assert.Equal(t, []TagMount{{Folder: "/srv/data", Mode: MountReadWrite, Concurrent: true}, {Folder: "/srv/docs", Mode: MountReadOnly}}, cfg.Orchestrator.Tags["data"].Mounts,
		"each folder clean")
}

// A tag's mount is refused where it is not whole, or where it would give an
// agent one of pao's own places (ADR-0112 point 7).
func TestATagsMountsAreChecked(t *testing.T) {
	for name, c := range map[string]struct{ tags, want string }{
		"no folder":       {"    mounts:\n      - {mode: ro}\n", "folder must be an absolute path"},
		"relative":        {"    mounts:\n      - {folder: data, mode: ro}\n", "folder must be an absolute path"},
		"the root":        {"    mounts:\n      - {folder: /, mode: ro}\n", "may not be the root"},
		"no mode":         {"    mounts:\n      - {folder: /srv/d}\n", "mode must be ro or rw"},
		"bad mode":        {"    mounts:\n      - {folder: /srv/d, mode: read}\n", "mode must be ro or rw"},
		"concurrent ro":   {"    mounts:\n      - {folder: /srv/d, mode: ro, concurrent: true}\n", "concurrent is for a read-write folder"},
		"twice":           {"    mounts:\n      - {folder: /srv/d, mode: ro}\n      - {folder: /srv/d/, mode: rw}\n", "mounted twice by the tag"},
		"at absolute":     {"    mounts:\n      - {folder: /srv/d, mode: ro, at: /srv/d}\n", "relative to the agent's home"},
		"at up":           {"    mounts:\n      - {folder: /srv/d, mode: ro, at: a/../../d}\n", `may not hold ".."`},
		"at the home":     {"    mounts:\n      - {folder: /srv/d, mode: ro, at: ./}\n", "the home itself"},
		"one at two":      {"    mounts:\n      - {folder: /srv/d, mode: ro}\n      - {folder: /srv/e, mode: ro, at: d}\n", "one would hide the other"},
		"one inside":      {"    mounts:\n      - {folder: /srv/d, mode: ro}\n      - {folder: /srv/e, mode: ro, at: d/e}\n", "one would hide the other"},
		"two places":      {"    mounts:\n      - {folder: /srv/d, mode: ro}\n  other:\n    mounts:\n      - {folder: /srv/d, mode: rw, at: elsewhere}\n", "a folder is mounted at one place in a home"},
		"other tag hides": {"    mounts:\n      - {folder: /srv/d, mode: ro}\n  other:\n    mounts:\n      - {folder: /srv/e, mode: rw, at: d}\n", "one would hide the other"},
		"in state":        {"    mounts:\n      - {folder: DIR/state/x, mode: ro}\n", "one of pao's own places"},
		"holds state":     {"    mounts:\n      - {folder: DIR, mode: ro}\n", "one of pao's own places"},
		"in profiles":     {"    mounts:\n      - {folder: DIR/profiles, mode: rw}\n", "one of pao's own places"},
		"holds a secret":  {"    mounts:\n      - {folder: /srv/keys, mode: ro}\n", "overlaps /srv/keys/token"},
		"is a secret dir": {"    mounts:\n      - {folder: /srv/keys/token, mode: ro}\n", "one of pao's own places"},
	} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\nsecrets:\n  - name: k\n    file: /srv/keys/token\ntags:\n  data:\n"+strings.ReplaceAll(c.tags, "DIR", dir))
		write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
		_, err := Load(filepath.Join(dir, "pao.yaml"))
		if assert.Error(t, err, name) {
			assert.Contains(t, err.Error(), c.want, name)
		}
	}
	assert.True(t, within("/a/b", "/a"))
	assert.True(t, within("/a", "/a"))
	assert.False(t, within("/ab", "/a"))
	assert.False(t, within("/a", "/a/b"))
}

// A mount's memory folder is on a read-write mount, inside it, and named once
// in a tag (ADR-0116 points 3, 4 and 5).
func TestAMountsMemoryFolderIsChecked(t *testing.T) {
	outside := t.TempDir()
	for name, c := range map[string]struct{ tags, want string }{
		"on ro":        {"    mounts:\n      - {folder: MNT, mode: ro, memory: mem}\n", "only on a read-write mount"},
		"absolute":     {"    mounts:\n      - {folder: MNT, mode: rw, memory: /srv/mem}\n", "must be a folder relative to the mount"},
		"dot-dot":      {"    mounts:\n      - {folder: MNT, mode: rw, memory: mem/../../x}\n", `may not hold ".."`},
		"bare dot-dot": {"    mounts:\n      - {folder: MNT, mode: rw, memory: ..}\n", `may not hold ".."`},
		"link out":     {"    mounts:\n      - {folder: MNT, mode: rw, memory: out}\n", "outside the mount"},
		"under a link": {"    mounts:\n      - {folder: MNT, mode: rw, memory: out/not/yet}\n", "outside the mount"},
		"two in a tag": {"    mounts:\n      - {folder: MNT, mode: rw, memory: mem}\n      - {folder: /srv/other, mode: rw, memory: mem}\n", "already names a memory folder, in mounts[0]"},
	} {
		dir, mnt := t.TempDir(), t.TempDir()
		require.NoError(t, os.Symlink(outside, filepath.Join(mnt, "out")))
		write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  data:\n"+strings.ReplaceAll(c.tags, "MNT", mnt))
		write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
		_, err := Load(filepath.Join(dir, "pao.yaml"))
		if assert.Error(t, err, name) {
			assert.Contains(t, err.Error(), c.want, name)
		}
	}
}

func TestAMountsMemoryFolderIsLoaded(t *testing.T) {
	dir, mnt := t.TempDir(), t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(mnt, "in"), 0o755))
	require.NoError(t, os.Symlink(filepath.Join(mnt, "in"), filepath.Join(mnt, "link")))
	write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  mem:\n    mounts:\n      - {folder: "+mnt+", mode: rw, memory: ./notes/}\n  linked:\n    mounts:\n      - {folder: "+mnt+", mode: rw, memory: link/notes}\n  whole:\n    mounts:\n      - {folder: /srv/not-there, mode: rw, memory: .}\n")
	write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
	cfg, err := Load(filepath.Join(dir, "pao.yaml"))
	require.NoError(t, err, "a link that stays inside the mount, and a mount not there yet, are fine")
	o := cfg.Orchestrator
	assert.Equal(t, "notes", o.Tags["mem"].Mounts[0].Memory, "clean")
	got, err := o.MemoryFolder([]string{"mem", "plain"})
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(filepath.Base(mnt), "notes"), got, "relative to the agent's home: the mount is inside it, at the folder's own name")
	got, err = o.MemoryFolder([]string{"whole"})
	require.NoError(t, err)
	assert.Equal(t, "not-there", got)
	got, err = o.MemoryFolder([]string{"plain"})
	require.NoError(t, err)
	assert.Empty(t, got)
	_, err = o.MemoryFolder([]string{"whole", "mem", "mem"})
	assert.EqualError(t, err, "tags mem, whole each name a memory folder, and an agent takes one memory folder at most: carry only one of them")
}

// An agent whose own tags give it two memory folders is refused when the
// profile it starts from is checked (ADR-0116 point 4).
func TestAnAgentWithTwoMemoryFoldersIsRefused(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	writeRaw(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  m1:\n    mounts:\n      - {folder: /srv/m1, mode: rw, memory: mem}\n  m2:\n    mounts:\n      - {folder: /srv/m2, mode: rw, memory: mem}\n")
	writeRaw(t, filepath.Join(dir, "profiles", "cc.yaml"), ccTemplate)
	cfg, err := Load(path)
	require.NoError(t, err)
	_, err = ParseProfile([]byte(agentProfile+"tags: [m2, m1]\n"), cfg.Orchestrator)
	require.ErrorContains(t, err, "tags m1, m2 each name a memory folder")
	_, err = ParseProfile([]byte(agentProfile+"tags: [m1]\n"), cfg.Orchestrator)
	require.NoError(t, err, "one memory folder is fine")
}

// A folder clashes when both would hold it read-write and either holds it
// alone (ADR-0112 point 3).
func TestAFolderClashesWhenEitherWouldHoldItReadWriteAlone(t *testing.T) {
	o := Orchestrator{Tags: map[string]Bundle{
		"data-ro":  {Mounts: []TagMount{{Folder: "/srv/data", Mode: MountReadOnly}}},
		"data-rw":  {Mounts: []TagMount{{Folder: "/srv/data", Mode: MountReadWrite}}},
		"data-any": {Mounts: []TagMount{{Folder: "/srv/data", Mode: MountReadWrite, Concurrent: true}}},
		"docs-rw":  {Mounts: []TagMount{{Folder: "/srv/docs", Mode: MountReadWrite}}},
	}}
	for _, c := range []struct {
		held, wants []string
		clash       bool
	}{
		{[]string{"data-rw"}, []string{"data-rw"}, true},
		{[]string{"data-rw"}, []string{"data-any"}, true},
		{[]string{"data-any"}, []string{"data-rw"}, true},
		{[]string{"data-any"}, []string{"data-any"}, false},
		{[]string{"data-rw"}, []string{"data-ro"}, false},
		{[]string{"data-ro"}, []string{"data-rw"}, false},
		{[]string{"data-rw"}, []string{"docs-rw"}, false},
		{nil, []string{"data-rw"}, false},
	} {
		folder, clash := o.FolderClash(c.held, c.wants)
		assert.Equal(t, c.clash, clash, "%v against %v", c.held, c.wants)
		if c.clash {
			assert.Equal(t, "/srv/data", folder)
		}
	}
}

// The people's operational folders are pao's, in its state, yet a tag may
// mount them like any folder, and only them there (ADR-0148 point 5).
func TestATagMayMountAnOperationalFolder(t *testing.T) {
	for name, c := range map[string]struct {
		folder string
		ok     bool
	}{
		"one person's": {"DIR/state/operational/alice", true},
		"everyone's":   {"DIR/state/operational", true},
		"a file there": {"DIR/state/operational/alice/notices.jsonl", true},
		"a neighbour":  {"DIR/state/operationalx", false},
		"the state":    {"DIR/state", false},
		"other state":  {"DIR/state/identity.db", false},
	} {
		dir := t.TempDir()
		folder := strings.ReplaceAll(c.folder, "DIR", dir)
		write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  ops:\n    mounts:\n      - {folder: "+folder+", mode: ro}\n")
		write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
		cfg, err := Load(filepath.Join(dir, "pao.yaml"))
		if !c.ok {
			if assert.Error(t, err, name) {
				assert.Contains(t, err.Error(), "one of pao's own places", name)
			}
			continue
		}
		require.NoError(t, err, name)
		assert.Equal(t, filepath.Join(dir, "state", "operational"), cfg.Orchestrator.OperationalDir(), name)
		assert.Equal(t, folder, cfg.Orchestrator.Tags["ops"].Mounts[0].Folder, name)
	}
}

// An operational folder is mounted read-only only: pao writes the logs and
// their locks there with its own permissions (ADR-0148 point 5).
func TestAnOperationalFolderMayNotBeMountedReadWrite(t *testing.T) {
	for name, folder := range map[string]string{
		"everyone's":   "DIR/state/operational",
		"one person's": "DIR/state/operational/alice",
	} {
		dir := t.TempDir()
		folder = strings.ReplaceAll(folder, "DIR", dir)
		write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  ops:\n    mounts:\n      - {folder: "+folder+", mode: rw}\n")
		write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
		_, err := Load(filepath.Join(dir, "pao.yaml"))
		if assert.Error(t, err, name) {
			assert.Contains(t, err.Error(), "read-only only", name)
		}
	}
}

func TestTheLogsRotationIsANodeSettingWithDefaults(t *testing.T) {
	assert.Equal(t, int64(10<<20), Logs{}.MaxSize())
	assert.Equal(t, 5, Logs{}.Kept())
	assert.Equal(t, int64(3<<20), Logs{MaxSizeMB: 3}.MaxSize())
	assert.Equal(t, 2, Logs{Keep: 2}.Kept())
	for body, want := range map[string]string{
		"logs:\n  max_size_mb: 4\n  keep: 2\n": "",
		"logs:\n  max_size_mb: -1\n":           "logs.max_size_mb must be 1 to 1024",
		"logs:\n  max_size_mb: 2000\n":         "logs.max_size_mb must be 1 to 1024",
		"logs:\n  keep: 101\n":                 "logs.keep must be 1 to 100",
	} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+body)
		write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
		cfg, err := Load(filepath.Join(dir, "pao.yaml"))
		if want != "" {
			if assert.Error(t, err, body) {
				assert.Contains(t, err.Error(), want)
			}
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, Logs{MaxSizeMB: 4, Keep: 2}, cfg.Orchestrator.Logs)
	}
}
