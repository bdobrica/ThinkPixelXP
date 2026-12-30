package judge

import (
	"bytes"
	"encoding/json"
	"errors"
	"time"

	bolt "go.etcd.io/bbolt"

	cp "thinkpixelxp/controlplane"
	xp "thinkpixelxp/sdk/go/assignment"
)

// Queue is a local, scope-bound spool. It takes the file lock only for one
// transaction at a time, so submitting and reading can continue during inference.
type Queue struct {
	Path  string
	Scope xp.Scope
}

type Record struct {
	Job   Job    `json:"job"`
	State string `json:"state"`
	Event []byte `json:"event_base64,omitempty"`
}

func (q Queue) Submit(job Job) error {
	return q.access(job.ID, func(bucket *bolt.Bucket, key []byte) error {
		if bucket.Get(key) != nil {
			return errors.New("judge job already exists")
		}
		return bucket.Put(key, wire(Record{Job: job, State: "queued"}))
	})
}

func (q Queue) Load(id string) (record Record, err error) {
	err = q.access(id, func(bucket *bolt.Bucket, key []byte) error {
		return readRecord(bucket, key, &record)
	})
	return record, err
}

func (q Queue) Claim(id string) error {
	return q.transition(id, "queued", "running", nil)
}

func (q Queue) Save(id string, event []byte) error {
	return q.transition(id, "running", "saved", event)
}

func (q Queue) transition(id, from, to string, event []byte) error {
	return q.access(id, func(bucket *bolt.Bucket, key []byte) error {
		var record Record
		if err := readRecord(bucket, key, &record); err != nil {
			return err
		}
		if record.State != from {
			return errors.New("judge job state changed")
		}
		record.State, record.Event = to, event
		return bucket.Put(key, wire(record))
	})
}

func readRecord(bucket *bolt.Bucket, key []byte, record *Record) error {
	data := bucket.Get(key)
	if data == nil {
		return errors.New("judge job not found")
	}
	if err := json.Unmarshal(data, record); err != nil || "job:"+record.Job.ID != string(key) {
		return errors.New("invalid saved judge job")
	}
	return nil
}

func (q Queue) access(id string, action func(*bolt.Bucket, []byte) error) error {
	if q.Path == "" || !cp.ValidScope(q.Scope) || !cp.ValidID(id) {
		return errors.New("configure the XP scope and XP_JUDGE_QUEUE and supply a valid job ID")
	}
	db, err := bolt.Open(q.Path, 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return errors.New("judge queue unavailable")
	}
	defer db.Close()
	return db.Update(func(tx *bolt.Tx) error {
		bucket, err := tx.CreateBucketIfNotExists([]byte("xp-judge-1"))
		if err != nil {
			return err
		}
		key := []byte("scope") // Job keys cannot collide with queue metadata.
		binding := wire(q.Scope)
		if current := bucket.Get(key); current == nil {
			if err := bucket.Put(key, binding); err != nil {
				return err
			}
		} else if !bytes.Equal(current, binding) {
			return errors.New("judge queue belongs to a different XP scope")
		}
		return action(bucket, []byte("job:"+id))
	})
}
