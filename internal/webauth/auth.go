// Package webauth manages browser sessions and same-origin protections.
// Each listener owns a separate store and authenticates its own subjects.
package webauth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"sync"
	"time"
)

// Config defines cookie policy for one listener.
type Config struct {
	CookieName  string
	TTL         time.Duration
	ForceSecure bool
}

// Session exposes a revocation ID without revealing the bearer cookie.
type Session struct {
	ID      string    `json:"id"`
	Subject string    `json:"subject"`
	Started time.Time `json:"started"`
	Expires time.Time `json:"expires"`
	// Since is when the subject the session was opened for came to be, as
	// the caller read it while authenticating, so a subject replaced under
	// the same name, even mid-sign-in, is told apart. Zero where a listener
	// has no such notion.
	Since time.Time `json:"-"`
}

// Sessions stores sign-ins in memory. Restarting signs everyone out.
type Sessions struct {
	cfg Config
	mu  sync.Mutex
	ids map[string]Session
	now func() time.Time
}

// NewSessions creates a store. Callers must provide a nonempty cookie name and a TTL of at least one second.
func NewSessions(cfg Config) *Sessions {
	return &Sessions{cfg: cfg, ids: make(map[string]Session), now: time.Now}
}

func sessionID(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func (s *Sessions) cookie(r *http.Request, value string, age int) *http.Cookie {
	return &http.Cookie{Name: s.cfg.CookieName, Value: value, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: age, Secure: s.cfg.ForceSecure || r.TLS != nil}
}

// SignIn issues a cookie after the caller has authenticated subject.
// Each sign-in creates an independent session with no per-subject limit.
// SignIn and List prune expired entries.
func (s *Sessions) SignIn(w http.ResponseWriter, r *http.Request, subject string) error {
	return s.SignInSince(w, r, subject, time.Time{})
}

// SignInSince is SignIn for the subject that came to be at since, which the
// session keeps as Session.Since.
func (s *Sessions) SignInSince(w http.ResponseWriter, r *http.Request, subject string, since time.Time) error {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return err
	}
	value := hex.EncodeToString(b[:])
	id := sessionID(value)
	s.mu.Lock()
	now := s.now()
	s.prune(now)
	s.ids[id] = Session{ID: id, Subject: subject, Started: now, Expires: now.Add(s.cfg.TTL), Since: since}
	s.mu.Unlock()
	http.SetCookie(w, s.cookie(r, value, int(s.cfg.TTL/time.Second)))
	return nil
}

// SignOut revokes the presented session and clears its cookie.
func (s *Sessions) SignOut(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.cfg.CookieName); err == nil {
		s.Revoke(sessionID(c.Value))
	}
	http.SetCookie(w, s.cookie(r, "", -1))
}

// Lookup returns the live session. Mutations also require FromUI.
func (s *Sessions) Lookup(r *http.Request) (Session, bool) {
	c, err := r.Cookie(s.cfg.CookieName)
	if err != nil {
		return Session{}, false
	}
	id := sessionID(c.Value)
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.ids[id]
	if ok && !s.now().Before(v.Expires) {
		delete(s.ids, id)
		return Session{}, false
	}
	return v, ok
}

func (s *Sessions) prune(now time.Time) {
	for id, v := range s.ids {
		if !now.Before(v.Expires) {
			delete(s.ids, id)
		}
	}
}

// List returns a snapshot of live sessions.
func (s *Sessions) List() []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(s.now())
	out := make([]Session, 0, len(s.ids))
	for _, v := range s.ids {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Expires.Equal(out[j].Expires) {
			return out[i].ID < out[j].ID
		}
		return out[i].Expires.Before(out[j].Expires)
	})
	return out
}

// Revoke removes a session by Session.ID, the hash of the bearer value.
// It reports whether the session was active.
func (s *Sessions) Revoke(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.ids[id]
	delete(s.ids, id)
	return ok && v.Expires.After(s.now())
}

// RevokeSubject removes every session belonging to subject.
func (s *Sessions) RevokeSubject(subject string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, v := range s.ids {
		if v.Subject == subject {
			delete(s.ids, id)
		}
	}
}

// Header marks a call as the UI's own. A page on another site cannot add it to
// a request it makes the browser send, so pao requires it on every call the
// session cookie authorises that changes something.
const Header = "X-Pao-UI"

// policy is the content security policy of every page and file the UI serves.
const policy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; font-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// FromUI reports whether a request that the session cookie authorises may
// change something: it carries Header, and an Origin, if it names one, that
// is the node's own. A page on another site can make a browser send the
// cookie, but it cannot add the header, and its Origin is its own.
func FromUI(r *http.Request) bool {
	if r.Header.Get(Header) != "1" {
		return false
	}
	o := r.Header.Get("Origin")
	return o == "" || o == "http://"+r.Host || o == "https://"+r.Host
}

// SecurityHeaders protects UI pages and assets.
func SecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
}

// Authorized reports whether the request has a live session.
func (s *Sessions) Authorized(r *http.Request) bool {
	_, ok := s.Lookup(r)
	return ok
}
