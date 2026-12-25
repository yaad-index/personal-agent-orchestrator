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
	type kv struct{ k, v []byte }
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
	s, err := Open(to)
	if err != nil {
		return 0, err
	}
	defer func() { _ = s.Close() }()
	err = s.db.Update(func(tx *bolt.Tx) error {
		for _, e := range keep {
			if err := tx.Bucket(bucket).Put(e.k, e.v); err != nil {
				return err
			}
		}
		return nil
	})
	return len(keep), err
}
