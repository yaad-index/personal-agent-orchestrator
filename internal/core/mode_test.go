package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTheMostRestrictiveModeWins(t *testing.T) {
	assert.Equal(t, ModeAsk, Narrowest())
	assert.Equal(t, ModeAsk, Narrowest("", ""))
	assert.Equal(t, ModeAuto, Narrowest("", ModeAuto))
	assert.Equal(t, ModeAsk, Narrowest(ModeAuto, ModeAsk))
	assert.Equal(t, ModePlan, Narrowest(ModeAsk, ModePlan, ModeAuto))
	assert.Equal(t, ModePlan, Narrowest(ModeAuto, "yolo"), "a mode it does not know never loosens")
	assert.Equal(t, ModeSkip, Narrowest("", ModeSkip))
	assert.Equal(t, ModeAuto, Narrowest(ModeSkip, ModeAuto))
	assert.Equal(t, ModePlan, Narrowest(ModeSkip, "yolo"))
}

func TestCheckMode(t *testing.T) {
	for _, m := range []Mode{"", ModeAsk, ModeAuto, ModeSkip, ModePlan} {
		assert.NoError(t, CheckMode(m))
	}
	assert.Error(t, CheckMode("Auto"))
}

func TestOnlyAutoAndSkipAreConfined(t *testing.T) {
	assert.True(t, ModeAuto.Confined())
	assert.True(t, ModeSkip.Confined())
	for _, m := range []Mode{"", ModeAsk, ModePlan, "yolo"} {
		assert.False(t, m.Confined(), m)
	}
}
