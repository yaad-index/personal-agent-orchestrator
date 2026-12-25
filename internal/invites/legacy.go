package invites

import (
	"encoding/json"
	"errors"
	"os"
	"time"

	bolt "go.etcd.io/bbolt"
)

// ImportLegacy copies the outstanding invitations of an identity.db, which held
// them before they moved here, into the store at to, unless that file is already
// there. The identity.db is opened read only and left as it was, so a downgrade
// finds them. It returns how many it copied.
func ImportLegacy(from, to string, now time.Time) (int, error) {
	if _, err := os.Stat(to); err == nil {
		return 0, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	old, err := bolt.Open(from, 0o600, &bolt.Options{ReadOnly: true, Timeout: time.Second})
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer func() { _ = old.Close() }()
	var keep []kv
	if err := old.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			var inv Invitation
			if json.Unmarshal(v, &inv) == nil && now.Before(inv.Expires) {
				keep = append(keep, kv{append([]byte(nil), k...), append([]byte(nil), v...)})
			}
			return nil
		})
	}); err != nil {
		return 0, err
	}
	// The database is built beside its destination and moved into place whole,
	// so the file at to is always complete: a crash or a failed copy leaves no
	// half-filled store that a retry would take for finished.
	stage := to + ".importing"
	if err := os.Remove(stage); err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	if err := fillStage(stage, keep); err != nil {
		_ = os.Remove(stage)
		return 0, err
	}
	if err := os.Rename(stage, to); err != nil {
		_ = os.Remove(stage)
		return 0, err
	}
	return len(keep), nil
}

type kv struct{ k, v []byte }

// fillStage makes the store at path and puts the invitations in it, synced and
// closed.
func fillStage(path string, keep []kv) error {
	s, err := Open(path)
	if err != nil {
		return err
	}
	err = s.db.Update(func(tx *bolt.Tx) error {
		for _, e := range keep {
			if err := tx.Bucket(bucket).Put(e.k, e.v); err != nil {
				return err
			}
		}
		return nil
	})
	if cerr := s.Close(); err == nil {
		err = cerr
	}
	return err
}
