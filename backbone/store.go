package backbone

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	xp "thinkpixelxp/sdk/go/assignment"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Limits bound logical retained payload bytes, queued/retained records, and
// lifetime identity receipts. Filesystem quotas must additionally cover DB overhead.
type Limits struct {
	MaxBytes                  int64
	MaxRecords, MaxIdentities int
}

func SpoolLimits() Limits { return Limits{64 << 20, 10000, 1000000} }
func InboxLimits() Limits { return Limits{1 << 30, 1000000, 1000000} }

type Record struct {
	Body       []byte    `json:"body_base64"`
	ReceivedAt time.Time `json:"received_at"`
}

// Store is a single-owner scoped outbox or inbox. Never share a path between roles.
type Store struct {
	db        *bolt.DB
	scope     xp.Scope
	role      string
	limits    Limits
	publishMu sync.Mutex
}

func Open(path string, scope xp.Scope, role string, limits Limits) (*Store, error) {
	if !ValidScope(scope) || (role != "outbox" && role != "inbox") || limits.MaxBytes < MaxEventBytes || limits.MaxRecords < 1 || limits.MaxIdentities < 1 {
		return nil, ErrInvalid
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, ErrUnavailable
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, ErrUnavailable
	}
	s := &Store{db: db, scope: scope, role: role, limits: limits}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, name := range []string{"meta", "events", "assignments", "records", "quarantine"} {
			if _, e := tx.CreateBucketIfNotExists([]byte(name)); e != nil {
				return e
			}
		}
		meta := tx.Bucket([]byte("meta"))
		binding := []byte("1:" + role + ":" + Prefix(scope))
		if old := meta.Get([]byte("binding")); old != nil && !bytes.Equal(old, binding) {
			return ErrScope
		}
		return meta.Put([]byte("binding"), binding)
	})
	if err != nil {
		db.Close()
		return nil, ErrScope
	}
	return s, nil
}
func (s *Store) Close() error    { return s.db.Close() }
func (s *Store) Scope() xp.Scope { return s.scope }

// Snapshot copies a consistent raw inbox view. It fails instead of returning a
// truncated population when a materializer's resource bounds are exceeded.
func (s *Store) Snapshot(ctx context.Context, maxRecords int, maxBytes int64) ([]Record, error) {
	if s.role != "inbox" || maxRecords < 1 || maxBytes < 1 {
		return nil, ErrInvalid
	}
	out := []Record{}
	err := s.db.View(func(tx *bolt.Tx) error {
		var size int64
		return tx.Bucket([]byte("records")).ForEach(func(_, b []byte) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			size += int64(len(b))
			if len(out) >= maxRecords || size > maxBytes {
				return ErrFull
			}
			var r Record
			if err := json.Unmarshal(b, &r); err != nil {
				return err
			}
			out = append(out, r)
			return nil
		})
	})
	if err != nil {
		return nil, storageError(err)
	}
	return out, nil
}

type usage struct {
	Bytes               int64
	Records, Identities int
}

func getUsage(tx *bolt.Tx) usage {
	var u usage
	_ = json.Unmarshal(tx.Bucket([]byte("meta")).Get([]byte("usage")), &u)
	return u
}
func putUsage(tx *bolt.Tx, u usage) error {
	b, _ := json.Marshal(u)
	return tx.Bucket([]byte("meta")).Put([]byte("usage"), b)
}

func storageError(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrConflict) || errors.Is(err, ErrFull) || errors.Is(err, ErrScope) || errors.Is(err, ErrInvalid) {
		return err
	}
	return ErrUnavailable
}

// Enqueue performs no network operation. Its success means locally persisted,
// not broker-acknowledged. The caller must authorize scope/producer first.
func (s *Store) Enqueue(ctx context.Context, body []byte) error {
	if s.role != "outbox" {
		return ErrInvalid
	}
	return s.insert(ctx, "", body)
}

// Accept atomically commits raw evidence and immutable identity indexes before
// acknowledgement. Records require separate ledger reference checks before analysis.
func (s *Store) Accept(ctx context.Context, subject string, body []byte) error {
	if s.role != "inbox" {
		return ErrInvalid
	}
	return s.insert(ctx, subject, body)
}

func (s *Store) insert(ctx context.Context, subject string, body []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	e, err := Parse(body)
	if err != nil {
		return err
	}
	if e.scope != s.scope || (subject != "" && subject != e.Subject()) {
		return ErrScope
	}
	record, _ := json.Marshal(Record{Body: body, ReceivedAt: time.Now().UTC()})
	return storageError(s.db.Update(func(tx *bolt.Tx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		events, assignments := tx.Bucket([]byte("events")), tx.Bucket([]byte("assignments"))
		if previous := events.Get([]byte(e.id)); previous != nil {
			if string(previous) != e.digest {
				return ErrConflict
			}
			return nil
		}
		if e.assignmentID != "" {
			if previous := assignments.Get([]byte(e.assignmentID)); previous != nil && string(previous) != e.assignmentDigest {
				return ErrConflict
			}
		}
		u := getUsage(tx)
		if u.Bytes+int64(len(record)) > s.limits.MaxBytes || u.Records >= s.limits.MaxRecords || u.Identities >= s.limits.MaxIdentities {
			return ErrFull
		}
		if err := events.Put([]byte(e.id), []byte(e.digest)); err != nil {
			return err
		}
		if e.assignmentID != "" {
			if err := assignments.Put([]byte(e.assignmentID), []byte(e.assignmentDigest)); err != nil {
				return err
			}
		}
		if err := tx.Bucket([]byte("records")).Put([]byte(e.id), record); err != nil {
			return err
		}
		u.Bytes += int64(len(record))
		u.Records++
		u.Identities++
		return putUsage(tx, u)
	}))
}

