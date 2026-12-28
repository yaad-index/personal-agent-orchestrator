package defaultagent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func path(t *testing.T) string { return filepath.Join(t.TempDir(), "defaults.json") }

func TestAMissingFileIsAnEmptyStore(t *testing.T) {
	s, err := Open(path(t))
	require.NoError(t, err)
	_, ok := s.Get("chat")
	assert.False(t, ok)
	assert.Equal(t, Document{Defaults: map[string]string{}}, s.Document())
}

func TestADefaultSurvivesAReopenWithItsVersion(t *testing.T) {
	p := path(t)
	s, err := Open(p)
	require.NoError(t, err)
	c, err := s.Set("chat", "a")
	require.NoError(t, err)
	assert.Equal(t, Change{}, c)
	c, err = s.Set("chat", "b")
	require.NoError(t, err)
	assert.Equal(t, Change{Previous: "a"}, c)

	again, err := Open(p)
	require.NoError(t, err)
	got, ok := again.Get("chat")
	assert.True(t, ok)
	assert.Equal(t, "b", got)
	assert.Equal(t, uint64(2), again.Document().Version)

	info, err := os.Stat(p)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestAnAgentIsTheDefaultOfAtMostOneChannel(t *testing.T) {
	s, err := Open(path(t))
	require.NoError(t, err)
	_, err = s.Set("chat", "a")
	require.NoError(t, err)
	c, err := s.Set("other", "a")
	require.NoError(t, err)
	assert.Equal(t, Change{Left: "chat"}, c, "setting it elsewhere moves it")
	_, ok := s.Get("chat")
	assert.False(t, ok)
	got, _ := s.Get("other")
	assert.Equal(t, "a", got)
}

func TestSettingTheSameDefaultAgainChangesNothing(t *testing.T) {
	s, err := Open(path(t))
	require.NoError(t, err)
	_, err = s.Set("chat", "a")
	require.NoError(t, err)
	c, err := s.Set("chat", "a")
	require.NoError(t, err)
	assert.Equal(t, Change{Previous: "a"}, c)
	assert.Equal(t, uint64(1), s.Document().Version)
}

func TestClearRemovesTheDefaultAndIsPersisted(t *testing.T) {
	p := path(t)
	s, err := Open(p)
	require.NoError(t, err)
	_, err = s.Set("chat", "a")
	require.NoError(t, err)
	c, err := s.Clear("chat")
	require.NoError(t, err)
	assert.Equal(t, Change{Previous: "a"}, c)
	c, err = s.Clear("chat")
	require.NoError(t, err)
	assert.Equal(t, Change{}, c, "clearing what is not set is not an error")

	again, err := Open(p)
	require.NoError(t, err)
	_, ok := again.Get("chat")
	assert.False(t, ok)
	assert.Equal(t, uint64(2), again.Document().Version)
}

func TestAChangeThatCannotBeWrittenIsNotMade(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "defaults.json"))
	require.NoError(t, err)
	_, err = s.Set("chat", "a")
	require.NoError(t, err)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if f, err := os.CreateTemp(dir, "probe"); err == nil {
		_ = f.Close()
		t.Skip("the directory is still writable (running as root?)")
	}

	_, err = s.Set("chat", "b")
	require.Error(t, err)
	got, _ := s.Get("chat")
	assert.Equal(t, "a", got)
	assert.Equal(t, uint64(1), s.Document().Version)
}

func TestAChangeWhoseFileCannotBeReplacedIsNotMade(t *testing.T) {
	p := path(t)
	s, err := Open(p)
	require.NoError(t, err)
	_, err = s.Set("chat", "a")
	require.NoError(t, err)
	// A directory where the file goes: the new file is written, then cannot take
	// its place.
	require.NoError(t, os.Remove(p))
	require.NoError(t, os.MkdirAll(filepath.Join(p, "in-the-way"), 0o700))

	_, err = s.Set("chat", "b")
	require.Error(t, err)
	got, _ := s.Get("chat")
	assert.Equal(t, "a", got)
	assert.Equal(t, uint64(1), s.Document().Version)
}

func TestABadFileIsRefusedNotGuessed(t *testing.T) {
	for name, body := range map[string]string{
		"not json":      "{",
		"empty agent":   `{"version":1,"defaults":{"chat":""}}`,
		"agent on two":  `{"version":1,"defaults":{"chat":"a","other":"a"}}`,
		"empty channel": `{"version":1,"defaults":{"":"a"}}`,
	} {
		p := path(t)
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
		_, err := Open(p)
		assert.Error(t, err, name)
	}
}

func TestTheDocumentIsACopy(t *testing.T) {
	s, err := Open(path(t))
	require.NoError(t, err)
	_, err = s.Set("chat", "a")
	require.NoError(t, err)
	d := s.Document()
	d.Defaults["chat"] = "x"
	got, _ := s.Get("chat")
	assert.Equal(t, "a", got)
}

func TestATakenChannelGoesBackToTheAgentItWasTakenFrom(t *testing.T) {
	p := path(t)
	s, err := Open(p)
	require.NoError(t, err)
	_, err = s.Set("chat", "bee")
	require.NoError(t, err)
	c, err := s.Take("chat", "tmp", true)
	require.NoError(t, err)
	assert.Equal(t, Change{Previous: "bee"}, c)

	again, err := Open(p)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"chat": "bee"}, again.Document().Displaced, "the agent to put back survives a restart")

	back, err := again.Release("chat", "tmp")
	require.NoError(t, err)
	assert.Equal(t, "bee", back)
	got, _ := again.Get("chat")
	assert.Equal(t, "bee", got)
	assert.Empty(t, again.Document().Displaced)
}

