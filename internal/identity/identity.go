// Package identity holds who the humans are and which external sender ids are
// theirs (ADR-0019 points 3 to 5). A human is a subject (ADR-0012); a binding
// ties one (channel, per-sender id) pair to exactly one subject. The pair is
// created at registration, and the operator can revoke it. An id with no binding
// resolves to nobody.
package identity

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

var (
	// ErrNoSubject means no subject has that name.
	ErrNoSubject = errors.New("no such subject")
	// ErrSubjectExists means a subject already has that name.
	ErrSubjectExists = errors.New("subject already exists")
	// ErrBound means the (channel, sender) pair is already bound to a subject.
	ErrBound = errors.New("sender already bound")
	// ErrNoBinding means the (channel, sender) pair is not bound.
	ErrNoBinding = errors.New("no such binding")
	// ErrInvalid means a name, channel or sender id is not acceptable.
	ErrInvalid = errors.New("invalid value")
)

var (
	subjects = []byte("subjects") // subject name -> record
	bindings = []byte("bindings") // channel NUL sender -> subject name

	nameRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	tagRE     = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	channelRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

// MaxSenderLen bounds a per-sender id. It is opaque to pao: the platform's own
// authenticated value, kept exactly as given.
const MaxSenderLen = 256

// Binding is one (channel, sender) pair and the subject it resolves to.
type Binding struct {
	Channel string
	Sender  string
	Subject string
}

// Subject is a human known to pao.
type Subject struct {
	Name    string
	Created time.Time
	// Operator marks a human acting as the operator (ADR-0022). Only the operator
	// surface sets it.
	Operator bool
	// Permission retains the existing base channel. An empty base uses
	// private delivery. Empty overrides follow the current base.
	Permission                                string
	NotificationChannel, PermissionAskChannel string
	// ChatLevel is the least level of pao's notices shown in the subject's
	// chat (ADR-0148 point 3): "" is the default, warn. Every notice is
	// written to the subject's operational folder whatever it is.
	ChatLevel string
	// Tags are the tags the subject carries (ADR-0068 point 2), which bound
	// what it may give. Only the operator surface changes them.
	Tags []string
	// Skills is the subject's own skills source (ADR-0070 point 1), looked up
	// before the node's for the subject's agents; empty for none. Only the
	// operator surface sets it.
	Skills string
}

// record is what is stored for a subject.
type record struct {
	Created              time.Time `json:"created"`
	Operator             bool      `json:"operator,omitempty"`
	Permission           string    `json:"permission,omitempty"`
	NotificationChannel  string    `json:"notification_channel,omitempty"`
	PermissionAskChannel string    `json:"permission_ask_channel,omitempty"`
	ChatLevel            string    `json:"chat_level,omitempty"`
	Tags                 []string  `json:"tags,omitempty"`
	Skills               string    `json:"skills,omitempty"`
}

func (r record) bytes() []byte {
	b, _ := json.Marshal(r)
	return b
}

func parseRecord(v []byte) record {
	var r record
	if json.Unmarshal(v, &r) != nil {
		return record{}
	}
	return r
}

// Store is safe for concurrent use.
type Store struct {
	db  *bolt.DB
	now func() time.Time
	lim *limiter
	// compares counts the digest comparisons registration makes, so a test can
	// hold every outcome to the same work.
	compares atomic.Int64
}

// Open opens (creating if needed) the store at path.
func Open(path string) (*Store, error) {
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, err
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		for _, b := range [][]byte{subjects, bindings, invites} {
			if _, err := tx.CreateBucketIfNotExists(b); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db, now: time.Now, lim: &limiter{failures: map[string][]time.Time{}, max: DefaultFailures, window: DefaultWindow, track: maxTracked}}, nil
}

// Close closes the store.
func (s *Store) Close() error { return s.db.Close() }

func checkName(name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("%w: subject name %q", ErrInvalid, name)
	}
	return nil
}

func bindingKey(channel, sender string) ([]byte, error) {
	if !channelRE.MatchString(channel) {
		return nil, fmt.Errorf("%w: channel %q", ErrInvalid, channel)
	}
	if sender == "" || len(sender) > MaxSenderLen || strings.ContainsRune(sender, 0) {
		return nil, fmt.Errorf("%w: sender id", ErrInvalid)
	}
	return []byte(channel + "\x00" + sender), nil
}

// AddSubject creates a subject.
func (s *Store) AddSubject(name string) error { return s.add(name, false) }

// AddOperator creates a subject flagged operator, in one step, so a subject is
// never left created and unflagged by a failure between the two (ADR-0082
// point 1).
func (s *Store) AddOperator(name string) error { return s.add(name, true) }

