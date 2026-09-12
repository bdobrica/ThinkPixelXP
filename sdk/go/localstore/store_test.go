package localstore_test

import (
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/localstore"
)

func TestDurableAtomicAssignmentAndPins(t *testing.T) {
	b, err := os.ReadFile("../../../contracts/assignment/v1/snapshot.example.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := xp.ParseSnapshot(b)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "assignment.db")
	store, err := localstore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	makeClient := func() *xp.Client {
		c, e := xp.NewClient(s.Scope, func(xp.ArtifactReference, xp.Subject) (bool, error) { return true, nil }, xp.Options{Store: store})
		if e != nil {
			t.Fatal(e)
		}
		if !c.Refresh(s) {
			t.Fatal("refresh")
		}
		return c
	}
	client := makeClient()
	var wg sync.WaitGroup
	results := make(chan xp.Result, 50)
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, _ := client.Decide("support-ab", xp.Subject{Unit: "user", SubjectID: "same-user"}, "production", "workflow-1")
			results <- r
		}()
	}
	wg.Wait()
	close(results)
	var original xp.Result
	for r := range results {
		if r.Status != "assigned" {
			t.Fatal(r)
		}
		if original.Assignment == nil {
			original = r
		}
		if !reflect.DeepEqual(original, r) {
			t.Fatal("concurrent duplicate fact")
		}
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = localstore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	s.Revision = 2
	s.SnapshotID = "snapshot-2"
	s.Experiments[0].ExperimentVersion = 2
	client = makeClient()
	r, _ := client.Decide("support-ab", xp.Subject{Unit: "user", SubjectID: "same-user"}, "production", "workflow-1")
	if !reflect.DeepEqual(original, r) {
		t.Fatal("lost durable workflow pin")
	}
	r, _ = client.Decide("support-ab", xp.Subject{Unit: "user", SubjectID: "other-user"}, "production", "workflow-1")
	if r.Status != "state_error" {
		t.Fatal("overwrote pin")
	}
	r, _ = client.Decide("support-ab", xp.Subject{Unit: "user", SubjectID: "same-user"}, "production", "workflow-2")
	if r.Assignment.ExperimentVersion != 2 {
		t.Fatal("new work uses old iteration")
	}
	if err = store.Save("test", []byte("one")); err != nil {
		t.Fatal(err)
	}
	value, err := store.Load("test")
	if err != nil {
		t.Fatal(err)
	}
	value[0] = 'X'
	again, _ := store.Load("test")
	if string(again) != "one" {
		t.Fatal("cache read aliases database memory")
	}
}
