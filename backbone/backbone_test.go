package backbone

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	xp "thinkpixelxp/sdk/go/assignment"
)

var testScope = xp.Scope{OrganizationID: "org-demo", ProjectID: "project-demo", EnvironmentID: "test"}

func fixture(t *testing.T, kind string) []byte {
	t.Helper()
	b, e := os.ReadFile("../contracts/v1/examples/" + kind + ".json")
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func edit(t *testing.T, b []byte, f func(map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if e := d.Decode(&doc); e != nil {
		t.Fatal(e)
	}
	f(doc)
	b, e := json.Marshal(doc)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func openStore(t *testing.T, role string, limits Limits) *Store {
	t.Helper()
	s, e := Open(filepath.Join(t.TempDir(), "events.db"), testScope, role, limits)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestEnvelopeAndRouting(t *testing.T) {
	for _, kind := range kinds {
		if _, e := Parse(fixture(t, kind)); e != nil {
			t.Fatalf("%s: %v", kind, e)
		}
	}
	base := fixture(t, "assignment")
	for name, f := range map[string]func(map[string]any){
		"missing ID":      func(d map[string]any) { delete(d, "event_id") },
		"future version":  func(d map[string]any) { d["schema_version"] = "1.1.0" },
		"unknown kind":    func(d map[string]any) { d["event_type"] = "new" },
		"extra field":     func(d map[string]any) { d["authority"] = true },
		"bad time":        func(d map[string]any) { d["occurred_at"] = "yesterday" },
		"assignment time": func(d map[string]any) { d["occurred_at"] = "2026-09-12T11:00:00Z" },
		"workflow": func(d map[string]any) {
			d["payload"].(map[string]any)["subject"].(map[string]any)["unit"] = "workflow_instance"
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, e := Parse(edit(t, base, f)); !errors.Is(e, ErrInvalid) {
				t.Fatalf("got %v", e)
			}
		})
	}
	if _, e := Parse(append([]byte(`{"event_id":"other",`), base[1:]...)); !errors.Is(e, ErrInvalid) {
		t.Fatal("duplicate member accepted")
	}
	if _, e := Parse(bytes.Repeat([]byte(" "), MaxEventBytes+1)); !errors.Is(e, ErrInvalid) {
		t.Fatal("oversize accepted")
	}
	a, b := testScope, testScope
	a.OrganizationID = "a.b"
	a.ProjectID = "c"
	b.OrganizationID = "a"
	b.ProjectID = "b.c"
	if Prefix(a) == Prefix(b) || StreamName(a) == StreamName(b) || strings.Count(Prefix(a), ".") != 4 {
		t.Fatal("ambiguous scope framing")
	}
	precise := edit(t, base, func(d map[string]any) {
		d["occurred_at"] = "2026-09-12T10:00:00.1234567891Z"
		d["payload"].(map[string]any)["assigned_at"] = "2026-09-12T10:00:00.1234567892Z"
	})
	if _, e := Parse(precise); !errors.Is(e, ErrInvalid) {
		t.Fatal("fractional time truncated", e)
	}
	equivalent := edit(t, base, func(d map[string]any) { d["occurred_at"] = "2026-09-12T10:00:00.000Z" })
	if _, e := Parse(equivalent); e != nil {
		t.Fatal("equivalent timestamp", e)
	}
	for _, number := range []string{"1e99999999999999", "1e-99999999999999", strings.Repeat("1", 4097)} {
		oversized := edit(t, fixture(t, "outcome"), func(d map[string]any) { d["payload"].(map[string]any)["value"] = json.Number(number) })
		if _, e := Parse(oversized); !errors.Is(e, ErrInvalid) {
			t.Fatal("unbounded numeric expansion", e)
		}
	}
}

func TestImmutableIdentityAndRawRetention(t *testing.T) {
	s := openStore(t, "inbox", InboxLimits())
	ctx := context.Background()
	b := fixture(t, "assignment")
	e, _ := Parse(b)
	if err := s.Accept(ctx, e.Subject(), b); err != nil {
		t.Fatal(err)
	}
	original, _, _ := s.Get(e.ID())
	if !bytes.Equal(original.Body, b) {
		t.Fatal("wire bytes changed")
	}
	compact := edit(t, b, func(map[string]any) {})
	if err := s.Accept(ctx, e.Subject(), compact); err != nil {
		t.Fatal(err)
	}
	again, _, _ := s.Get(e.ID())
	if !again.ReceivedAt.Equal(original.ReceivedAt) || !bytes.Equal(again.Body, b) {
		t.Fatal("duplicate changed original")
	}
	conflict := edit(t, b, func(d map[string]any) { d["payload"].(map[string]any)["variant_id"] = "B" })
	if err := s.Accept(ctx, e.Subject(), conflict); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	conflict = edit(t, conflict, func(d map[string]any) { d["event_id"] = "second-assignment" })
	if err := s.Accept(ctx, e.Subject(), conflict); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	stats, _ := s.Stats()
	if stats.Records != 1 || stats.Identities != 1 {
		t.Fatal(stats)
	}
	if err := s.Accept(ctx, Prefix(testScope)+".outcome", b); !errors.Is(err, ErrScope) {
		t.Fatal(err)
	}
	foreign := edit(t, b, func(d map[string]any) { d["scope"].(map[string]any)["environment_id"] = "other" })
	if err := s.Accept(ctx, e.Subject(), foreign); !errors.Is(err, ErrScope) {
		t.Fatal(err)
	}
	// Numeric equivalence must not round large numbers or depend on JSON spelling.
	feedback := fixture(t, "feedback")
	feedback = edit(t, feedback, func(d map[string]any) {
		p := d["payload"].(map[string]any)
		p["kind"] = "numeric"
		p["value"] = json.Number("9007199254740993.5")
	})
	f, _ := Parse(feedback)
	if err := s.Accept(ctx, f.Subject(), feedback); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"9007199254740993.50", "90071992547409935e-1"} {
		equal := edit(t, feedback, func(d map[string]any) { d["payload"].(map[string]any)["value"] = json.Number(n) })
		if err := s.Accept(ctx, f.Subject(), equal); err != nil {
			t.Fatal(err)
		}
	}
	changed := edit(t, feedback, func(d map[string]any) { d["payload"].(map[string]any)["value"] = json.Number("9007199254740992.5") })
	if err := s.Accept(ctx, f.Subject(), changed); !errors.Is(err, ErrConflict) {
		t.Fatal("rounded number", err)
	}
}

type fakePublisher struct {
	fail     bool
	messages []Event
}

func (p *fakePublisher) Publish(ctx context.Context, e Event) error {
	p.messages = append(p.messages, e)
	if p.fail {
		return ErrUnavailable
	}
	return nil
}

func TestSpoolOutageRestartAndCapacity(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "spool.db")
	limits := Limits{MaxEventBytes, 1, 2}
	s, err := Open(path, testScope, "outbox", limits)
	if err != nil {
		t.Fatal(err)
	}
	b := fixture(t, "assignment")
	if err = s.Enqueue(ctx, b); err != nil {
		t.Fatal(err)
	}
	p := &fakePublisher{fail: true}
	if err = s.Flush(ctx, p, 1); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if err = s.Enqueue(ctx, fixture(t, "outcome")); !errors.Is(err, ErrFull) {
		t.Fatal(err)
	}
	if err = s.Enqueue(ctx, b); err != nil {
		t.Fatal("duplicate at capacity", err)
	}
	s.Close()
	s, err = Open(path, testScope, "outbox", limits)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p.fail = false
	if err = s.Flush(ctx, p, 1); err != nil {
		t.Fatal(err)
	}
	if len(p.messages) != 2 || p.messages[0].MessageID() != p.messages[1].MessageID() || !bytes.Equal(p.messages[1].Bytes(), b) {
		t.Fatal("retry changed event")
	}
	if err = s.Enqueue(ctx, b); err != nil {
		t.Fatal(err)
	}
	stats, _ := s.Stats()
	if stats.Records != 0 || stats.Identities != 1 {
		t.Fatal(stats)
	}
	conflict := edit(t, b, func(d map[string]any) { d["producer_id"] = "different" })
	if err = s.Enqueue(ctx, conflict); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err = s.Enqueue(ctx, fixture(t, "outcome")); err != nil {
		t.Fatal(err)
	}
	if err = s.Flush(ctx, p, 1); err != nil {
		t.Fatal(err)
	}
	if err = s.Enqueue(ctx, fixture(t, "feedback")); !errors.Is(err, ErrFull) {
		t.Fatal("identity receipt bound", err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("unsafe file permissions")
	}
}

func TestConcurrentCommitAndBinding(t *testing.T) {
	s := openStore(t, "outbox", SpoolLimits())
	b := fixture(t, "assignment")
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Enqueue(context.Background(), b); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	stats, _ := s.Stats()
	if stats.Records != 1 || stats.Identities != 1 {
		t.Fatal(stats)
	}
	path := filepath.Join(t.TempDir(), "bound.db")
	bound, err := Open(path, testScope, "outbox", SpoolLimits())
	if err != nil {
		t.Fatal(err)
	}
	bound.Close()
	if wrong, err := Open(path, testScope, "inbox", InboxLimits()); err == nil {
		wrong.Close()
		t.Fatal("role rebound")
	}
	foreign := testScope
	foreign.EnvironmentID = "other"
	if wrong, err := Open(path, foreign, "outbox", SpoolLimits()); err == nil {
		wrong.Close()
		t.Fatal("scope rebound")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = s.Enqueue(ctx, b); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestQuarantineBoundAndPublisherCancellation(t *testing.T) {
	s := openStore(t, "inbox", Limits{MaxEventBytes, 1, 1})
	ctx := context.Background()
	if err := s.Quarantine(ctx, "subject", []byte("invalid"), "invalid"); err != nil {
		t.Fatal(err)
	}
	if err := s.Quarantine(ctx, "subject", []byte("invalid"), "invalid"); err != nil {
		t.Fatal(err)
	}
	if err := s.Quarantine(ctx, "subject", []byte("different"), "invalid"); !errors.Is(err, ErrFull) {
		t.Fatal(err)
	}
	stats, _ := s.Stats()
	if stats.Quarantined != 1 {
		t.Fatal(stats)
	}
	out := openStore(t, "outbox", SpoolLimits())
	if err := out.Enqueue(ctx, fixture(t, "assignment")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(ctx)
	calls := 0
	err := RunPublisher(ctx, out, &fakePublisher{fail: true}, func(error) { calls++; cancel() })
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal(err, calls)
	}
	stats, _ = out.Stats()
	if stats.Records != 1 {
		t.Fatal("cancel dropped evidence")
	}
}

type authFunc func(*http.Request, xp.Scope, bool) (string, error)

func (a authFunc) Authorize(r *http.Request, s xp.Scope, w bool) (string, error) { return a(r, s, w) }
func TestHTTPIngestion(t *testing.T) {
	s := openStore(t, "outbox", Limits{MaxEventBytes, 1, 2})
	h := Handler{Scope: testScope, Outbox: s, Auth: authFunc(func(r *http.Request, scope xp.Scope, write bool) (string, error) {
		if r.Header.Get("Authorization") != "Bearer synthetic-test" || scope != testScope || !write {
			return "", ErrScope
		}
		return "fixture-producer", nil
	})}
	base := fixture(t, "assignment")
	for _, tc := range []struct {
		name, token, media string
		body               []byte
		status             int
	}{
		{"unauthorized", "", "application/json", base, 403},
		{"media", "synthetic-test", "text/plain", base, 415},
		{"invalid", "synthetic-test", "application/json", []byte("{}"), 400},
		{"oversize", "synthetic-test", "application/json", bytes.Repeat([]byte(" "), MaxEventBytes+1), 413},
		{"producer", "synthetic-test", "application/json", edit(t, base, func(d map[string]any) { d["producer_id"] = "other" }), 403},
		{"scope", "synthetic-test", "application/json", edit(t, base, func(d map[string]any) { d["scope"].(map[string]any)["environment_id"] = "other" }), 403},
		{"accepted", "synthetic-test", "application/json", base, 202},
		{"duplicate", "synthetic-test", "application/json", base, 202},
		{"conflict", "synthetic-test", "application/json", edit(t, base, func(d map[string]any) { d["payload"].(map[string]any)["variant_id"] = "B" }), 409},
		{"full", "synthetic-test", "application/json", fixture(t, "outcome"), 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/v1/events", bytes.NewReader(tc.body))
			r.Header.Set("Content-Type", tc.media)
			r.Header.Set("Authorization", "Bearer "+tc.token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatal(w.Code, w.Body.String())
			}
			if w.Body.Len() != 0 {
				t.Fatal("payload leaked")
			}
		})
	}
}