func (s *Store) add(name string, operator bool) error {
	if err := checkName(name); err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(subjects)
		if b.Get([]byte(name)) != nil {
			return ErrSubjectExists
		}
		return b.Put([]byte(name), record{Created: s.now().UTC(), Operator: operator}.bytes())
	})
}

// Subjects lists every subject, by name.
func (s *Store) Subjects() ([]Subject, error) {
	var out []Subject
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(subjects).ForEach(func(k, v []byte) error {
			r := parseRecord(v)
			out = append(out, Subject{Name: string(k), Created: r.Created, Operator: r.Operator, Permission: r.Permission, NotificationChannel: r.NotificationChannel, PermissionAskChannel: r.PermissionAskChannel, ChatLevel: r.ChatLevel, Tags: r.Tags, Skills: r.Skills})
			return nil
		})
	})
	return out, err
}

// RemoveSubject deletes a subject and every binding that resolves to it.
func (s *Store) RemoveSubject(name string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		sb := tx.Bucket(subjects)
		if sb.Get([]byte(name)) == nil {
			return ErrNoSubject
		}
		bb := tx.Bucket(bindings)
		var drop [][]byte
		if err := bb.ForEach(func(k, v []byte) error {
			if string(v) == name {
				drop = append(drop, append([]byte(nil), k...))
			}
			return nil
		}); err != nil {
			return err
		}
		for _, k := range drop {
			if err := bb.Delete(k); err != nil {
				return err
			}
		}
		return sb.Delete([]byte(name))
	})
}

// Bind ties (channel, sender) to the subject. A pair that is already bound,
// even to the same subject, is refused: moving an id is a revoke and a bind, so
// it is always the operator's visible act.
func (s *Store) Bind(channel, sender, subject string) error {
	key, err := bindingKey(channel, sender)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		if tx.Bucket(subjects).Get([]byte(subject)) == nil {
			return ErrNoSubject
		}
		bb := tx.Bucket(bindings)
		if bb.Get(key) != nil {
			return ErrBound
		}
		return bb.Put(key, []byte(subject))
	})
}

// Revoke removes a binding; the pair falls back to unbound.
func (s *Store) Revoke(channel, sender string) error {
	key, err := bindingKey(channel, sender)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		bb := tx.Bucket(bindings)
		if bb.Get(key) == nil {
			return ErrNoBinding
		}
		return bb.Delete(key)
	})
}

// Resolve returns the subject a (channel, sender) pair is bound to. An unbound
// pair, and one that is not even well-formed, resolve to nobody and the same
// answer: ok is false.
func (s *Store) Resolve(channel, sender string) (subject string, ok bool) {
	key, err := bindingKey(channel, sender)
	if err != nil {
		return "", false
	}
	_ = s.db.View(func(tx *bolt.Tx) error {
		if v := tx.Bucket(bindings).Get(key); v != nil {
			subject, ok = string(v), true
		}
		return nil
	})
	return subject, ok
}

// Bindings lists every binding, optionally only those of one subject.
func (s *Store) Bindings(subject string) ([]Binding, error) {
	var out []Binding
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bindings).ForEach(func(k, v []byte) error {
			if subject != "" && string(v) != subject {
				return nil
			}
			ch, snd, _ := strings.Cut(string(k), "\x00")
			out = append(out, Binding{Channel: ch, Sender: snd, Subject: string(v)})
			return nil
		})
	})
	return out, err
}

// SetOperator flags a subject as a human acting as the operator, or clears the
// flag (ADR-0022 points 1 and 2). It is the only way the flag changes, and it is
// reached from the operator's surface alone.
func (s *Store) SetOperator(name string, on bool) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(subjects)
		v := b.Get([]byte(name))
		if v == nil {
			return ErrNoSubject
		}
		r := parseRecord(v)
		r.Operator = on
		return b.Put([]byte(name), r.bytes())
	})
}

// ChangeTags removes remove from the tags the subject carries and adds add,
// in one change, and returns the tags it then carries (ADR-0068 point 7). It
// is reached from the operator's surface alone. Adding a tag it carries, or
// removing one it does not, changes nothing; a tag in both lists, or one that
// is not a tag name, is refused.
func (s *Store) ChangeTags(name string, add, remove []string) ([]string, error) {
	for _, t := range append(slices.Clone(add), remove...) {
		if !tagRE.MatchString(t) {
			return nil, fmt.Errorf("%w: tag %q", ErrInvalid, t)
		}
	}
	for _, t := range add {
		if slices.Contains(remove, t) {
			return nil, fmt.Errorf("%w: tag %q is both added and removed", ErrInvalid, t)
		}
	}
	var out []string
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(subjects)
		v := b.Get([]byte(name))
		if v == nil {
			return ErrNoSubject
		}
		r := parseRecord(v)
		r.Tags = slices.DeleteFunc(r.Tags, func(t string) bool { return slices.Contains(remove, t) })
		for _, t := range add {
			if !slices.Contains(r.Tags, t) {
				r.Tags = append(r.Tags, t)
			}
		}
		out = slices.Clone(r.Tags)
		return b.Put([]byte(name), r.bytes())
	})
	return out, err
}

