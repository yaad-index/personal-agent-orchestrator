package core

import (
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNoticeLevelsReadAndWriteByName(t *testing.T) {
	for i, name := range NoticeLevels {
		l, err := ParseNoticeLevel(name)
		require.NoError(t, err)
		assert.Equal(t, NoticeLevel(i), l)
		b, _ := l.MarshalText()
		assert.Equal(t, name, string(b))
	}
	l, err := ParseNoticeLevel("")
	require.NoError(t, err)
	assert.Equal(t, NoticeInfo, l, "none is info")
	_, err = ParseNoticeLevel("loud")
	assert.Error(t, err)
	assert.True(t, NoticeInfo < NoticeWarn && NoticeWarn < NoticeError, "least first")
}

// The docs list every kind of notice with its level, and no other (ADR-0148
// point 1).
func TestTheDocsListEachKindOfNoticeWithItsLevel(t *testing.T) {
	b, err := os.ReadFile("../../docs/notices.md")
	require.NoError(t, err)
	documented := map[string]NoticeLevel{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z-]+)` \\| (info|warn|error) \\|").FindAllStringSubmatch(string(b), -1) {
		l, err := ParseNoticeLevel(m[2])
		require.NoError(t, err)
		documented[m[1]] = l
	}
	assert.Equal(t, NoticeKindLevels, documented)
	assert.Equal(t, NoticeWarn, NewNotice(NoticeReminder).Level)
	assert.Equal(t, NoticeError, NewNotice(NoticeTaskFailed).Level)
}
