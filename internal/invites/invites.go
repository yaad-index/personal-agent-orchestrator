// Package invites keeps the pending invitations of registration (ADR-0020) in a
// small bbolt file in the state directory. An invitation is a short-lived runtime
// record, not configuration: the person it is for, and the handle it grants, are
// in the configuration folder (people/<name>/index.yaml), which the registration
// writes through the config store. Only a digest of a secret is kept.
package invites

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
)

var bucket = []byte("invites") // sha256(secret) -> invitation

const (
	// DefaultTTL is how long an invitation lasts when none is asked for.
	DefaultTTL = 15 * time.Minute
	// DefaultFailures is how many failed attempts a sender may make in a window.
	DefaultFailures = 5
	// DefaultWindow is that window.
	DefaultWindow = 15 * time.Minute
	// secretBytes is 96 bits of randomness (ADR-0020 point 1 asks for at least 80).
	secretBytes = 12
	// maxTracked bounds the failure counters held in memory.
	maxTracked = 10000
	// MaxSenderLen bounds a per-sender id.
	MaxSenderLen = 256
)

var (
	// ErrNoInvitation means no outstanding invitation has that id.
	ErrNoInvitation = errors.New("no such invitation")

	secretEnc = base32.StdEncoding.WithPadding(base32.NoPadding)
	// dummy is compared against when nothing else is, so a comparison always runs.
	dummy     = sha256.Sum256([]byte("pao-registration-dummy"))
	channelRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

// Invitation is an outstanding invitation as the operator sees it. The secret
// is not part of it: only a digest is kept.
type Invitation struct {
	ID      string    `json:"id"`
	Subject string    `json:"subject"`
	Expires time.Time `json:"expires"`
}

// limiter counts failed registration attempts per (channel, sender) in memory.
// A restart forgets them; the secret's size is what makes guessing infeasible,
// and the limit only keeps an attempt from being cheap.
type limiter struct {
	mu       sync.Mutex
	failures map[string][]time.Time
	max      int
	window   time.Duration
	track    int // pairs tracked at most
}

func (l *limiter) suppressed(pair string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(pair, now)) >= l.max
}

func (l *limiter) fail(pair string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.failures) >= l.track {
		for p := range l.failures {
			if len(l.recent(p, now)) == 0 {
				delete(l.failures, p)
			}
		}
		if len(l.failures) >= l.track {
			l.failures = map[string][]time.Time{}
		}
	}
	l.failures[pair] = append(l.recent(pair, now), now)
	if n := len(l.failures[pair]); n > l.max {
		l.failures[pair] = l.failures[pair][n-l.max:]
	}
}

// recent returns the pair's failures inside the window, dropping older ones.
func (l *limiter) recent(pair string, now time.Time) []time.Time {
	var keep []time.Time
	for _, t := range l.failures[pair] {
		if now.Sub(t) <= l.window {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(l.failures, pair)
	} else {
		l.failures[pair] = keep
	}
	return keep
}

func normalize(secret string) string {
	secret = strings.ToUpper(strings.TrimSpace(secret))
	return strings.NewReplacer("-", "", " ", "").Replace(secret)
}

func digest(secret string) [32]byte { return sha256.Sum256([]byte(normalize(secret))) }

func inviteID(d []byte) string { return hex.EncodeToString(d[:4]) }

// Store is safe for concurrent use.
type Store struct {
	db  *bolt.DB
	now func() time.Time
	lim *limiter
	// reg serialises registrations, so one secret is spent once.
	reg sync.Mutex
	// compares counts the digest comparisons registration makes, so a test can
	// hold every outcome to the same work.
	compares int64
}

// Open opens (creating if needed) the store at path.
func Open(path string) (*Store, error) {
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, err
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists(bucket)
		return err
	}); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db, now: time.Now, lim: &limiter{failures: map[string][]time.Time{}, max: DefaultFailures, window: DefaultWindow, track: maxTracked}}, nil
}

// Close closes the store.
func (s *Store) Close() error { return s.db.Close() }