// Get preserves receipt time and exact original envelope bytes through redelivery.
func (s *Store) Get(id string) (Record, bool, error) {
	var out Record
	found := false
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("records")).Get([]byte(id))
		if b == nil {
			return nil
		}
		found = true
		return json.Unmarshal(b, &out)
	})
	return out, found, storageError(err)
}

// Scan reads at most limit raw records, ordered lexically by event ID (not event
// time). Callers reconcile references from unchanged evidence, never arrival order.
func (s *Store) Scan(after string, limit int) ([]Record, error) {
	if limit < 1 || limit > 1000 {
		return nil, ErrInvalid
	}
	out := []Record{}
	err := s.db.View(func(tx *bolt.Tx) error {
		c := tx.Bucket([]byte("records")).Cursor()
		k, v := c.First()
		if after != "" {
			k, v = c.Seek([]byte(after))
			if bytes.Equal(k, []byte(after)) {
				k, v = c.Next()
			}
		}
		for ; k != nil && len(out) < limit; k, v = c.Next() {
			var r Record
			if err := json.Unmarshal(v, &r); err != nil {
				return err
			}
			out = append(out, r)
		}
		return nil
	})
	return out, storageError(err)
}

// Quarantine durably records poison/conflicting deliveries before they are ACKed.
// A full quarantine fails closed: the consumer leaves evidence unacknowledged.
func (s *Store) Quarantine(ctx context.Context, subject string, body []byte, reason string) error {
	if s.role != "inbox" || len(body) > 2*MaxEventBytes || len(subject) > 2048 {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if reason != "invalid" && reason != "conflict" && reason != "scope" {
		return ErrInvalid
	}
	sum := sha256.Sum256(xp.EncodeFields(subject, string(body)))
	key := []byte(hex.EncodeToString(sum[:]))
	r, _ := json.Marshal(struct {
		Subject    string    `json:"subject"`
		Body       []byte    `json:"body_base64"`
		Reason     string    `json:"reason"`
		ReceivedAt time.Time `json:"received_at"`
	}{subject, body, reason, time.Now().UTC()})
	return storageError(s.db.Update(func(tx *bolt.Tx) error {
		q := tx.Bucket([]byte("quarantine"))
		if q.Get(key) != nil {
			return nil
		}
		u := getUsage(tx)
		if u.Bytes+int64(len(r)) > s.limits.MaxBytes || u.Records >= s.limits.MaxRecords {
			return ErrFull
		}
		if err := q.Put(key, r); err != nil {
			return err
		}
		u.Bytes += int64(len(r))
		u.Records++
		return putUsage(tx, u)
	}))
}

type Stats struct {
	Bytes                            int64
	Records, Identities, Quarantined int
}

func (s *Store) Stats() (Stats, error) {
	var out Stats
	err := s.db.View(func(tx *bolt.Tx) error {
		u := getUsage(tx)
		out = Stats{u.Bytes, u.Records, u.Identities, tx.Bucket([]byte("quarantine")).Stats().KeyN}
		return nil
	})
	return out, storageError(err)
}

// Publisher returns success only after the durable transport acknowledges storage.
type Publisher interface {
	Publish(context.Context, Event) error
}

// Flush drains a bounded batch, serialized per owning store. A crash between
// publish acknowledgement and deletion safely repeats the original fact.
func (s *Store) Flush(ctx context.Context, p Publisher, limit int) error {
	if s.role != "outbox" || p == nil || limit < 1 || limit > 1000 {
		return ErrInvalid
	}
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	for i := 0; i < limit; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		records, err := s.Scan("", 1)
		if err != nil {
			return err
		}
		if len(records) == 0 {
			return nil
		}
		e, err := Parse(records[0].Body)
		if err != nil {
			return err
		}
		if err = p.Publish(ctx, e); err != nil {
			return err
		}
		err = s.db.Update(func(tx *bolt.Tx) error {
			b := tx.Bucket([]byte("records"))
			r := b.Get([]byte(e.id))
			if r == nil {
				return nil
			}
			u := getUsage(tx)
			u.Bytes -= int64(len(r))
			u.Records--
			if err := b.Delete([]byte(e.id)); err != nil {
				return err
			}
			return putUsage(tx, u)
		})
		if err != nil {
			return ErrUnavailable
		}
	}
	return nil
}
