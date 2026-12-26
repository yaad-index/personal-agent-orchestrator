// Package notice keeps the conditions the operator must know of, for the
// management UI to show as banners until the operator dismisses each.
//
// A notice is keyed by the condition it stands for, such as "profile:<file>".
// Its source raises it while the condition holds and clears it when the
// condition is gone. A dismissed notice stays hidden while its condition
// holds as it was; it shows again when the condition is raised with
// different text, or clears and comes back.
//
// The store is in memory. After a restart each source detects its conditions
// afresh, so a condition still there shows again, dismissed or not.
package notice

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Notice is one condition the operator must know of: what failed and why,
// and since when it has held as it reads now.
type Notice struct {
	Key   string
	Text  string
	Since time.Time
	// Rev is the notice's revision: it changes each time the notice is
	// raised anew, and a dismissal names the one it saw.
	Rev uint64
}

type entry struct {
	text      string
	since     time.Time
	rev       uint64
	dismissed bool
}

// Store holds the notices. The zero value is not ready; use New. Every
// method of a nil *Store does nothing, so a source may be given none.
type Store struct {
	now func() time.Time

	mu  sync.Mutex
	m   map[string]*entry
	rev uint64
}

// New returns an empty store that stamps notices with the time now gives;
// nil is time.Now.
func New(now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{now: now, m: map[string]*entry{}}
}

// Raise says the condition key holds, as text describes it. Raising it again
// with the same text changes nothing; with different text it shows again,
// even if it was dismissed.
func (s *Store) Raise(key, text string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raise(key, text, s.now())
}

func (s *Store) raise(key, text string, now time.Time) {
	if e, ok := s.m[key]; ok && e.text == text {
		return
	}
	s.rev++
	s.m[key] = &entry{text: text, since: now, rev: s.rev}
}

// Clear says the condition key no longer holds. Raised again later, it shows
// again.
func (s *Store) Clear(key string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, key)
}

// Set raises key with text, or clears it when text is empty.
func (s *Store) Set(key, text string) {
	if text == "" {
		s.Clear(key)
		return
	}
	s.Raise(key, text)
}

// Sync makes the notices whose keys start with prefix exactly those in
// current, by key: each in it is raised, and every other one under prefix is
// cleared. Those it raises are seen at one moment, so they list by key.
// Every key in current must start with prefix.
func (s *Store) Sync(prefix string, current map[string]string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.m {
		if _, ok := current[k]; !ok && strings.HasPrefix(k, prefix) {
			delete(s.m, k)
		}
	}
	now := s.now()
	for k, text := range current {
		s.raise(k, text, now)
	}
}

// ErrNotFound is a dismissal of a notice there is none of.
var ErrNotFound = errors.New("no such notice")

// ErrChanged is a dismissal of a notice that has changed since it was read:
// what it says now was not seen, so it stays.
var ErrChanged = errors.New("the notice has changed since it was read")

// Dismiss hides the notice key, as it read at revision rev, until its
// condition changes. A notice raised again since, with other text or after
// it cleared, is not dismissed (ErrChanged); one there is none of is
// ErrNotFound.
func (s *Store) Dismiss(key string, rev uint64) error {
	if s == nil {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.m[key]
	switch {
	case !ok:
		return ErrNotFound
	case e.rev != rev:
		return ErrChanged
	}
	e.dismissed = true
	return nil
}

// List returns the notices not dismissed, oldest first, those raised at the
// same moment by key.
func (s *Store) List() []Notice {
	out := []Notice{}
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, e := range s.m {
		if !e.dismissed {
			out = append(out, Notice{Key: k, Text: e.text, Since: e.since, Rev: e.rev})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Since.Equal(out[j].Since) {
			return out[i].Since.Before(out[j].Since)
		}
		return out[i].Key < out[j].Key
	})
	return out
}
