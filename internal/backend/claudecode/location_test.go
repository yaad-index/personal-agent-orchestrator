package claudecode

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTranscriptDir(t *testing.T) {
	assert.Equal(t, filepath.Join(ConfigDir("/h", "/home/alice"), "projects", "-home-alice"), TranscriptDir("/h", "/home/alice"))
	assert.Equal(t, filepath.Join(ConfigDir("/h", "/tmp/a.b_c1"), "projects", "-tmp-a-b-c1"), TranscriptDir("/h", "/tmp/a.b_c1"),
		"dots and underscores become dashes, digits stay")
}

func TestEachWorkdirHasItsOwnHomeUnderTheUsers(t *testing.T) {
	a, b := ConfigDir("/h", "/srv/a"), ConfigDir("/h", "/srv/b")
	assert.NotEqual(t, a, b)
	assert.Equal(t, "/h/.pao.claude", filepath.Dir(a))
	assert.Equal(t, a, ConfigDir("/h", "/srv/a/"), "the same directory however it is written")
}
