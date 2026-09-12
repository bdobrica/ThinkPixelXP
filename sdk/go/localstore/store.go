// Package localstore provides a local, crash-safe assignment.Store and cache backend.
// One process owns a database handle; share it across local clients/goroutines.
package localstore

import (
	"encoding/json"
	"errors"
	bolt "go.etcd.io/bbolt"
	"os"
	"path/filepath"
	"strconv"
	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
	"time"
)

type Store struct{ db *bolt.DB }

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, errors.New("local store directory unavailable")
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, errors.New("local store unavailable")
	}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, name := range []string{"facts", "pins", "ids", "cache"} {
			if _, e := tx.CreateBucketIfNotExists([]byte(name)); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) Load(key string) (out []byte, err error) {
	err = s.db.View(func(tx *bolt.Tx) error {
		out = append([]byte(nil), tx.Bucket([]byte("cache")).Get([]byte(key))...)
		return nil
	})
	return
}
func (s *Store) Save(key string, data []byte) error {
	return s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket([]byte("cache")).Put([]byte(key), data) })
}
func (s *Store) Resolve(scope xp.Scope, e xp.Experiment, subject xp.Subject, workflow string, create func() (xp.Result, error)) (out xp.Result, err error) {
	if _, err = xp.HashDetails(scope, e, subject); err != nil {
		return out, err
	}
	prefix := []string{scope.OrganizationID, scope.ProjectID, scope.EnvironmentID}
	key := func(parts ...string) []byte {
		return xp.EncodeFields(append(append([]string{}, prefix...), parts...)...)
	}
	factKey := key(e.ExperimentID, strconv.FormatInt(e.ExperimentVersion, 10), subject.Unit, subject.SubjectID)
	pinKey := key(workflow, e.ExperimentID)
	err = s.db.Update(func(tx *bolt.Tx) error {
		facts, pins, ids := tx.Bucket([]byte("facts")), tx.Bucket([]byte("pins")), tx.Bucket([]byte("ids"))
		lookup := factKey
		if workflow != "" {
			if pinned := pins.Get(pinKey); pinned != nil {
				lookup = pinned
			}
		}
		body := facts.Get(lookup)
		var a xp.Assignment
		if body != nil {
			if _, e := contracts.Validate(contracts.Semantic+"Assignment", body); e != nil {
				return errors.New("invalid retained fact")
			}
			if json.Unmarshal(body, &a) != nil || a.Subject != subject {
				return errors.New("workflow subject mismatch")
			}
		} else {
			if string(lookup) != string(factKey) {
				return errors.New("missing pinned fact")
			}
			result, e2 := create()
			if e2 != nil {
				return e2
			}
			if result.Status != "assigned" {
				out = result
				return nil
			}
			if result.Assignment == nil {
				return errors.New("missing assignment")
			}
			a = *result.Assignment
			if a.ExperimentID != e.ExperimentID || a.ExperimentVersion != e.ExperimentVersion || a.Subject != subject {
				return errors.New("assignment identity conflict")
			}
			matched := false
			for _, v := range e.Variants {
				if v.VariantID == a.VariantID && v.Pipeline == a.Pipeline {
					matched = true
				}
			}
			if !matched {
				return errors.New("assignment variant conflict")
			}
			body, e2 = json.Marshal(a)
			if e2 != nil {
				return e2
			}
			if _, e2 = contracts.Validate(contracts.Semantic+"Assignment", body); e2 != nil {
				return e2
			}
			idKey := key(a.AssignmentID)
			if ids.Get(idKey) != nil {
				return errors.New("assignment ID reuse")
			}
			if e2 = ids.Put(idKey, factKey); e2 != nil {
				return e2
			}
			if e2 = facts.Put(factKey, body); e2 != nil {
				return e2
			}
		}
		if workflow != "" {
			if e2 := pins.Put(pinKey, lookup); e2 != nil {
				return e2
			}
		}
		out = xp.Result{Status: "assigned", Assignment: &a}
		return nil
	})
	if err != nil {
		return xp.Result{}, errors.New("local assignment transaction failed")
	}
	return out, nil
}
