package claudecode

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func TestTranscriptDir(t *testing.T) {
	alice := core.Profile{Name: "a", Workdir: "/home/alice"}
	assert.Equal(t, filepath.Join(ConfigDir("/h", alice), "projects", "-home-alice"), TranscriptDir("/h", alice))
	odd := core.Profile{Name: "a", Workdir: "/tmp/a.b_c1"}
	assert.Equal(t, filepath.Join(ConfigDir("/h", odd), "projects", "-tmp-a-b-c1"), TranscriptDir("/h", odd),
		"dots and underscores become dashes, digits stay")
}

// TestEachAgentHasItsOwnHomeUnderTheUsers pins that no two agents share a
// home: not two in one working directory, nor one agent in two.
func TestEachAgentHasItsOwnHomeUnderTheUsers(t *testing.T) {
	a := ConfigDir("/h", core.Profile{Name: "a", Workdir: "/srv/a"})
	assert.Equal(t, "/h/.pao.claude", filepath.Dir(a))
	assert.NotEqual(t, a, ConfigDir("/h", core.Profile{Name: "b", Workdir: "/srv/a"}), "another agent in the same workdir")
	assert.NotEqual(t, a, ConfigDir("/h", core.Profile{Name: "a", Workdir: "/srv/b"}), "the same agent in another workdir")
	assert.Equal(t, a, ConfigDir("/h", core.Profile{Name: "a", Workdir: "/srv/a/"}), "the same directory however it is written")
	assert.Equal(t, a, ConfigDir("/h", core.Profile{Name: "a", User: "bob", Workdir: "/srv/a"}), "known before its owner is, as a one-off's transcript is")
}
