package clickhouse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"thinkpixelxp/analytics"
	"thinkpixelxp/ledger"
	xp "thinkpixelxp/sdk/go/assignment"
)

func projection(t *testing.T) ledger.Projection {
	t.Helper()
	b, err := os.ReadFile("../../contracts/v1/examples/assignment.json")
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Scope      xp.Scope      `json:"scope"`
		Assignment xp.Assignment `json:"payload"`
	}
	if json.Unmarshal(b, &envelope) != nil {
		t.Fatal("fixture")
	}
	a := envelope.Assignment
	f := ledger.Fact{EventID: "event-assignment", Kind: "assignment", State: "valid", Envelope: b, ReceivedAt: "2026-09-12T11:00:00Z", AssignmentID: a.AssignmentID, ExperimentID: a.ExperimentID, ExperimentVersion: a.ExperimentVersion, VariantID: a.VariantID, Subject: &a.Subject}
	u := ledger.Unit{ExperimentID: a.ExperimentID, ExperimentVersion: a.ExperimentVersion, Subject: a.Subject, AssignmentID: a.AssignmentID, VariantID: a.VariantID, AssignedAt: a.AssignedAt, Weight: 1, ExposureIDs: []string{}, DeviationIDs: []string{}, Measurements: []ledger.Measurement{{MetricID: "exact", MetricVersion: 1, State: "observed", Number: &ledger.Rational{Numerator: "1", Denominator: "3"}, EventIDs: []string{}}}}
	return ledger.Projection{SchemaVersion: "1.0.0", Scope: envelope.Scope, Revision: 1, SourceDigest: "sha256:" + strings.Repeat("a", 64), Facts: []ledger.Fact{f}, Units: []ledger.Unit{u}, References: []ledger.Reference{}}
}
func TestMaterialization(t *testing.T) {
	p := projection(t)
	batch, err := analytics.Build(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Tables["units_v1"]) != 1 || len(batch.Tables["raw_events_v1"]) != 1 {
		t.Fatal(batch)
	}
	value := batch.Tables["units_v1"][0]["unit"].(string)
	if !strings.Contains(value, `"numerator":"1","denominator":"3"`) || strings.Contains(value, "0.333") {
		t.Fatal(value)
	}
	again, err := analytics.Build(p)
	if err != nil || again.Generation != batch.Generation {
		t.Fatal("unstable generation")
	}
	original, _ := json.Marshal(p)
	for _, mutation := range []func(*ledger.Projection){
		func(p *ledger.Projection) { p.Units[0].Weight = 2 },
		func(p *ledger.Projection) { p.Facts = append(p.Facts, p.Facts[0]) },
		func(p *ledger.Projection) { p.Units = append(p.Units, p.Units[0]) },
		func(p *ledger.Projection) { p.Scope.OrganizationID = "other" },
		func(p *ledger.Projection) { p.SchemaVersion = "2.0.0" },
	} {
		var altered ledger.Projection
		_ = json.Unmarshal(original, &altered)
		mutation(&altered)
		if _, err := analytics.Build(altered); err == nil {
			t.Fatal("invalid projection accepted")
		}
	}
}