// Invite issues a single-use invitation for a person and returns its secret,
// shown once. The caller has checked the person exists. ttl <= 0 means
// DefaultTTL.
func (s *Store) Invite(subject string, ttl time.Duration) (secret string, inv Invitation, err error) {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	raw := make([]byte, secretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", Invitation{}, err
	}
	enc := secretEnc.EncodeToString(raw)
	var groups []string
	for i := 0; i < len(enc); i += 4 {
		groups = append(groups, enc[i:min(i+4, len(enc))])
	}
	secret = strings.Join(groups, "-")
	d := digest(secret)
	inv = Invitation{ID: inviteID(d[:]), Subject: subject, Expires: s.now().UTC().Add(ttl)}
	err = s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		if err := dropExpired(b, s.now()); err != nil {
			return err
		}
		v, err := json.Marshal(inv)
		if err != nil {
			return err
		}
		return b.Put(d[:], v)
	})
	if err != nil {
		return "", Invitation{}, err
	}
	return secret, inv, nil
}

func dropExpired(b *bolt.Bucket, now time.Time) error {
	var drop [][]byte
	if err := b.ForEach(func(k, v []byte) error {
		var inv Invitation
		if json.Unmarshal(v, &inv) != nil || !now.Before(inv.Expires) {
			drop = append(drop, append([]byte(nil), k...))
		}
		return nil
	}); err != nil {
		return err
	}
	for _, k := range drop {
		if err := b.Delete(k); err != nil {
			return err
		}
	}
	return nil
}

// Invitations lists the outstanding invitations, never their secrets.
func (s *Store) Invitations() ([]Invitation, error) {
	var out []Invitation
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucket).ForEach(func(_, v []byte) error {
			var inv Invitation
			if err := json.Unmarshal(v, &inv); err != nil {
				return err
			}
			if s.now().Before(inv.Expires) {
				out = append(out, inv)
			}
			return nil
		})
	})
	return out, err
}

// RevokeInvitation removes an outstanding invitation by id.
func (s *Store) RevokeInvitation(id string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		var hit []byte
		if err := b.ForEach(func(k, _ []byte) error {
			if inviteID(k) == id {
				hit = append([]byte(nil), k...)
			}
			return nil
		}); err != nil {
			return err
		}
		if hit == nil {
			return ErrNoInvitation
		}
		return b.Delete(hit)
	})
}

// Register completes a registration if secret is a valid outstanding invitation
// and the (channel, sender) pair is free and not rate limited: bind is called to
// give the pair to the invited person, and the invitation is spent only if it
// succeeds. free says the pair is bound to nobody, and known that the person
// exists. It reports only whether it did. Every attempt, whatever it finds, does
// the same comparison of the secret's digest against every outstanding invitation
// and a fixed dummy, so no outcome is cheaper than another (ADR-0020 points 3 and
// 4). A failed attempt counts against the pair; an attempt past the limit still
// runs the comparison and cannot succeed.
func (s *Store) Register(channel, sender, secret string, free func(channel, sender string) bool, known func(subject string) bool, bind func(channel, sender, subject string) error) (subject string, ok bool) {
	s.reg.Lock()
	defer s.reg.Unlock()
	valid := channelRE.MatchString(channel) && sender != "" && len(sender) <= MaxSenderLen && !strings.ContainsRune(sender, 0)
	now := s.now()
	pair := channel + "\x00" + sender
	suppressed := s.lim.suppressed(pair, now)
	d := digest(secret)

	var hit []byte
	var inv Invitation
	match := 0
	_ = s.db.View(func(tx *bolt.Tx) error {
		_ = subtle.ConstantTimeCompare(d[:], dummy[:]) // the comparison that always runs
		s.compares++
		return tx.Bucket(bucket).ForEach(func(k, v []byte) error {
			s.compares++
			if subtle.ConstantTimeCompare(d[:], k) == 1 {
				match = 1
				hit = append([]byte(nil), k...)
				_ = json.Unmarshal(v, &inv)
			}
			return nil
		})
	})
	if valid && match == 1 && now.Before(inv.Expires) && !suppressed && free(channel, sender) && known(inv.Subject) {
		if bind(channel, sender, inv.Subject) == nil {
			_ = s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(bucket).Delete(hit) })
			return inv.Subject, true
		}
	}
	s.lim.fail(pair, now)
	return "", false
}

// Compares is how many digest comparisons registration has made.
func (s *Store) Compares() int64 {
	s.reg.Lock()
	defer s.reg.Unlock()
	return s.compares
}
