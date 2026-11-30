package core

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestACompactHowToIsNoneOrComplete(t *testing.T) {
	readers := []string{"claude-code"}
	assert.NoError(t, CompactHowTo{}.Validate(readers), "none is a template pao does not compact")
	assert.NoError(t, CompactHowTo{Reader: "claude-code", Window: 200000, Command: "/compact"}.Validate(readers))
	for _, c := range []struct {
		h    CompactHowTo
		want string
	}{
		{CompactHowTo{Window: 1, Command: "/compact"}, "reader is required"},
		{CompactHowTo{Reader: "x", Window: 1, Command: "/compact"}, `reader "x" is not a context reader`},
		{CompactHowTo{Reader: "claude-code", Command: "/compact"}, "window must be positive"},
		{CompactHowTo{Reader: "claude-code", Window: -5, Command: "/compact"}, "window must be positive"},
		{CompactHowTo{Reader: "claude-code", Window: 1, Command: "  "}, "command is required"},
		{CompactHowTo{Reader: "claude-code", Window: 1, Command: "/compact\nrm -rf ~"}, "one line"},
		{CompactHowTo{Reader: "claude-code", Window: 1, Command: "/compact\x1b[2J"}, "one line"},
		{CompactHowTo{Reader: "claude-code", Window: 1, Command: strings.Repeat("c", MaxCompactCommand+1)}, "longer than"},
	} {
		assert.ErrorContains(t, c.h.Validate(readers), c.want)
	}
}

func TestACompactPolicyHasItsOKZoneBelowItsLimit(t *testing.T) {
	assert.NoError(t, CompactPolicy{}.Validate(), "none never compacts")
	assert.NoError(t, CompactPolicy{OK: 50, Must: 80}.Validate())
	assert.NoError(t, CompactPolicy{OK: 50, Must: 100, Prep: "write your notes"}.Validate())
	for _, c := range []struct {
		p    CompactPolicy
		want string
	}{
		{CompactPolicy{Must: 80}, "must be above 0"},
		{CompactPolicy{OK: -1, Must: 80}, "must be above 0"},
		{CompactPolicy{Prep: "only a prompt"}, "must be above 0"},
		{CompactPolicy{OK: 80, Must: 80}, "must be below must"},
		{CompactPolicy{OK: 60, Must: 40}, "must be below must"},
		{CompactPolicy{OK: 50, Must: 101}, "at most 100"},
		{CompactPolicy{OK: 50, Must: 80, Prep: "a\x00b"}, "prep must be text"},
		{CompactPolicy{OK: 50, Must: 80, Prep: strings.Repeat("p", MaxCompactPrep+1)}, "prep is longer"},
	} {
		assert.ErrorContains(t, c.p.Validate(), c.want)
	}
}