func TestConnectionSecurity(t *testing.T) {
	scope := projection(t).Scope
	for _, endpoint := range []string{"http://example.com:8123", "http://localhost:8123", "http://user:secret@127.0.0.1", "http://127.0.0.1/?password=secret", "file:///tmp/x", "https://example.com/path"} {
		if c, err := New(Options{Endpoint: endpoint, Database: "xp", Scope: scope, AllowLoopback: true}); err == nil {
			c.Close()
			t.Fatal("unsafe endpoint")
		}
	}
	if _, err := New(Options{Endpoint: "http://127.0.0.1:8123", Database: "xp;DROP TABLE x", Scope: scope, AllowLoopback: true}); err == nil {
		t.Fatal("unsafe database")
	}
	var reached atomic.Bool
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Store(true) }))
	defer destination.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, destination.URL, 302) }))
	defer redirect.Close()
	c, err := New(Options{Endpoint: redirect.URL, Database: "xp", Scope: scope, AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err = c.latest(context.Background()); err == nil || reached.Load() {
		t.Fatal("redirect followed")
	}
	wrong := scope
	wrong.ProjectID = "other"
	if _, err = c.Read(context.Background(), wrong, "units_v1"); !errors.Is(err, analytics.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = c.Read(context.Background(), scope, "units_v1;DROP TABLE x"); !errors.Is(err, analytics.ErrInvalid) {
		t.Fatal(err)
	}
	if _, _, err = c.TraceAssignments(context.Background(), scope, "' OR 1=1"); !errors.Is(err, analytics.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestClickHouseGenerations(t *testing.T) {
	endpoint := os.Getenv("XP_TEST_CLICKHOUSE_URL")
	if endpoint == "" {
		t.Skip("run make verify-clickhouse")
	}
	if !strings.HasPrefix(endpoint, "http://127.0.0.1:") {
		t.Fatal("disposable loopback server required")
	}
	ctx := context.Background()
	p := projection(t)
	c, err := New(Options{Endpoint: endpoint, Database: "xp_analytics_test", Scope: p.Scope, AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err = c.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = c.Migrate(ctx); err != nil {
		t.Fatal("migration retry", err)
	}
	if err = c.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err = c.Publish(ctx, p); err != nil {
		t.Fatal("publish retry", err)
	}
	r, err := c.Read(ctx, p.Scope, "units_v1")
	if err != nil || len(r.Rows) != 1 || r.SchemaVersion != "1.0.0" || !r.Provisional || r.Table != "units_v1" {
		t.Fatal(r, err)
	}
	// A failing write after prior tables have succeeded must not publish a mixed
	// generation. Retry uses the same keys regardless of insert dedup windows.
	target, _ := url.Parse(endpoint)
	proxy := httputil.NewSingleHostReverseProxy(target)
	var fail atomic.Bool
	var loseACK atomic.Bool
	fail.Store(true)
	boundary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Query().Get("query"), "INSERT INTO units_v1") && fail.Load() {
			w.WriteHeader(503)
			return
		}
		if strings.HasPrefix(r.URL.Query().Get("query"), "INSERT INTO generations_v1") && loseACK.Swap(false) {
			// Commit upstream successfully, then lose the reply at the boundary.
			proxy.ServeHTTP(httptest.NewRecorder(), r)
			w.WriteHeader(503)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer boundary.Close()
	retry, err := New(Options{Endpoint: boundary.URL, Database: "xp_analytics_test", Scope: p.Scope, AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	defer retry.Close()
	p.Revision = 2
	p.Units[0].Measurements[0].Number = &ledger.Rational{Numerator: "900719925474099312345", Denominator: "7"}
	if err = retry.Publish(ctx, p); err == nil {
		t.Fatal("injected partial write succeeded")
	}
	r, err = c.Read(ctx, p.Scope, "units_v1")
	if err != nil || r.Revision != 1 || len(r.Rows) != 1 {
		t.Fatal("partial generation visible", r, err)
	}
	fail.Store(false)
	if err = retry.Publish(ctx, p); err != nil {
		t.Fatal("recovery", err)
	}
	// Test logical dedup explicitly with merges stopped on this disposable table.
	if _, err = c.execute(ctx, "SYSTEM STOP MERGES units_v1", nil, nil); err != nil {
		t.Fatal(err)
	}
	batch, _ := analytics.Build(p)
	if err = c.insert(ctx, "units_v1", batch.Tables["units_v1"]); err != nil {
		t.Fatal(err)
	}
	r, err = c.Read(ctx, p.Scope, "units_v1")
	if err != nil || len(r.Rows) != 1 || r.Revision != 2 || !bytes.Contains(r.Rows[0], []byte("900719925474099312345")) {
		t.Fatal(r, err)
	}
	if _, err = c.execute(ctx, "SYSTEM START MERGES units_v1", nil, nil); err != nil {
		t.Fatal(err)
	}
	// Reopening a client does not lose committed retry identity.
	reopened, _ := New(c.options)
	defer reopened.Close()
	if err = reopened.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	stale := p
	stale.Revision = 1
	if err = c.Publish(ctx, stale); !errors.Is(err, ErrConflict) {
		t.Fatal("stale writer", err)
	}
	conflict := p
	conflict.SourceDigest = "sha256:" + strings.Repeat("b", 64)
	if err = c.Publish(ctx, conflict); !errors.Is(err, ErrConflict) {
		t.Fatal("revision reused", err)
	}
	// A new generation retracts invalidated units; old rows must not leak back in.
	p.Revision = 3
	p.Units = []ledger.Unit{}
	p.Facts[0].State = "rejected"
	p.Facts[0].Reason = "unit_assignment_conflict"
	loseACK.Store(true)
	if err = retry.Publish(ctx, p); err == nil {
		t.Fatal("lost ACK not injected")
	}
	if err = c.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	r, err = c.Read(ctx, p.Scope, "units_v1")
	if err != nil || r.Revision != 3 || len(r.Rows) != 0 {
		t.Fatal("stale unit survived", r, err)
	}
	r, err = c.Read(ctx, p.Scope, "health_v1")
	if err != nil || len(r.Rows) != 1 || !bytes.Contains(r.Rows[0], []byte("facts.rejected")) {
		t.Fatal(r, err)
	}
	other := p.Scope
	other.OrganizationID = "isolated"
	o := c.options
	o.Scope = other
	isolated, _ := New(o)
	defer isolated.Close()
	r, err = isolated.Read(ctx, other, "raw_events_v1")
	if err != nil || len(r.Rows) != 0 || r.Revision != 0 {
		t.Fatal("cross scope leak", r, err)
	}
}
