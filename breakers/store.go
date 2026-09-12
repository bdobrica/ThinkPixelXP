package breakers

import (
	"context"
	"encoding/json"
	bolt "go.etcd.io/bbolt"
	"os"
	"path/filepath"
	"time"
)

// Store is the bounded, single-owner bbolt adapter. Preserve it across restart;
// replacing it resets safety accounting and is NOT a recovery procedure.
type Store struct {
	db         *bolt.DB
	policy     Policy
	maxRecords int
}

func Open(path string, policy Policy, maxRecords int) (*Store, error) {
	return open(path, policy, maxRecords, false)
}

// Provision creates a new authority exclusively. It must only be called by the
// initial operator provisioning path, never as fallback for a failed Open.
func Provision(path string, policy Policy, maxRecords int) (*Store, error) {
	return open(path, policy, maxRecords, true)
}
func open(path string, policy Policy, maxRecords int, create bool) (*Store, error) {
	if validatePolicy(policy) != nil || maxRecords < 1 || maxRecords > 100000 {
		return nil, ErrInvalid
	}
	if create {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, ErrUnavailable
		}
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second, OpenFile: func(name string, flags int, mode os.FileMode) (*os.File, error) {
		if create {
			flags |= os.O_EXCL
		} else {
			flags &^= os.O_CREATE
		}
		return os.OpenFile(name, flags, mode)
	}})
	if err != nil {
		return nil, ErrUnavailable
	}
	s := &Store{db: db, policy: policy, maxRecords: maxRecords}
	err = db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("breakers-v1"))
		if b != nil {
			raw := b.Get([]byte("state"))
			if raw == nil {
				return ErrUnavailable
			}
			var old State
			if json.Unmarshal(raw, &old) != nil || string(bytes(old.Policy)) != string(bytes(policy)) {
				return ErrConflict
			}
			return nil
		}
		if !create {
			return ErrUnavailable
		}
		if key, _ := tx.Cursor().First(); key != nil {
			return ErrConflict
		}
		b, e := tx.CreateBucket([]byte("breakers-v1"))
		if e != nil {
			return e
		}
		initial, e := InitialState(policy)
		if e != nil {
			return e
		}
		return b.Put([]byte("state"), bytes(initial))
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) Update(ctx context.Context, fn func(*State) error) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		b := tx.Bucket([]byte("breakers-v1"))
		if b == nil {
			return ErrUnavailable
		}
		var state State
		if json.Unmarshal(b.Get([]byte("state")), &state) != nil || string(bytes(state.Policy)) != string(bytes(s.policy)) || state.Executions == nil || state.Receipts == nil || state.Delivered < 0 || state.Delivered > len(state.Audit) {
			return ErrUnavailable
		}
		beforeReceipts, beforeAudit := len(state.Receipts), len(state.Audit)
		if err := fn(&state); err != nil {
			return err
		}
		// Never admit new reservations without room for their trip/pause audit.
		if len(state.Receipts) > beforeReceipts && beforeAudit+2 > s.maxRecords {
			return ErrFull
		}
		if string(bytes(state.Policy)) != string(bytes(s.policy)) {
			return ErrConflict
		}
		if len(state.Executions) > s.maxRecords || len(state.Receipts) > s.maxRecords || len(state.Audit) > s.maxRecords {
			return ErrFull
		}
		raw := bytes(state)
		if len(raw) > 64<<20 {
			return ErrFull
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return b.Put([]byte("state"), raw)
	})
}
