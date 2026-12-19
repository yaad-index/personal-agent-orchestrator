package config

import (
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
	assert.Equal(t, []Mount{{Folder: "/srv/data", Tags: []string{"data-ro"}}, {Folder: "/srv/docs", Tags: []string{"docs"}}}, o.Mounts([]string{"docs", "data-ro", "plain"}))
	assert.Equal(t, []Mount{{Folder: "/srv/data", Write: true, Tags: []string{"data-ro", "data-rw"}}}, o.Mounts([]string{"data-rw", "data-ro"}), "read-write wins")
	assert.Equal(t, []Mount{{Folder: "/srv/cache", Write: true, Concurrent: true, Tags: []string{"data-any"}}, {Folder: "/srv/data", Write: true, Concurrent: true, Tags: []string{"data-any"}}}, o.Mounts([]string{"data-any"}))
	assert.Equal(t, []Mount{{Folder: "/srv/cache", Write: true, Concurrent: true, Tags: []string{"data-any"}}, {Folder: "/srv/data", Write: true, Tags: []string{"data-any", "data-rw"}}}, o.Mounts([]string{"data-any", "data-rw"}),
		"a tag that holds it read-write alone keeps it so")
	assert.Empty(t, o.Mounts([]string{"plain", "nope"}))
	assert.Equal(t, []string{"/srv/cache", "/srv/data", "/srv/docs"}, o.MountFolders())
}

func TestATagsMountsAreLoadedAndResolved(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  data:\n    mounts:\n      - {folder: /srv/data, mode: rw, concurrent: true}\n      - {folder: /srv/docs/, mode: ro}\n")
	write(t, filepath.Join(dir, "profiles", "a.yaml"), "name: a\nbackend: claude-code\n"+startup)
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
		"in state":        {"    mounts:\n      - {folder: DIR/state/x, mode: ro}\n", "one of pao's own places"},
		"holds state":     {"    mounts:\n      - {folder: DIR, mode: ro}\n", "one of pao's own places"},
		"in profiles":     {"    mounts:\n      - {folder: DIR/profiles, mode: rw}\n", "one of pao's own places"},
		"holds a secret":  {"    mounts:\n      - {folder: /srv/keys, mode: ro}\n", "overlaps /srv/keys/token"},
		"is a secret dir": {"    mounts:\n      - {folder: /srv/keys/token, mode: ro}\n", "one of pao's own places"},
	} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\nsecrets:\n  - name: k\n    file: /srv/keys/token\ntags:\n  data:\n"+strings.ReplaceAll(c.tags, "DIR", dir))
		write(t, filepath.Join(dir, "profiles", "a.yaml"), "name: a\nbackend: claude-code\n"+startup)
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
