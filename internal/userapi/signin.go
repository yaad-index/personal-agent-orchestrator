package userapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/webauth"
)

// codeDigits is how many digits a sign-in code has.
const codeDigits = 8

// maxTries is how many wrong codes end the code that was asked for: it is
// then gone, and a new one must be asked for.
const maxTries = 5

// codeSent is the one reply to asking for a code, whoever is named, so the
// reply never tells who can sign in here.
const codeSent = "if that name can sign in here, a code is on its way to their private chat"

// codeRefused is the one reply to a code that does not sign in: a wrong code,
// one that expired or was used, or a name no one has.
const codeRefused = "that code does not sign you in: it is wrong, used or expired, or it was not asked for that name"

// maxName is the longest name asking for a code may carry, so the names kept
// by the limit per name stay small.
const maxName = 256

// pending is a code waiting to be entered, kept as its hash, with when the
// person it was made for was added.
type pending struct {
	sum     [sha256.Size]byte
	since   time.Time
	expires time.Time
	tries   int
}

// codes are the sign-in codes waiting, at most one per person: asking again
// replaces it.
type codes struct {
	mu      sync.Mutex
	ttl     time.Duration
	waiting map[string]pending
	now     func() time.Time
}

func newCodes(ttl time.Duration, now func() time.Time) *codes {
	return &codes{ttl: ttl, waiting: make(map[string]pending), now: now}
}

// issue makes a new code for person, added at since, replacing any waiting one.
func (c *codes) issue(person string, since time.Time) (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(100_000_000))
	if err != nil {
		return "", err
	}
	code := fmt.Sprintf("%0*d", codeDigits, n.Int64())
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.prune(now)
	c.waiting[person] = pending{sum: sha256.Sum256([]byte(code)), since: since, expires: now.Add(c.ttl)}
	return code, nil
}

// drop forgets person's waiting code, if it is still the one issued.
func (c *codes) drop(person, code string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p, ok := c.waiting[person]; ok && p.sum == sha256.Sum256([]byte(code)) {
		delete(c.waiting, person)
	}
}

// redeem reports whether code is person's waiting code, and when the person it
// was made for was added, and uses it up. A wrong code counts against the waiting one, which
// is gone after maxTries.
func (c *codes) redeem(person, code string) (time.Time, bool) {
	sum := sha256.Sum256([]byte(normalCode(code)))
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.prune(now)
	p, ok := c.waiting[person]
	if !ok {
		return time.Time{}, false
	}
	if subtle.ConstantTimeCompare(p.sum[:], sum[:]) == 1 {
		delete(c.waiting, person)
		return p.since, true
	}
	p.tries++
	if p.tries >= maxTries {
		delete(c.waiting, person)
	} else {
		c.waiting[person] = p
	}
	return time.Time{}, false
}

func (c *codes) prune(now time.Time) {
	for k, p := range c.waiting {
		if !now.Before(p.expires) {
			delete(c.waiting, k)
		}
	}
}

// lasting is how long d is, in words: "10 minutes", "1 hour", or as Go
// writes it where it is no whole number of minutes.
func lasting(d time.Duration) string {
	unit := func(n time.Duration, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %ss", n, one)
	}
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		return unit(d/time.Hour, "hour")
	case d >= time.Minute && d%time.Minute == 0:
		return unit(d/time.Minute, "minute")
	}
	return d.String()
}

// normalCode is a code as typed with the spaces and dashes a person may add
// to read it left out.
func normalCode(s string) string {
	return strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(s))
}

// limiter allows each key at most n events in any window.
type limiter struct {
	mu     sync.Mutex
	n      int
	window time.Duration
	hits   map[string][]time.Time
	now    func() time.Time
}

func newLimiter(n int, window time.Duration, now func() time.Time) *limiter {
	return &limiter{n: n, window: window, hits: make(map[string][]time.Time), now: now}
}

// allow records an event for key and reports whether it is within the limit.
// An event over the limit is not recorded, so a caller kept out is let in again
// once the window has passed since the ones that counted.
func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	since := now.Add(-l.window)
	if len(l.hits) > 10_000 {
		for k, hs := range l.hits {
			if len(hs) == 0 || !hs[len(hs)-1].After(since) {
				delete(l.hits, k)
			}
		}
	}
	hs := l.hits[key]
	i := 0
	for i < len(hs) && !hs[i].After(since) {
		i++
	}
	hs = hs[i:]
	if len(hs) >= l.n {
		l.hits[key] = hs
		return false
	}
	l.hits[key] = append(hs, now)
	return true
}

