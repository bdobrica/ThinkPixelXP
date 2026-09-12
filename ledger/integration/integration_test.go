package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"thinkpixelxp/analytics/clickhouse"
	"thinkpixelxp/backbone"
	"thinkpixelxp/backbone/natsjs"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/controlplane/postgres"
	"thinkpixelxp/ledger"
	"thinkpixelxp/ledger/controladapter"
	xp "thinkpixelxp/sdk/go/assignment"
	"time"
)

func TestPublishedRegistryJetStreamLedger(t *testing.T) {
	dsn, url := os.Getenv("XP_TEST_DATABASE_URL"), os.Getenv("XP_TEST_NATS_URL")
	if dsn == "" || url == "" {
		t.Skip("run make verify-ledger for isolated PostgreSQL and NATS")
	}
	if !strings.Contains(dsn, "/xp_control_test?") || !strings.HasPrefix(url, "nats://127.0.0.1:") {
		t.Fatal("dedicated loopback test services required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	repo, err := postgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.DB.Close()
	if err = repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	scope := xp.Scope{OrganizationID: "ledger-integration", ProjectID: "project", EnvironmentID: "test"}
	root := t.TempDir()
	dir := filepath.Join(root, scope.OrganizationID, scope.ProjectID, scope.EnvironmentID)
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	artifact := []byte(`{"type":"boolean"}`)
	sum := sha256.Sum256(artifact)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if err = os.WriteFile(filepath.Join(dir, hex.EncodeToString(sum[:])), artifact, 0600); err != nil {
		t.Fatal(err)
	}
	service := &cp.Service{Repository: repo, Artifacts: cp.DirectoryArtifacts{Root: root}}
	if err = service.CreateScope(ctx, scope, "test-operator"); err != nil {
		t.Fatal(err)
	}
	fixture := func(name string) map[string]any {
		t.Helper()
		b, err := os.ReadFile("../../contracts/v1/examples/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var d map[string]any
		if json.Unmarshal(b, &d) != nil {
			t.Fatal("bad fixture")
		}
		d["scope"] = scope
		var replace func(any)
		replace = func(v any) {
			switch x := v.(type) {
			case map[string]any:
				if _, ok := x["digest"]; ok {
					x["digest"] = digest
				}
				for _, child := range x {
					replace(child)
				}
			case []any:
				for _, child := range x {
					replace(child)
				}
			}
		}
		replace(d)
		return d
	}
	wire := func(v any) []byte {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, p := range []struct {
		kind    cp.Kind
		fixture string
	}{{cp.Experiments, "experiment"}, {cp.Pipelines, "pipeline"}, {cp.Pipelines, "pipeline-candidate"}, {cp.Metrics, "metric"}, {cp.Evaluators, "evaluator"}, {cp.Iterations, "iteration"}} {
		if err = service.Publish(ctx, scope, p.kind, wire(fixture(p.fixture)), "test-operator"); err != nil {
			t.Fatal(p.kind, err)
		}
	}
	if err = service.SetOperational(ctx, scope, "support-ab", []byte(`{"schema_version":"1.0.0","experiment_version":1,"state":"running","traffic_basis_points":10000}`), "test-operator"); err != nil {
		t.Fatal(err)
	}
	body, err := service.Snapshot(ctx, scope, "")
	if err != nil {
		t.Fatal(err)
	}
	var snapshot xp.Snapshot
	if err = json.Unmarshal(body, &snapshot); err != nil {
		t.Fatal(err)
	}
	nc, err := nats.Connect(url, nats.NoReconnect(), nats.Timeout(5*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	if err = natsjs.Provision(ctx, js, scope, 1, 1<<20); err != nil {
		t.Fatal(err)
	}
	consumer, err := natsjs.CreateConsumer(ctx, js, scope, "ledger_test")
	if err != nil {
		t.Fatal(err)
	}
	inbox, err := backbone.Open(filepath.Join(t.TempDir(), "raw.db"), scope, "inbox", backbone.InboxLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer inbox.Close()
	path := filepath.Join(t.TempDir(), "projection.db")
	store, err := ledger.Open(path, scope, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { store.Close() }()
	engine := ledger.Engine{Source: inbox, Repository: store, Registry: controladapter.Registry{Service: service}, Artifacts: controladapter.ArtifactReader{Resolver: service.Artifacts}}
	var analytical *clickhouse.Client
	if endpoint := os.Getenv("XP_TEST_CLICKHOUSE_URL"); endpoint != "" {
		analytical, err = clickhouse.New(clickhouse.Options{Endpoint: endpoint, Database: "xp_analytics_test", Scope: scope, AllowLoopback: true})
		if err != nil {
			t.Fatal(err)
		}
		defer analytical.Close()
		if err = analytical.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	publisher := natsjs.Publisher{JS: js, Scope: scope}
	next := func() jetstream.Msg {
		t.Helper()
		msg, err := consumer.Next(jetstream.FetchMaxWait(2 * time.Second))
		if err != nil {
			t.Fatal(err)
		}
		return msg
	}
	publish := func(d map[string]any) {
		t.Helper()
		e, err := backbone.Parse(wire(d))
		if err != nil {
			t.Fatal(err)
		}
		if err = publisher.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
		if err = natsjs.Process(ctx, next(), inbox); err != nil {
			t.Fatal(err)
		}
	}
	project := func() ledger.Projection {
		t.Helper()
		if err := engine.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		p, err := store.Load()
		if err != nil {
			t.Fatal(err)
		}
		if analytical != nil {
			if err := analytical.Publish(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	publish(fixture("outcome"))
	pending := project()
	if len(pending.Units) != 0 || pending.Facts[0].State != "pending" {
		t.Fatal("out of order fact not pending")
	}
	assignment := fixture("assignment")
	assignment["payload"].(map[string]any)["config_snapshot_id"] = snapshot.SnapshotID
	publish(assignment)
	for i := 0; i < 10; i++ {
		d := fixture("exposure")
		d["event_id"] = fmt.Sprintf("exposure-%d", i)
		d["trace"] = map[string]any{"trace_id": "11111111111111111111111111111111", "span_id": fmt.Sprintf("%016x", i+1)}
		publish(d)
	}
	p := project()
	if len(p.Units) != 1 || p.Units[0].Weight != 1 || p.Units[0].VariantID != "A" || len(p.Units[0].DeviationIDs) != 10 || p.Units[0].Measurements[0].Boolean == nil || !*p.Units[0].Measurements[0].Boolean {
		t.Fatal(p.Units)
	}
	if analytical != nil {
		g, assignments, err := analytical.TraceAssignments(ctx, scope, "11111111111111111111111111111111")
		if err != nil || g.Revision != p.Revision || len(assignments) != 1 || assignments[0].VariantID != "A" {
			t.Fatal(g, assignments, err)
		}
		for table, want := range map[string]int{"units_v1": 1, "traces_v1": 10, "raw_events_v1": 12, "facts_v1": 12} {
			r, err := analytical.Read(ctx, scope, table)
			if err != nil || r.Revision != p.Revision || len(r.Rows) != want {
				t.Fatal(table, r, err)
			}
		}
	}
	// Bypass the broker's short dedup window, then lose ACK after durable raw commit.
	e, _ := backbone.Parse(wire(assignment))
	if _, err = js.Publish(ctx, e.Subject(), e.Bytes()); err != nil {
		t.Fatal(err)
	}
	msg := next()
	if err = inbox.Accept(ctx, msg.Subject(), msg.Data()); err != nil {
		t.Fatal(err)
	}
	if err = msg.Nak(); err != nil {
		t.Fatal(err)
	}
	msg = next()
	meta, err := msg.Metadata()
	if err != nil || meta.NumDelivered < 2 {
		t.Fatal("not a redelivery", err)
	}
	if err = natsjs.Process(ctx, msg, inbox); err != nil {
		t.Fatal(err)
	}
	if duplicate := project(); duplicate.Revision != p.Revision {
		t.Fatal("broker redelivery changed the projection")
	}
	store.Close()
	store, err = ledger.Open(path, scope, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	engine.Repository = store
	loaded, err := store.Load()
	if err != nil || loaded.Revision != p.Revision || !bytes.Equal(wire(loaded.Units), wire(p.Units)) {
		t.Fatal("projection restart lost state", err)
	}
	bad := fixture("outcome")
	bad["event_id"] = "wrong-metric-type"
	bad["payload"].(map[string]any)["value"] = 42
	publish(bad)
	p = project()
	found := false
	for _, f := range p.Facts {
		if f.EventID == "wrong-metric-type" {
			found = f.State == "rejected" && f.Reason == "metric_value_mismatch"
		}
	}
	if !found || len(p.Units) != 1 || p.Units[0].Measurements[0].State != "invalid" {
		t.Fatal("resolved metric type not enforced")
	}
	if analytical != nil {
		r, err := analytical.Read(ctx, scope, "health_v1")
		if err != nil {
			t.Fatal(err)
		}
		invalid := false
		for _, row := range r.Rows {
			var v map[string]any
			_ = json.Unmarshal(row, &v)
			if v["metric"] == "measurements.task-resolved@1.invalid" || v["metric"] == "facts.rejected" {
				invalid = true
			}
		}
		if !invalid {
			t.Fatal("rejected evidence absent from health")
		}
	}
	if _, ok, err := inbox.Get("wrong-metric-type"); err != nil || !ok {
		t.Fatal("raw invalid evidence was deleted")
	}
	repo.DB.Close()
	if offline := project(); offline.Revision != p.Revision {
		t.Fatal("immutable retained reference replay drift")
	}
}
