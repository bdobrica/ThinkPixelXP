package postgres_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/controlplane/postgres"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/config"
	"thinkpixelxp/sdk/go/localstore"
	"thinkpixelxp/sdk/go/telemetry"
	"time"
)

type failAuditRepo struct{ cp.Repository }
type failAuditTx struct{ cp.Tx }

func (failAuditTx) AppendAudit(cp.Audit) error { return errors.New("injected audit failure") }
func (r failAuditRepo) WithScope(ctx context.Context, s xp.Scope, w bool, f func(cp.Tx) error) error {
	return r.Repository.WithScope(ctx, s, w, func(tx cp.Tx) error { return f(failAuditTx{tx}) })
}
func TestPostgresControlPlane(t *testing.T) {
	dsn := os.Getenv("XP_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("run make verify-postgres for an isolated PostgreSQL instance")
	}
	// The documented test command always creates this dedicated disposable database.
	if !strings.Contains(dsn, "/xp_control_test?") {
		t.Fatal("integration tests require the dedicated xp_control_test database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	repo, err := postgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.DB.Close()
	if err = repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(ctx); err != nil {
		t.Fatal("migration not idempotent", err)
	}
	scope := xp.Scope{OrganizationID: "org-demo", ProjectID: "project-demo", EnvironmentID: "test"}
	root := t.TempDir()
	dir := filepath.Join(root, scope.OrganizationID, scope.ProjectID, scope.EnvironmentID)
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	content := []byte("synthetic immutable fixture\n")
	sum := sha256.Sum256(content)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if err = os.WriteFile(filepath.Join(dir, hex.EncodeToString(sum[:])), content, 0600); err != nil {
		t.Fatal(err)
	}
	service := &cp.Service{Repository: repo, Artifacts: cp.DirectoryArtifacts{Root: root}}
	var secret [32]byte
	_, _ = rand.Read(secret[:])
	token := hex.EncodeToString(secret[:])
	tokens := cp.Tokens{sha256.Sum256([]byte(token)): {ActorID: "test-operator", Scope: scope, Write: true}}
	server := httptest.NewTLSServer(cp.Handler{Service: service, Auth: tokens})
	defer server.Close()
	base := server.URL + "/v1/organizations/org-demo/projects/project-demo/environments/test"
	request := func(method, path string, body []byte, want int, authorized bool) []byte {
		t.Helper()
		req, e := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		if authorized {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", "application/json")
		r, e := server.Client().Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		out, _ := io.ReadAll(r.Body)
		if r.StatusCode != want {
			t.Fatalf("%s %s: got %d want %d (%s)", method, path, r.StatusCode, want, out)
		}
		return out
	}
	request("PUT", "", nil, 401, false)
	request("PUT", "", nil, 204, true)
	request("PUT", "", nil, 204, true)
	initial := request("GET", "/snapshot", nil, 200, true)
	var first xp.Snapshot
	if json.Unmarshal(initial, &first) != nil || first.Revision != 1 || len(first.Experiments) != 0 {
		t.Fatal("initial snapshot")
	}
	fixture := func(name string) map[string]any {
		t.Helper()
		b, e := os.ReadFile("../../contracts/v1/examples/" + name + ".json")
		if e != nil {
			t.Fatal(e)
		}
		var d map[string]any
		if json.Unmarshal(b, &d) != nil {
			t.Fatal("fixture")
		}
		var replace func(any)
		replace = func(v any) {
			switch x := v.(type) {
			case map[string]any:
				if _, ok := x["digest"]; ok {
					x["digest"] = digest
					delete(x, "locator")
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
	encode := func(d any) []byte {
		b, e := json.Marshal(d)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	for _, pair := range [][2]string{{"pipeline", "pipelines"}, {"pipeline-candidate", "pipelines"}, {"evaluator", "evaluators"}, {"model-evaluator", "evaluators"}, {"metric", "metrics"}, {"experiment", "experiments"}, {"iteration", "iterations"}} {
		request("POST", "/"+pair[1], encode(fixture(pair[0])), 204, true)
	}
	paused := request("GET", "/snapshot", nil, 200, true)
	var snap xp.Snapshot
	_ = json.Unmarshal(paused, &snap)
	if snap.Revision != 2 || snap.Experiments[0].State != "paused" || snap.Experiments[0].TrafficBasisPoints != 0 {
		t.Fatal("publication must start paused")
	}
	request("POST", "/iterations", encode(fixture("iteration")), 204, true)
	if !bytes.Equal(paused, request("GET", "/snapshot", nil, 200, true)) {
		t.Fatal("retry changed snapshot")
	}
	request("GET", "/pipelines/support/1", nil, 200, true)
	request("GET", "/experiments/support-ab", nil, 200, true)
	dataset := map[string]any{"schema_version": "1.0.0", "scope": scope, "dataset_id": "scenarios", "dataset_version": 1, "name": "Synthetic scenarios", "snapshot": map[string]any{"digest": digest, "media_type": "application/json"}, "published_at": "2026-09-12T10:00:00Z"}
	request("POST", "/datasets", encode(dataset), 204, true)
	request("GET", "/datasets/scenarios/1", nil, 200, true)
	t.Run("publication invariants", func(t *testing.T) {
		if e := os.WriteFile(filepath.Join(dir, strings.Repeat("b", 64)), []byte("incorrect bytes"), 0600); e != nil {
			t.Fatal(e)
		}
		for _, change := range []func(map[string]any){
			func(d map[string]any) { d["variants"].([]any)[0].(map[string]any)["allocation_weight"] = 4000 },
			func(d map[string]any) { d["variants"].([]any)[1].(map[string]any)["variant_id"] = "A" },
			func(d map[string]any) { d["randomization_unit"] = "session" },
		} {
			d := fixture("iteration")
			d["experiment_version"] = 2
			change(d)
			request("POST", "/iterations", encode(d), 400, true)
		}
		d := fixture("iteration")
		d["experiment_version"] = 2
		d["variants"].([]any)[0].(map[string]any)["pipeline"].(map[string]any)["pipeline_version"] = 99
		request("POST", "/iterations", encode(d), 404, true)
		d = fixture("pipeline")
		d["pipeline_version"] = 3
		components := d["components"].([]any)
		d["components"] = append(components, components[0])
		request("POST", "/pipelines", encode(d), 400, true)
		d = fixture("pipeline")
		d["name"] = "rewrite"
		request("POST", "/pipelines", encode(d), 409, true)
		d = fixture("pipeline")
		d["pipeline_version"] = 0
		request("POST", "/pipelines", encode(d), 400, true)
		d = fixture("pipeline")
		d["scope"].(map[string]any)["project_id"] = "foreign"
		request("POST", "/pipelines", encode(d), 400, true)
		d = fixture("pipeline")
		d["pipeline_version"] = 3
		d["components"].([]any)[0].(map[string]any)["artifact"].(map[string]any)["digest"] = "sha256:" + strings.Repeat("b", 64)
		request("POST", "/pipelines", encode(d), 422, true)
		if !bytes.Equal(paused, request("GET", "/snapshot", nil, 200, true)) {
			t.Fatal("rejected publication changed snapshot")
		}
	})
	t.Run("cross-scope references", func(t *testing.T) {
		other := scope
		other.EnvironmentID = "isolated"
		otherDir := filepath.Join(root, other.OrganizationID, other.ProjectID, other.EnvironmentID)
		if e := os.MkdirAll(otherDir, 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(otherDir, hex.EncodeToString(sum[:])), content, 0600); e != nil {
			t.Fatal(e)
		}
		if e := service.CreateScope(ctx, other, "test-operator"); e != nil {
			t.Fatal(e)
		}
		for _, item := range []struct {
			file string
			kind cp.Kind
		}{{"experiment", cp.Experiments}, {"metric", cp.Metrics}} {
			d := fixture(item.file)
			d["scope"] = other
			if e := service.Publish(ctx, other, item.kind, encode(d), "test-operator"); e != nil {
				t.Fatal(e)
			}
		}
		d := fixture("iteration")
		d["scope"] = other
		if e := service.Publish(ctx, other, cp.Iterations, encode(d), "test-operator"); !errors.Is(e, cp.ErrNotFound) {
			t.Fatal("resolved another scope's pipeline", e)
		}
	})
	t.Run("atomic audit and immutable rows", func(t *testing.T) {
		bad := &cp.Service{Repository: failAuditRepo{repo}, Artifacts: service.Artifacts}
		if bad.SetOperational(ctx, scope, "support-ab", []byte(`{"schema_version":"1.0.0","experiment_version":1,"state":"running","traffic_basis_points":10000}`), "test-operator") == nil {
			t.Fatal("expected audit failure")
		}
		if !bytes.Equal(paused, request("GET", "/snapshot", nil, 200, true)) {
			t.Fatal("snapshot survived rolled-back audit")
		}
		for _, table := range []string{"pipeline_manifests", "experiment_iterations", "snapshots", "audit"} {
			if _, e := repo.DB.ExecContext(ctx, "DELETE FROM xp."+table); e == nil {
				t.Fatal("immutable delete allowed", table)
			}
		}
	})
	state := func(state string, traffic int) {
		current, _ := service.Snapshot(ctx, scope, "")
		var v xp.Snapshot
		_ = json.Unmarshal(current, &v)
		request("PUT", "/experiments/support-ab/state", encode(map[string]any{"schema_version": "1.0.0", "experiment_version": v.Experiments[0].ExperimentVersion, "state": state, "traffic_basis_points": traffic}), 204, true)
	}
	state("running", 10000)
	t.Run("versioned serving receipts and aggregates", func(t *testing.T) {
		raw := request("GET", "/snapshot", nil, http.StatusOK, true)
		snapshot, err := xp.ParseSnapshot(raw)
		if err != nil {
			t.Fatal(err)
		}
		client, err := xp.NewClient(scope, func(xp.ArtifactReference, xp.Subject) (bool, error) { return true, nil }, xp.Options{})
		if err != nil || !client.Refresh(snapshot) {
			t.Fatal("snapshot unavailable", err)
		}
		assignment, err := client.Decide("support-ab", xp.Subject{Unit: "user", SubjectID: "latency-subject"}, "production", "")
		if err != nil || assignment.Assignment == nil {
			t.Fatal("assignment unavailable", err)
		}
		a := assignment.Assignment
		receipt := cp.ServingLatencyReceipt{
			Version: "1.0.0", Scope: scope, ExecutionID: "latency-execution", Purpose: "production",
			AssignmentID: a.AssignmentID, SnapshotID: a.ConfigSnapshotID, ExperimentID: a.ExperimentID,
			ExperimentVersion: a.ExperimentVersion, VariantID: a.VariantID, Pipeline: a.Pipeline, DurationMillis: 400,
		}
		writer := rand.Text()
		handler := cp.Handler{Service: service, Auth: tokens,
			LatencyWriters: cp.Tokens{sha256.Sum256([]byte(writer)): {ActorID: "latency-writer", Scope: scope, Write: true}},
		}
		post := func(body cp.ServingLatencyReceipt, want int) {
			t.Helper()
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, base+"/serving-latency", bytes.NewReader(encode(body)))
			req.Header.Set("Authorization", "Bearer "+writer)
			req.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, req)
			if response.Code != want {
				t.Fatalf("receipt write returned %d, want %d", response.Code, want)
			}
		}
		wrongPin := receipt
		wrongPin.Pipeline.PipelineVersion++
		post(wrongPin, http.StatusConflict)
		post(receipt, http.StatusNoContent)
		post(receipt, http.StatusNoContent)
		conflict := receipt
		conflict.DurationMillis++
		post(conflict, http.StatusConflict)
		check := func(version string, arms []cp.ServingLatencyArm, outcomes ...cp.ServingOutcomeArm) {
			t.Helper()
			url := "/iterations/support-ab/1/serving-latency"
			if version != cp.ServingLatencyVersion {
				url += "?schema_version=" + version
			}
			body := request("GET", url, nil, http.StatusOK, true)
			var summary struct {
				Version  string `json:"schema_version"`
				Arms     []cp.ServingLatencyArm
				Outcomes []cp.ServingOutcomeArm
			}
			if json.Unmarshal(body, &summary) != nil || summary.Version != version ||
				!reflect.DeepEqual(summary.Arms, arms) || !reflect.DeepEqual(summary.Outcomes, outcomes) {
				t.Fatal("unexpected serving measurements", string(body))
			}
		}
		want := []cp.ServingLatencyArm{{VariantID: a.VariantID, MeasuredExecutions: 1, MeanDurationMillis: 400}}
		check(cp.ServingLatencyVersion, want)
		check(cp.ServingLatencyCostVersion, want)

		zero := uint64(0)
		measured := receipt
		measured.CostUSDMicros = &zero
		post(measured, http.StatusBadRequest)
		measured.Version = cp.ServingLatencyCostVersion
		post(measured, http.StatusConflict)
		measured.ExecutionID = "cost-execution-zero"
		post(measured, http.StatusNoContent)
		post(measured, http.StatusNoContent)
		want[0].MeasuredExecutions = 2
		want[0].Cost = &cp.ServingCost{MeasuredExecutions: 1, TotalUSDMicros: "0"}
		check(cp.ServingLatencyCostVersion, want)

		maxCost := uint64(9007199254740991)
		conflict = measured
		conflict.CostUSDMicros = &maxCost
		post(conflict, http.StatusConflict)
		measured.CostUSDMicros = &maxCost
		for _, id := range []string{"cost-execution-large-one", "cost-execution-large-two"} {
			measured.ExecutionID = id
			post(measured, http.StatusNoContent)
		}
		want[0].MeasuredExecutions = 4
		want[0].Cost = &cp.ServingCost{MeasuredExecutions: 3, TotalUSDMicros: "18014398509481982"}
		check(cp.ServingLatencyCostVersion, want)
		check(cp.ServingOutcomeVersion, want)

		outcome := measured
		outcome.ExecutionID = "outcome-failed"
		outcome.Outcome = "failed"
		outcome.DurationMillis = 650
		post(outcome, http.StatusBadRequest)
		outcome.Version = cp.ServingOutcomeVersion
		post(outcome, http.StatusNoContent)
		post(outcome, http.StatusNoContent)
		check(cp.ServingOutcomeVersion, want, cp.ServingOutcomeArm{VariantID: a.VariantID, Failed: 1})

		outcome.Outcome = "completed"
		post(outcome, http.StatusConflict)
		outcome.ExecutionID = "outcome-completed"
		outcome.DurationMillis = 400
		outcome.CostUSDMicros = &zero
		post(outcome, http.StatusNoContent)
		want[0].MeasuredExecutions++
		want[0].Cost.MeasuredExecutions++
		check(cp.ServingOutcomeVersion, want, cp.ServingOutcomeArm{VariantID: a.VariantID, Completed: 1, Failed: 1})
		check(cp.ServingLatencyCostVersion, want)
		want[0].Cost = nil
		check(cp.ServingLatencyVersion, want)

		traced := outcome
		traced.ExecutionID = "trace-failed"
		traced.Outcome = "failed"
		traced.Trace = &telemetry.TraceCorrelation{TraceID: strings.Repeat("a", 32), SpanID: strings.Repeat("b", 16)}
		post(traced, http.StatusBadRequest)
		traced.Version = cp.ServingTraceVersion
		post(traced, http.StatusNoContent)
		post(traced, http.StatusNoContent)
		conflict = traced
		conflict.Trace = &telemetry.TraceCorrelation{TraceID: traced.Trace.TraceID, SpanID: strings.Repeat("c", 16)}
		post(conflict, http.StatusConflict)

		legacy := cp.ServingExecution{ExecutionID: "outcome-failed"}
		correlated := cp.ServingExecution{ExecutionID: traced.ExecutionID, Trace: traced.Trace}
		first := []cp.ServingExecution{legacy}
		for i := range 49 {
			outcome.ExecutionID = fmt.Sprintf("page-failure-%02d", i)
			outcome.Outcome = "failed"
			post(outcome, http.StatusNoContent)
			first = append(first, cp.ServingExecution{ExecutionID: outcome.ExecutionID})
		}
		url := "/iterations/support-ab/1/serving-failures?variant_id=" + a.VariantID
		checkPage := func(suffix string, failures []cp.ServingExecution, after string) {
			t.Helper()
			body := request("GET", url+suffix, nil, http.StatusOK, true)
			var page struct {
				Version   string                `json:"schema_version"`
				Failures  []cp.ServingExecution `json:"failures"`
				NextAfter string                `json:"next_after"`
			}
			if json.Unmarshal(body, &page) != nil || page.Version != cp.ServingTraceVersion ||
				!reflect.DeepEqual(page.Failures, failures) || page.NextAfter != after {
				t.Fatal("unexpected serving failures", string(body))
			}
		}
		after := first[len(first)-1].ExecutionID
		checkPage("", first, after)
		checkPage("&after="+after, []cp.ServingExecution{correlated}, "")

		completedURL := "/iterations/support-ab/1/serving-executions?variant_id=" + a.VariantID + "&outcome=completed"
		body := request("GET", completedURL, nil, http.StatusOK, true)
		var page struct {
			Version    string                `json:"schema_version"`
			Executions []cp.ServingExecution `json:"executions"`
			NextAfter  string                `json:"next_after"`
		}
		wantExecutions := []cp.ServingExecution{{ExecutionID: "outcome-completed"}}
		if json.Unmarshal(body, &page) != nil || page.Version != "1.0.0" ||
			!reflect.DeepEqual(page.Executions, wantExecutions) || page.NextAfter != "" {
			t.Fatal("only the explicit completed outcome should be listed", string(body))
		}
	})
	t.Run("durable polling and workflow assignment", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "runtime.db")
		store, e := localstore.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		var cacheKey [32]byte
		_, _ = rand.Read(cacheKey[:])
		makeClient := func(st *localstore.Store) (*xp.Client, *config.Poller) {
			client, e := xp.NewClient(scope, func(xp.ArtifactReference, xp.Subject) (bool, error) { return true, nil }, xp.Options{Store: st})
			if e != nil {
				t.Fatal(e)
			}
			poller, e := config.New(client, config.Options{Endpoint: base + "/snapshot", HTTPClient: server.Client(), Token: func(context.Context) (string, error) { return token, nil }, Cache: st, CacheKey: cacheKey[:]})
			if e != nil {
				t.Fatal(e)
			}
			return client, poller
		}
		client, poller := makeClient(store)
		if e = poller.Poll(ctx); e != nil {
			t.Fatal(e)
		}
		a, e := client.Decide("support-ab", xp.Subject{Unit: "user", SubjectID: "user-1"}, "production", "workflow-1")
		if e != nil || a.Status != "assigned" {
			t.Fatal(a, e)
		}
		if e = poller.Poll(ctx); e != nil {
			t.Fatal("conditional refresh", e)
		}
		iteration := fixture("iteration")
		iteration["experiment_version"] = 2
		request("POST", "/iterations", encode(iteration), 204, true)
		request("PUT", "/experiments/support-ab/state", []byte(`{"schema_version":"1.0.0","experiment_version":1,"state":"running","traffic_basis_points":10000}`), 409, true)
		state("running", 10000)
		if e = poller.Poll(ctx); e != nil {
			t.Fatal(e)
		}
		b, _ := client.Decide("support-ab", xp.Subject{Unit: "user", SubjectID: "user-1"}, "production", "workflow-1")
		if !reflect.DeepEqual(a, b) {
			t.Fatal("workflow repinned")
		}
		if e = store.Close(); e != nil {
			t.Fatal(e)
		}
		store, e = localstore.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		defer store.Close()
		client, poller = makeClient(store)
		if e = poller.Bootstrap(); e != nil {
			t.Fatal(e)
		}
		b, _ = client.Decide("support-ab", xp.Subject{Unit: "user", SubjectID: "user-1"}, "production", "workflow-1")
		if !reflect.DeepEqual(a, b) {
			t.Fatal("restart changed assignment")
		}
		// A different key cannot authenticate previously cached configuration.
		badKey := append([]byte(nil), cacheKey[:]...)
		badKey[0] ^= 1
		cold, _ := xp.NewClient(scope, func(xp.ArtifactReference, xp.Subject) (bool, error) { return true, nil }, xp.Options{Store: store})
		badPoller, _ := config.New(cold, config.Options{Endpoint: base + "/snapshot", HTTPClient: server.Client(), Token: func(context.Context) (string, error) { return token, nil }, Cache: store, CacheKey: badKey})
		if badPoller.Bootstrap() == nil {
			t.Fatal("unauthenticated cache accepted")
		}
	})
	t.Run("concurrent scoped revisions", func(t *testing.T) {
		before, _ := service.Snapshot(ctx, scope, "")
		var b xp.Snapshot
		_ = json.Unmarshal(before, &b)
		var wg sync.WaitGroup
		failures := make(chan error, 10)
		for i := 1; i <= 10; i++ {
			wg.Add(1)
			go func(n int) {
				defer wg.Done()
				data := encode(map[string]any{"schema_version": "1.0.0", "experiment_version": 2, "state": "running", "traffic_basis_points": n})
				failures <- service.SetOperational(ctx, scope, "support-ab", data, "test-operator")
			}(i)
		}
		wg.Wait()
		close(failures)
		for e := range failures {
			if e != nil {
				t.Fatal(e)
			}
		}
		after, _ := service.Snapshot(ctx, scope, "")
		var a xp.Snapshot
		_ = json.Unmarshal(after, &a)
		if a.Revision != b.Revision+10 {
			t.Fatal("lost revision", a.Revision, b.Revision)
		}
		var rows, distinct int
		if err = repo.DB.QueryRowContext(ctx, "SELECT count(*),count(DISTINCT revision) FROM xp.snapshots WHERE environment_id='test'").Scan(&rows, &distinct); err != nil || rows != distinct {
			t.Fatal("duplicate revisions", err)
		}
	})
	var audits []cp.Audit
	_ = json.Unmarshal(request("GET", "/audit", nil, 200, true), &audits)
	if len(audits) < 15 {
		t.Fatal("missing audit records")
	}
	for _, a := range audits {
		if a.ActorID != "test-operator" || a.AuditID == "" {
			t.Fatal("invalid audit provenance")
		}
	}
	// Scoped reads require matching independent credentials, not just path knowledge.
	req, _ := http.NewRequestWithContext(ctx, "GET", strings.Replace(base, "project-demo", "foreign", 1)+"/snapshot", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response, e := server.Client().Do(req)
	if e != nil {
		t.Fatal(e)
	}
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatal("foreign scope authorized")
	}
}
