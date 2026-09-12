package assignment

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
)

func fixture(t *testing.T) Snapshot {
	t.Helper()
	data, err := os.ReadFile("../../../contracts/assignment/v1/snapshot.example.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSnapshot(data)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func TestConcurrentRetentionAndRefresh(t *testing.T) {
	s := fixture(t)
	c, err := NewClient(s.Scope, func(ArtifactReference, Subject) (bool, error) { return true, nil }, Options{})
	if err != nil || !c.Refresh(s) {
		t.Fatal("client setup", err)
	}
	var wg sync.WaitGroup
	results := make(chan Result, 100)
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := c.Decide("support-ab", Subject{"user", "user-1"}, "production", "workflow-1")
			if err != nil {
				t.Error(err)
			}
			results <- r
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		next := clone(s)
		next.Revision = 2
		next.SnapshotID = "snapshot-2"
		next.Experiments[0].TrafficBasisPoints = 10000
		if !c.Refresh(next) {
			t.Error("refresh failed")
		}
	}()
	wg.Wait()
	close(results)
	var first *Assignment
	for r := range results {
		if r.Status != "assigned" {
			t.Fatal(r)
		}
		if first == nil {
			first = r.Assignment
		}
		if *first != *r.Assignment {
			t.Fatal("assignment changed")
		}
	}
	first.VariantID = "tampered"
	r, _ := c.Decide("support-ab", Subject{"user", "user-1"}, "production", "workflow-1")
	if r.Assignment.VariantID == "tampered" {
		t.Fatal("result aliases stored fact")
	}
}

type failingStore struct{}

func (failingStore) Resolve(Scope, Experiment, Subject, string, func() (Result, error)) (Result, error) {
	return Result{}, errors.New("unavailable")
}
func TestFailurePortsAndIsolation(t *testing.T) {
	s := fixture(t)
	c, _ := NewClient(s.Scope, func(ArtifactReference, Subject) (bool, error) {
		t.Fatal("eligibility should not run")
		return false, nil
	}, Options{Store: failingStore{}})
	c.Refresh(s)
	r, err := c.Decide("support-ab", Subject{"user", "user-1"}, "production", "")
	if err != nil || r.Status != "state_error" || r.Assignment != nil {
		t.Fatal(r, err)
	}
	store := NewMemoryStore()
	makeClient := func(scope Scope) *Client {
		c, _ := NewClient(scope, func(a ArtifactReference, _ Subject) (bool, error) {
			if a.Locator != nil {
				*a.Locator = "mutated"
			}
			return true, nil
		}, Options{Store: store})
		return c
	}
	c = makeClient(s.Scope)
	c.Refresh(s)
	s.Experiments[0].State = "paused"
	r, _ = c.Decide("support-ab", Subject{"user", "same-user"}, "production", "same-workflow")
	if r.Status != "assigned" {
		t.Fatal("input mutated accepted snapshot")
	}
	other := fixture(t)
	other.Scope.ProjectID = "other-project"
	d := makeClient(other.Scope)
	d.Refresh(other)
	q, _ := d.Decide("support-ab", Subject{"user", "same-user"}, "production", "same-workflow")
	if q.Status != "assigned" || q.Assignment.AssignmentID == r.Assignment.AssignmentID {
		t.Fatal("cross-scope assignment reuse")
	}
}
func TestStrictJSONAndMetadata(t *testing.T) {
	s := fixture(t)
	data, _ := json.Marshal(s)
	if _, err := ParseSnapshot(append(data, []byte(` {}`)...)); err == nil {
		t.Fatal("accepted trailing JSON")
	}
	for _, timestamp := range []string{"2026-02-30T10:00:00Z", "2026-09-12T24:00:00Z", "2026-09-12T10:00:00+02:00"} {
		c, _ := NewClient(s.Scope, func(ArtifactReference, Subject) (bool, error) { return true, nil }, Options{Clock: func() string { return timestamp }})
		c.Refresh(s)
		r, _ := c.Decide("support-ab", Subject{"user", "user-1"}, "production", "")
		if r.Status != "state_error" {
			t.Fatal("accepted invalid clock", timestamp)
		}
	}
}
