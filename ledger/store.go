package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"thinkpixelxp/backbone"
	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Store atomically replaces only derived generations; it never edits raw evidence.
type Store struct {
	db       *bolt.DB
	scope    xp.Scope
	maxBytes int64
}

func Open(path string, scope xp.Scope, maxBytes int64) (*Store, error) {
	if !backbone.ValidScope(scope) || maxBytes < 1 {
		return nil, ErrReference
	}
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return nil, ErrStorage
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, ErrStorage
	}
	err = db.Update(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte("ledger-v1")) == nil {
			if key, _ := tx.Cursor().First(); key != nil {
				return ErrReference
			}
		}
		b, err := tx.CreateBucketIfNotExists([]byte("ledger-v1"))
		if err != nil {
			return err
		}
		binding := wire(scope)
		if old := b.Get([]byte("scope")); old != nil && !bytes.Equal(old, binding) {
			return ErrReference
		}
		return b.Put([]byte("scope"), binding)
	})
	if err != nil {
		db.Close()
		return nil, ErrReference
	}
	return &Store{db, scope, maxBytes}, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) Load() (Projection, error) {
	var out Projection
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("ledger-v1")).Get([]byte("projection"))
		if b == nil {
			return nil
		}
		if json.Unmarshal(b, &out) != nil || out.SchemaVersion != "1.0.0" || !same(out.Scope, s.scope) {
			return ErrReference
		}
		return nil
	})
	if err != nil {
		return Projection{}, ErrStorage
	}
	return out, nil
}
func (s *Store) Commit(ctx context.Context, p Projection) error {
	if !same(p.Scope, s.scope) || p.SchemaVersion != "1.0.0" {
		return ErrReference
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		bucket := tx.Bucket([]byte("ledger-v1"))
		var old Projection
		if b := bucket.Get([]byte("projection")); b != nil {
			if json.Unmarshal(b, &old) != nil || old.SchemaVersion != "1.0.0" || !same(old.Scope, s.scope) {
				return ErrStorage
			}
		}
		expected := p.Revision
		oldRevision := old.Revision
		p.Revision = 0
		old.Revision = 0
		if same(old, p) {
			return nil
		}
		if expected != oldRevision || oldRevision == ^uint64(0) {
			return ErrStorage
		}
		p.Revision = oldRevision + 1
		data := wire(p)
		if int64(len(data)) > s.maxBytes {
			return ErrCapacity
		}
		if _, err := contracts.Validate("urn:thinkpixel:xp:ledger-projection:1.0.0", data); err != nil {
			return ErrReference
		}
		if err := bucket.Put([]byte("projection"), data); err != nil {
			return ErrStorage
		}
		return nil
	})
}