// SetPermission sets the subject's permission channel, by name, or with ""
// goes back to the subject's private conversation (ADR-0058 point 6). Whether
// the channel is one of the subject's is the caller's to check: the store does
// not know the channels.
func (s *Store) SetPermission(name, channel string) error {
	return s.SetChannel(name, "base", channel)
}

// SetChannel updates one preference without overwriting concurrent edits to the others.
func (s *Store) SetChannel(name, purpose, channel string) error {
	if channel != "" && !channelRE.MatchString(channel) {
		return fmt.Errorf("%w: channel %q", ErrInvalid, channel)
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(subjects)
		v := b.Get([]byte(name))
		if v == nil {
			return ErrNoSubject
		}
		r := parseRecord(v)
		switch purpose {
		case "base":
			r.Permission = channel
		case "notification":
			r.NotificationChannel = channel
		case "permission-ask":
			r.PermissionAskChannel = channel
		default:
			return fmt.Errorf("%w: unknown channel purpose %q", ErrInvalid, purpose)
		}
		return b.Put([]byte(name), r.bytes())
	})
}

// SetChatLevel sets the least level of pao's notices the subject's chat shows
// (ADR-0148 point 3): info, warn or error, or "" to clear it back to the
// default, warn. An explicit level is kept as set, info included, so opting in
// to every notice stays distinct from setting none.
func (s *Store) SetChatLevel(name, level string) error {
	if level != "" {
		if _, err := core.ParseNoticeLevel(level); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalid, err)
		}
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(subjects)
		v := b.Get([]byte(name))
		if v == nil {
			return ErrNoSubject
		}
		r := parseRecord(v)
		r.ChatLevel = level
		return b.Put([]byte(name), r.bytes())
	})
}

// ChatLevel is the least level of pao's notices the subject's chat shows, read
// afresh: the default, warn, for a subject that set none, and for one that
// does not exist.
func (s *Store) ChatLevel(name string) core.NoticeLevel {
	level := core.DefaultChatLevel
	_ = s.db.View(func(tx *bolt.Tx) error {
		if v := tx.Bucket(subjects).Get([]byte(name)); v != nil {
			if raw := parseRecord(v).ChatLevel; raw != "" {
				if l, err := core.ParseNoticeLevel(raw); err == nil {
					level = l
				}
			}
		}
		return nil
	})
	return level
}

// SetSkills sets the subject's own skills source, or with "" removes it
// (ADR-0070 point 1). It is reached from the operator's surface alone. The
// path must be absolute; whether a source is there is the caller's to check.
func (s *Store) SetSkills(name, dir string) error {
	if dir != "" && (!filepath.IsAbs(dir) || filepath.Clean(dir) != dir) {
		return fmt.Errorf("%w: skills source %q is not a clean absolute path", ErrInvalid, dir)
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(subjects)
		v := b.Get([]byte(name))
		if v == nil {
			return ErrNoSubject
		}
		r := parseRecord(v)
		r.Skills = dir
		return b.Put([]byte(name), r.bytes())
	})
}

// Permission is the subject's permission channel, read afresh: "" for its
// private conversation, and for a subject that does not exist.
func (s *Store) Permission(name string) string {
	base, _, _ := s.Channels(name)
	return base
}

// Channels reads the base and optional overrides together on each delivery.
func (s *Store) Channels(name string) (base, notification, ask string) {
	_ = s.db.View(func(tx *bolt.Tx) error {
		if v := tx.Bucket(subjects).Get([]byte(name)); v != nil {
			r := parseRecord(v)
			base, notification, ask = r.Permission, r.NotificationChannel, r.PermissionAskChannel
		}
		return nil
	})
	return base, notification, ask
}

// IsOperator reports whether the subject exists and is flagged operator. It is
// read afresh for each inbound (ADR-0022 point 5); a subject that does not exist
// is not an operator.
func (s *Store) IsOperator(name string) bool {
	op := false
	_ = s.db.View(func(tx *bolt.Tx) error {
		if v := tx.Bucket(subjects).Get([]byte(name)); v != nil {
			op = parseRecord(v).Operator
		}
		return nil
	})
	return op
}

