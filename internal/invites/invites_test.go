package invites

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "invites.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

var (
	free  = func(string, string) bool { return true }
	known = func(string) bool { return true }
)

func TestAnInvitationIsSpentOnceAndBindsThroughTheCaller(t *testing.T) {
	s := open(t)
	secret, inv, err := s.Invite("alice", time.Hour)
	require.NoError(t, err)
	var bound [3]string
	who, ok := s.Register("p1", "42", secret, free, known, func(c, id, sub string) error { bound = [3]string{c, id, sub}; return nil })
	require.True(t, ok)
	assert.Equal(t, "alice", who)
	assert.Equal(t, [3]string{"p1", "42", "alice"}, bound)
	_, ok = s.Register("p1", "43", secret, free, known, func(string, string, string) error { return nil })
	assert.False(t, ok, "single use")
	list, err := s.Invitations()
	require.NoError(t, err)
	assert.Empty(t, list)
	assert.ErrorIs(t, s.RevokeInvitation(inv.ID), ErrNoInvitation)
}

func TestARegistrationThatCannotBindKeepsTheInvitation(t *testing.T) {
	s := open(t)
	secret, _, err := s.Invite("alice", time.Hour)
	require.NoError(t, err)
	_, ok := s.Register("p1", "42", secret, free, known, func(string, string, string) error { return errors.New("refused") })
	assert.False(t, ok)
	_, ok = s.Register("p1", "42", secret, free, known, func(string, string, string) error { return nil })
	assert.True(t, ok, "the secret was not spent by a refused bind")
}

func TestRegistrationRefusals(t *testing.T) {
	bind := func(string, string, string) error { return nil }
	s := open(t)
	secret, _, err := s.Invite("alice", time.Hour)
	require.NoError(t, err)
	for name, c := range map[string]struct {
		channel, sender string
		free            func(string, string) bool
		known           func(string) bool
	}{
		"bound already":  {"p1", "42", func(string, string) bool { return false }, known},
		"no such person": {"p1", "42", free, func(string) bool { return false }},
		"bad channel":    {"P 1", "42", free, known},
		"empty sender":   {"p1", "", free, known},
	} {
		_, ok := s.Register(c.channel, c.sender, secret, c.free, c.known, bind)
		assert.False(t, ok, name)
	}
	_, ok := s.Register("p1", "1", "WRONG-SECRET", free, known, bind)
	assert.False(t, ok)
}

func TestAnExpiredInvitationIsNotListedOrAccepted(t *testing.T) {
	s := open(t)
	secret, _, err := s.Invite("alice", time.Minute)
	require.NoError(t, err)
	s.now = func() time.Time { return time.Now().Add(time.Hour) }
	_, ok := s.Register("p1", "42", secret, free, known, func(string, string, string) error { return nil })
	assert.False(t, ok)
	list, _ := s.Invitations()
	assert.Empty(t, list)
}

func TestEveryOutcomeDoesTheSameComparisons(t *testing.T) {
	s := open(t)
	secret, _, _ := s.Invite("alice", time.Hour)
	_, _, _ = s.Invite("bob", time.Hour)
	bind := func(string, string, string) error { return nil }
	n0 := s.Compares()
	s.Register("p1", "1", "WRONG", free, known, bind)
	wrong := s.Compares() - n0
	n0 = s.Compares()
	s.Register("p1", "2", secret, free, known, bind)
	assert.Equal(t, wrong, s.Compares()-n0)
}

func TestFailedAttemptsAreLimitedPerPair(t *testing.T) {
	s := open(t)
	secret, _, _ := s.Invite("alice", time.Hour)
	bind := func(string, string, string) error { return nil }
	for range DefaultFailures {
		s.Register("p1", "1", "WRONG", free, known, bind)
	}
	_, ok := s.Register("p1", "1", secret, free, known, bind)
	assert.False(t, ok, "past the limit even the right secret fails")
	_, ok = s.Register("p1", "2", secret, free, known, bind)
	assert.True(t, ok, "another sender is not held to it")
}