func TestAReleaseOfAChannelWithNoAgentBeforeLeavesItWithNone(t *testing.T) {
	s, err := Open(path(t))
	require.NoError(t, err)
	_, err = s.Take("chat", "tmp", true)
	require.NoError(t, err)
	back, err := s.Release("chat", "tmp")
	require.NoError(t, err)
	assert.Empty(t, back)
	_, ok := s.Get("chat")
	assert.False(t, ok)
}

func TestATakeWithoutKeepPutsNothingBack(t *testing.T) {
	s, err := Open(path(t))
	require.NoError(t, err)
	_, err = s.Set("chat", "gone")
	require.NoError(t, err)
	_, err = s.Take("chat", "tmp", false)
	require.NoError(t, err)
	back, err := s.Release("chat", "tmp")
	require.NoError(t, err)
	assert.Empty(t, back, "a default that had no effect is not put back")
	_, ok := s.Get("chat")
	assert.False(t, ok)
}

func TestTheOperatorsChoiceSinceIsKept(t *testing.T) {
	for name, change := range map[string]func(*Store){
		"set":   func(s *Store) { _, _ = s.Set("chat", "wasp") },
		"clear": func(s *Store) { _, _ = s.Clear("chat") },
	} {
		t.Run(name, func(t *testing.T) {
			s, err := Open(path(t))
			require.NoError(t, err)
			_, err = s.Set("chat", "bee")
			require.NoError(t, err)
			_, err = s.Take("chat", "tmp", true)
			require.NoError(t, err)
			before, _ := s.Get("chat")
			change(s)
			after, _ := s.Get("chat")
			assert.Empty(t, s.Document().Displaced, "nothing is put back over the operator's choice")
			back, err := s.Release("chat", "tmp")
			require.NoError(t, err)
			assert.Empty(t, back)
			now, _ := s.Get("chat")
			assert.Equal(t, after, now)
			assert.Equal(t, "tmp", before)
		})
	}
}

func TestATakenChannelTakenAgainGoesBackToItsFirstAgent(t *testing.T) {
	s, err := Open(path(t))
	require.NoError(t, err)
	_, err = s.Set("chat", "bee")
	require.NoError(t, err)
	_, err = s.Take("chat", "t1", true)
	require.NoError(t, err)
	_, err = s.Take("chat", "t2", true)
	require.NoError(t, err)
	back, err := s.Release("chat", "t2")
	require.NoError(t, err)
	assert.Equal(t, "bee", back)
	back, err = s.Release("chat", "t1")
	require.NoError(t, err)
	assert.Empty(t, back, "t1 no longer holds it")
	got, _ := s.Get("chat")
	assert.Equal(t, "bee", got)
}

func TestAnAgentMovedElsewhereIsNotPutBack(t *testing.T) {
	s, err := Open(path(t))
	require.NoError(t, err)
	_, err = s.Set("chat", "bee")
	require.NoError(t, err)
	_, err = s.Take("chat", "tmp", true)
	require.NoError(t, err)
	_, err = s.Set("other", "bee")
	require.NoError(t, err)
	back, err := s.Release("chat", "tmp")
	require.NoError(t, err)
	assert.Empty(t, back, "an agent is the default of one channel at most")
	_, ok := s.Get("chat")
	assert.False(t, ok)
}

func TestABadDisplacedEntryIsRefused(t *testing.T) {
	p := path(t)
	require.NoError(t, os.WriteFile(p, []byte(`{"version":1,"defaults":{},"displaced":{"":"bee"}}`), 0o600))
	_, err := Open(p)
	assert.ErrorContains(t, err, "displaced entry")
}

func TestATakeOfAFreeChannelIsRecordedSoItCanBeFoundAgain(t *testing.T) {
	p := path(t)
	s, err := Open(p)
	require.NoError(t, err)
	_, err = s.Take("chat", "tmp", false)
	require.NoError(t, err)
	again, err := Open(p)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"chat": ""}, again.Document().Displaced, "the hold survives a restart, with nothing to put back")
	back, err := again.Release("chat", "tmp")
	require.NoError(t, err)
	assert.Empty(t, back)
	_, ok := again.Get("chat")
	assert.False(t, ok, "left with no agent")
	assert.Empty(t, again.Document().Displaced)
}

func TestAHoldEndsWhenItsAgentIsMovedToAnotherChannel(t *testing.T) {
	s, err := Open(path(t))
	require.NoError(t, err)
	_, err = s.Set("chat", "bee")
	require.NoError(t, err)
	_, err = s.Take("chat", "tmp", true)
	require.NoError(t, err)
	_, err = s.Set("other", "tmp")
	require.NoError(t, err)
	assert.Empty(t, s.Document().Displaced, "the operator moved it: nothing is put back on the channel it left")
}

func TestAssignmentFollowsMoveAndTemporaryTakeover(t *testing.T) {
	p := path(t)
	s, err := Open(p)
	require.NoError(t, err)
	_, err = s.Assign("one", "worker", true)
	require.NoError(t, err)
	_, err = s.Take("one", "temporary", true)
	require.NoError(t, err)
	_, active := s.Mirror("worker")
	assert.False(t, active)
	s, err = Open(p)
	require.NoError(t, err)
	_, err = s.Release("one", "temporary")
	require.NoError(t, err)
	ch, ok := s.Mirror("worker")
	require.True(t, ok)
	assert.Equal(t, "one", ch)
	_, err = s.Assign("two", "worker", true)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"two": "worker"}, s.Document().Mirrors)
	_, err = s.Set("two", "other")
	require.NoError(t, err)
	assert.Empty(t, s.Document().Mirrors)
}