// Senders returns the sender ids bound on a channel to the subject, read afresh.
func (s *Store) Senders(subject, channel string) []string {
	var out []string
	_ = s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bindings).ForEach(func(k, v []byte) error {
			if ch, snd, _ := strings.Cut(string(k), "\x00"); ch == channel && string(v) == subject {
				out = append(out, snd)
			}
			return nil
		})
	})
	return out
}

// Operators returns the sender ids bound on a channel to an operator-flagged
// subject, read afresh (ADR-0022).
func (s *Store) Operators(channel string) []string {
	var out []string
	_ = s.db.View(func(tx *bolt.Tx) error {
		sb := tx.Bucket(subjects)
		return tx.Bucket(bindings).ForEach(func(k, v []byte) error {
			ch, snd, _ := strings.Cut(string(k), "\x00")
			if ch != channel {
				return nil
			}
			if parseRecord(sb.Get(v)).Operator {
				out = append(out, snd)
			}
			return nil
		})
	})
	return out
}

// OperatorSubjects returns every subject flagged operator, by name, read
// afresh.
func (s *Store) OperatorSubjects() []string {
	var out []string
	_ = s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(subjects).ForEach(func(k, v []byte) error {
			if parseRecord(v).Operator {
				out = append(out, string(k))
			}
			return nil
		})
	})
	return out
}

// ErrRekeyConflict means a re-key would bind one sender to two subjects in the
// same namespace.
var ErrRekeyConflict = errors.New("re-keying would bind one sender to two subjects")

// ErrRekeyChain means a name a re-key moves bindings onto is itself moved: the
// one name would mean both, and a re-key run again would move bindings twice.
var ErrRekeyChain = errors.New("re-keying onto a name that is itself re-keyed")

// Rekey moves every binding made under a name in to onto the name it maps to,
// in one transaction: a sender's id belongs to the platform connection, so a
// channel's bindings become its provider's (ADR-0058 point 1). Nothing is
// changed if a sender would end up bound to two subjects under one name; the
// error names both. A name that maps to itself, or that no binding uses, is
// left alone, so Rekey run again changes nothing. A name moved onto may not be
// moved itself, or a second run would move its bindings on again.
//
// Before it changes anything, it writes a copy of the whole store to backup,
// which must not exist yet, so a re-key can be undone by hand. It returns the
// number of bindings moved; with none to move, it writes no copy.
func (s *Store) Rekey(to map[string]string, backup string) (int, error) {
	for from, onto := range to {
		if next, ok := to[onto]; ok && next != onto && onto != from {
			return 0, fmt.Errorf("%w: %s moves onto %s, which itself moves onto %s", ErrRekeyChain, from, onto, next)
		}
	}
	type move struct{ from, onto, v []byte }
	var moves []move
	err := s.db.View(func(tx *bolt.Tx) error {
		bb := tx.Bucket(bindings)
		landing := map[string]string{}
		return bb.ForEach(func(k, v []byte) error {
			channel, sender, ok := strings.Cut(string(k), "\x00")
			target, mapped := to[channel]
			if !ok || !mapped || target == channel {
				return nil
			}
			onto, err := bindingKey(target, sender)
			if err != nil {
				return err
			}
			if have := bb.Get(onto); have != nil && string(have) != string(v) {
				return fmt.Errorf("%w: sender %q on %s is %s, and on %s it is %s", ErrRekeyConflict, sender, target, have, channel, v)
			}
			if was, seen := landing[string(onto)]; seen && was != string(v) {
				return fmt.Errorf("%w: sender %q would be both %s and %s on %s", ErrRekeyConflict, sender, was, v, target)
			}
			landing[string(onto)] = string(v)
			moves = append(moves, move{append([]byte(nil), k...), onto, append([]byte(nil), v...)})
			return nil
		})
	})
	if err != nil || len(moves) == 0 {
		return 0, err
	}
	if _, err := os.Lstat(backup); !errors.Is(err, os.ErrNotExist) {
		return 0, fmt.Errorf("could not keep a copy before re-keying: %s is already there", backup)
	}
	if err := s.db.View(func(tx *bolt.Tx) error { return tx.CopyFile(backup, 0o600) }); err != nil {
		return 0, fmt.Errorf("could not keep a copy before re-keying: %w", err)
	}
	return len(moves), s.db.Update(func(tx *bolt.Tx) error {
		bb := tx.Bucket(bindings)
		for _, m := range moves {
			if err := bb.Delete(m.from); err != nil {
				return err
			}
		}
		for _, m := range moves {
			if err := bb.Put(m.onto, m.v); err != nil {
				return err
			}
		}
		return nil
	})
}
