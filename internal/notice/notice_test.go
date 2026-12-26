package notice

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// clock is a time that moves a second each time it is read.
func clock() func() time.Time {
	t := time.Unix(1000, 0).UTC()
	return func() time.Time {
		t = t.Add(time.Second)
		return t
	}
}

func keys(ns []Notice) []string {
	out := []string{}
	for _, n := range ns {
		out = append(out, n.Key)
	}
	return out
}

func TestNoticesStackOldestFirstAndRaisingAgainChangesNothing(t *testing.T) {
	s := New(clock())
	s.Raise("profile:b.yaml", "b is left out")
	s.Raise("profile:a.yaml", "a is left out")
	first := s.List()
	assert.Equal(t, []string{"profile:b.yaml", "profile:a.yaml"}, keys(first))
	assert.Equal(t, "b is left out", first[0].Text)

	s.Raise("profile:b.yaml", "b is left out")
	assert.Equal(t, first, s.List(), "the same condition keeps when it was first seen")
}

func TestAClearedConditionIsGone(t *testing.T) {
	s := New(clock())
	s.Raise("skills-source", "does not read")
	s.Raise("templates", "do not load")
	s.Clear("skills-source")
	assert.Equal(t, []string{"templates"}, keys(s.List()))
	s.Clear("nothing")
	assert.Equal(t, []string{"templates"}, keys(s.List()))
}

func TestDismissingOneLeavesTheOthers(t *testing.T) {
	s := New(clock())
	s.Raise("a", "one")
	s.Raise("b", "two")
	require.NoError(t, s.Dismiss("a", rev(s, "a")))
	assert.Equal(t, []string{"b"}, keys(s.List()))
	assert.ErrorIs(t, s.Dismiss("nope", 1), ErrNotFound)
}

func TestADismissedNoticeStaysHiddenWhileItsConditionHoldsAsItWas(t *testing.T) {
	s := New(clock())
	s.Raise("a", "one")
	require.NoError(t, s.Dismiss("a", rev(s, "a")))
	s.Raise("a", "one")
	assert.Empty(t, s.List())
	s.Sync("", map[string]string{"a": "one"})
	assert.Empty(t, s.List())
}

func TestADismissedNoticeShowsAgainWhenItsTextChanges(t *testing.T) {
	s := New(clock())
	s.Raise("a", "one")
	before := s.List()[0].Since
	require.NoError(t, s.Dismiss("a", rev(s, "a")))
	s.Raise("a", "another reason")
	got := s.List()
	assert.Equal(t, []string{"a"}, keys(got))
	assert.Equal(t, "another reason", got[0].Text)
	assert.True(t, got[0].Since.After(before), "the changed condition is seen anew")
}

func TestADismissedNoticeShowsAgainWhenItClearedAndCameBack(t *testing.T) {
	s := New(clock())
	s.Raise("a", "one")
	require.NoError(t, s.Dismiss("a", rev(s, "a")))
	s.Clear("a")
	s.Raise("a", "one")
	assert.Equal(t, []string{"a"}, keys(s.List()))
}

func TestSetClearsOnEmptyText(t *testing.T) {
	s := New(clock())
	s.Set("a", "one")
	assert.Equal(t, []string{"a"}, keys(s.List()))
	s.Set("a", "")
	assert.Empty(t, s.List())
}

func TestSyncReplacesOnlyItsOwnKeys(t *testing.T) {
	s := New(clock())
	s.Raise("profiles", "the directory does not read")
	s.Raise("profile:a.yaml", "a")
	s.Raise("profile:b.yaml", "b")
	s.Sync("profile:", map[string]string{"profile:b.yaml": "b", "profile:c.yaml": "c"})
	assert.Equal(t, []string{"profiles", "profile:b.yaml", "profile:c.yaml"}, keys(s.List()))
	s.Sync("profile:", nil)
	assert.Equal(t, []string{"profiles"}, keys(s.List()))
}

func TestANilStoreDoesNothing(t *testing.T) {
	var s *Store
	s.Raise("a", "one")
	s.Set("a", "")
	s.Clear("a")
	s.Sync("", map[string]string{"a": "one"})
	assert.ErrorIs(t, s.Dismiss("a", 1), ErrNotFound)
	assert.NotNil(t, s.List())
	assert.Empty(t, s.List())
}

func TestNoticesSyncedTogetherListByKey(t *testing.T) {
	s := New(clock())
	for range 20 {
		s.Sync("profile:", map[string]string{"profile:c": "c", "profile:a": "a", "profile:b": "b"})
		assert.Equal(t, []string{"profile:a", "profile:b", "profile:c"}, keys(s.List()))
		s.Sync("profile:", nil)
	}
}

// rev is the revision the notice key shows at now.
func rev(s *Store, key string) uint64 {
	for _, n := range s.List() {
		if n.Key == key {
			return n.Rev
		}
	}
	return 0
}

func TestADismissalOfANoticeThatChangedSinceItWasShownLeavesItShowing(t *testing.T) {
	s := New(clock())
	s.Raise("config", "A")
	shown := rev(s, "config")
	s.Raise("config", "B")
	assert.ErrorIs(t, s.Dismiss("config", shown), ErrChanged)
	got := s.List()
	require.Len(t, got, 1, "the text not seen stays")
	assert.Equal(t, "B", got[0].Text)

	shown = got[0].Rev
	s.Clear("config")
	s.Raise("config", "B")
	assert.ErrorIs(t, s.Dismiss("config", shown), ErrChanged, "a notice that cleared and came back is a new one, even with the same text")
	assert.Len(t, s.List(), 1)

	require.NoError(t, s.Dismiss("config", rev(s, "config")))
	assert.Empty(t, s.List())
}

func TestTheSameTextRaisedAgainKeepsItsRevision(t *testing.T) {
	s := New(clock())
	s.Raise("a", "one")
	shown := rev(s, "a")
	s.Raise("a", "one")
	s.Sync("", map[string]string{"a": "one"})
	require.NoError(t, s.Dismiss("a", shown), "nothing changed, so what was shown is what is dismissed")
}
