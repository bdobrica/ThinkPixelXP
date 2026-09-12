package config_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	cp "thinkpixelxp/controlplane"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/config"
	"time"
)

type cache struct {
	mu    sync.Mutex
	data  map[string][]byte
	saves int
	fail  bool
}

func (c *cache) Load(k string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.data[k]...), nil
}
func (c *cache) Save(k string, b []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail {
		return errors.New("fixture cache failure")
	}
	c.saves++
	c.data[k] = append([]byte(nil), b...)
	return nil
}
func TestPollingFailureAndBootstrap(t *testing.T) {
	body, err := os.ReadFile("../../../contracts/assignment/v1/snapshot.example.json")
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := xp.ParseSnapshot(body)
	if err != nil {
		t.Fatal(err)
	}
	var key [32]byte
	_, _ = rand.Read(key[:])
	token := hex.EncodeToString(key[:])
	var mode atomic.Int32
	var conditional atomic.Int32
	var redirected atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected.Add(1) }))
	defer destination.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		value := append([]byte(nil), body...)
		switch mode.Load() {
		case 1:
			w.WriteHeader(403)
			return
		case 2:
			value = bytes.Replace(value, []byte(`"1.0.0"`), []byte(`"9.0.0"`), 1)
		case 3:
			w.Header().Set("ETag", `"wrong"`)
			w.Header().Set("Content-Type", "application/json")
			w.Write(value)
			return
		case 4:
			http.Redirect(w, r, destination.URL, http.StatusFound)
			return
		case 5:
			var s xp.Snapshot
			_ = json.Unmarshal(value, &s)
			s.Revision = 2
			s.SnapshotID = "snapshot-2"
			s.Experiments[0].State = "paused"
			value, _ = json.Marshal(s)
		}
		w.Header().Set("Content-Type", "application/json")
		tag := cp.ETag(value)
		w.Header().Set("ETag", tag)
		if r.Header.Get("If-None-Match") == tag {
			conditional.Add(1)
			w.WriteHeader(304)
			return
		}
		w.Write(value)
	}))
	defer server.Close()
	store := &cache{data: map[string][]byte{}}
	makePair := func() (*xp.Client, *config.Poller) {
		client, e := xp.NewClient(snapshot.Scope, func(xp.ArtifactReference, xp.Subject) (bool, error) { return true, nil }, xp.Options{})
		if e != nil {
			t.Fatal(e)
		}
		p, e := config.New(client, config.Options{Endpoint: server.URL, HTTPClient: server.Client(), Token: func(context.Context) (string, error) { return token, nil }, Cache: store, CacheKey: key[:]})
		if e != nil {
			t.Fatal(e)
		}
		return client, p
	}
	client, p := makePair()
	if p.Bootstrap() == nil {
		t.Fatal("accepted absent cache")
	}
	ctx := context.Background()
	if err = p.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if err = p.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if conditional.Load() != 1 || store.saves != 1 {
		t.Fatal("conditional poll rewrote cache")
	}
	for _, failure := range []int32{1, 2, 3, 4} {
		mode.Store(failure)
		if err = p.Poll(ctx); err == nil {
			t.Fatal("accepted bad refresh", failure)
		}
		if bytes.Contains([]byte(err.Error()), []byte(token)) {
			t.Fatal("credential leaked")
		}
	}
	if redirected.Load() != 0 || store.saves != 1 {
		t.Fatal("redirect followed or bad response persisted")
	}
	r, _ := client.Decide("support-ab", xp.Subject{Unit: "user", SubjectID: "user-1"}, "production", "")
	if r.Status != "assigned" {
		t.Fatal("lost last-known-good snapshot")
	}
	mode.Store(5)
	store.fail = true
	if p.Poll(ctx) == nil {
		t.Fatal("ignored persistence failure")
	}
	store.fail = false
	if p.Poll(ctx) != nil || store.saves != 2 {
		t.Fatal("failed persistence was not retried")
	}
	server.Close()
	if p.Poll(ctx) == nil {
		t.Fatal("expected outage")
	}
	cold, bootstrap := makePair()
	if bootstrap.Bootstrap() != nil {
		t.Fatal("offline bootstrap failed")
	}
	r, _ = cold.Decide("support-ab", xp.Subject{Unit: "user", SubjectID: "user-2"}, "production", "")
	if r.Status != "paused" {
		t.Fatal("bootstrap used wrong revision")
	}
	for k, b := range store.data {
		var v map[string]any
		_ = json.Unmarshal(b, &v)
		v["mac"] = "tampered"
		store.data[k], _ = json.Marshal(v)
		if bytes.Contains(b, []byte(token)) {
			t.Fatal("credential in cache")
		}
	}
	_, tampered := makePair()
	if tampered.Bootstrap() == nil {
		t.Fatal("tampered cache accepted")
	}
	stop, cancel := context.WithCancel(ctx)
	cancel()
	if !errors.Is(p.Run(stop, time.Millisecond, nil), context.Canceled) {
		t.Fatal("polling cancellation failed")
	}
}
func TestRejectUnsafeEndpoint(t *testing.T) {
	client, _ := xp.NewClient(xp.Scope{OrganizationID: "org", ProjectID: "project", EnvironmentID: "env"}, func(xp.ArtifactReference, xp.Subject) (bool, error) { return true, nil }, xp.Options{})
	for _, endpoint := range []string{"http://example.com/snapshot", "https://user:password@example.com/snapshot", "https://example.com/snapshot?token=placeholder"} {
		if _, err := config.New(client, config.Options{Endpoint: endpoint, Token: func(context.Context) (string, error) { return "", nil }, Cache: &cache{data: map[string][]byte{}}, CacheKey: make([]byte, 32)}); err == nil {
			t.Fatal("unsafe endpoint accepted")
		}
	}
}
