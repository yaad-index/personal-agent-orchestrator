package webauth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSessionLifecycle(t *testing.T) {
	now := time.Now()
	s := NewSessions(Config{CookieName: "test", TTL: 90 * time.Second, ForceSecure: true})
	s.now = func() time.Time { return now }
	login := func(subject string) *http.Request {
		r := httptest.NewRequest("POST", "/", nil)
		w := httptest.NewRecorder()
		require.NoError(t, s.SignIn(w, r, subject))
		c := w.Result().Cookies()[0]
		assert.True(t, c.Secure)
		assert.Equal(t, 90, c.MaxAge)
		r.AddCookie(c)
		v, ok := s.Lookup(r)
		require.True(t, ok)
		assert.Equal(t, subject, v.Subject)
		assert.Equal(t, now.Add(90*time.Second), v.Expires)
		assert.NotEqual(t, c.Value, v.ID)
		return r
	}
	a, b, c, d := login("one"), login("one"), login("one"), login("two")
	require.Len(t, s.List(), 4)
	first, _ := s.Lookup(a)
	s.Revoke(first.ID)
	assert.False(t, s.Authorized(a))
	assert.True(t, s.Authorized(b))
	s.RevokeSubject("one")
	assert.False(t, s.Authorized(b))
	assert.False(t, s.Authorized(c))
	last, ok := s.Lookup(d)
	require.True(t, ok)
	assert.Equal(t, []Session{last}, s.List())
	now = now.Add(90 * time.Second)
	assert.Empty(t, s.List())
	assert.False(t, s.Authorized(d))
	e := login("three")
	now = now.Add(90 * time.Second)
	assert.False(t, s.Authorized(e))
}

func TestListOrdersByExpiryThenID(t *testing.T) {
	s := NewSessions(Config{CookieName: "test", TTL: time.Hour})
	now := time.Now()
	s.now = func() time.Time { return now }
	early := Session{ID: "b", Expires: now.Add(time.Minute)}
	tied := Session{ID: "c", Expires: early.Expires}
	late := Session{ID: "a", Expires: now.Add(time.Hour)}
	for _, v := range []Session{late, tied, early} {
		s.ids[v.ID] = v
	}
	require.Equal(t, []Session{early, tied, late}, s.List())
	now = early.Expires
	require.False(t, s.Revoke(early.ID))
	require.True(t, s.Revoke(late.ID))
}