// clientAddress is who a request comes from, for the rate limits: from a listed
// trusted peer, the address in the header it is configured to set, the last one where
// the header holds a list, as the proxy appends the address it saw; otherwise,
// or where the header holds no address, the connection's.
func (s *Server) clientAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	if s.cfg.ClientHeader != "" && slices.ContainsFunc(s.cfg.TrustedProxies, func(p netip.Prefix) bool {
		if p.Addr().Is4In6() && p.Bits() >= 96 {
			return p.Contains(netip.AddrFrom16(peer.As16()))
		}
		return p.Contains(peer.Unmap())
	}) {
		vs := r.Header.Values(s.cfg.ClientHeader)
		if len(vs) > 0 {
			parts := strings.Split(vs[len(vs)-1], ",")
			if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
				return ip.String()
			}
		}
	}
	return host
}

type nameRequest struct {
	Name string `json:"name"`
}

type signInRequest struct {
	Name string `json:"name"`
	Code string `json:"code"`
}

// askCode sends a sign-in code to the person named, privately, if there is
// such a person and pao has a private chat with them. The reply is the same
// whoever is named, and the handler returns it before anything depends on the
// name: looking the person up, making the code and sending it happen after,
// so neither the reply nor how long it takes says whether the name is anyone's.
func (s *Server) askCode(w http.ResponseWriter, r *http.Request) {
	var req nameRequest
	if !decode(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name the person signing in")
		return
	}
	if len(name) > maxName {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("a name is at most %d bytes", maxName))
		return
	}
	if !s.askLimit.allow(s.clientAddress(r)) || !s.nameLimit.allow(name) {
		writeError(w, http.StatusTooManyRequests, "too many codes asked for: wait a few minutes and ask again")
		return
	}
	ctx := s.ctx
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.sendCode(ctx, name)
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{"status": codeSent})
}

// sendCode makes a code for the person named, if there is one, and sends it to
// their private chat. The code is bound to the person as read here, so it does
// not sign in someone added under the name after.
func (s *Server) sendCode(ctx context.Context, name string) {
	since, known := s.people.Since(name)
	if !known {
		return
	}
	code, err := s.codes.issue(name, since)
	if err != nil {
		slog.Error("a sign-in code could not be made", "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	text := fmt.Sprintf("Your pao sign-in code is %s-%s. It works once, for %s. If you did not ask for it, ignore it: no one can use it without this chat.", code[:4], code[4:], lasting(s.cfg.CodeTTL))
	if err := s.sender.SendPrivate(ctx, name, text); err != nil {
		// The code was never seen, so it is of no use to keep.
		s.codes.drop(name, code)
		slog.Warn("a sign-in code could not be sent to the person's private chat", "person", name, "error", err)
	}
}

// signIn opens a session for the person whose code this is.
func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	var req signInRequest
	if !decode(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if !s.entryLimit.allow(s.clientAddress(r)) {
		writeError(w, http.StatusTooManyRequests, "too many codes tried: wait a few minutes and try again")
		return
	}
	// The code must be for the person the name is now, so one asked for a
	// person since removed and added again is not the new person's. The
	// session is bound to that same person, as read here: if the person is
	// replaced before the session is stored, the session is not the new
	// person's either, and current ends it at its first use.
	codeSince, redeemed := s.codes.redeem(name, req.Code)
	since, known := s.people.Since(name)
	if name == "" || !redeemed || !known || !codeSince.Equal(since) {
		time.Sleep(s.failDelay)
		writeError(w, http.StatusUnauthorized, codeRefused)
		return
	}
	if err := s.sessions.SignInSince(w, r, name, since); err != nil {
		writeError(w, http.StatusInternalServerError, "could not start a session")
		return
	}
	slog.Info("a person signed in to the user UI", "person", name)
	writeJSON(w, http.StatusOK, SessionJSON{Person: name})
}

// signOut ends the session the request carries, if any: it answers 204 with
// no session too, so signing out twice is no error.
func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	s.sessions.SignOut(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// SessionJSON is who is signed in.
type SessionJSON struct {
	Person string `json:"person"`
}

// CookieName is the user surface's session cookie, apart from the admin UI's.
const CookieName = "pao_me"

// NewSessions makes the user surface's session store (ADR-0162): sessions of
// ttl, their cookie Secure behind a proxy, where the browser reaches pao over
// TLS, as on any request pao gets over TLS itself.
func NewSessions(ttl time.Duration, behindProxy bool) *webauth.Sessions {
	return webauth.NewSessions(webauth.Config{CookieName: CookieName, TTL: ttl, ForceSecure: behindProxy})
}
