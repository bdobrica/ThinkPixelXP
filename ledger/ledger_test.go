package ledger

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"thinkpixelxp/backbone"
	xp "thinkpixelxp/sdk/go/assignment"
)

var fixtureScope = xp.Scope{OrganizationID: "org-demo", ProjectID: "project-demo", EnvironmentID: "test"}

func fixture(t *testing.T, name string) document {
	t.Helper()
	b, err := os.ReadFile("../contracts/v1/examples/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return readDoc(t, b)
}
func readDoc(t *testing.T, b []byte) document {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var out document
	if err := d.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}
func copyDoc(d document) document {
	var out document
	dcd := json.NewDecoder(bytes.NewReader(wire(d)))
	dcd.UseNumber()
	_ = dcd.Decode(&out)
	return out
}

type fakeRegistry struct {
	scope   xp.Scope
	docs    map[string][]byte
	failure error
}

func (r *fakeRegistry) Get(_ context.Context, s xp.Scope, kind, id string, v int64) ([]byte, error) {
	if r.failure != nil {
		return nil, r.failure
	}
	if s != r.scope {
		return nil, ErrMissing
	}
	b, ok := r.docs[refKey(kind, id, v)]
	if !ok {
		return nil, ErrMissing
	}
	return append([]byte(nil), b...), nil
}
func (r *fakeRegistry) put(kind string, d document) {
	d = copyDoc(d)
	s := specifications[kind]
	r.docs[refKey(kind, str(d[s[1]]), integer(d[s[2]]))] = wire(d)
}

type fakeArtifacts map[string][]byte

func (a fakeArtifacts) Read(_ context.Context, _ xp.Scope, r xp.ArtifactReference) ([]byte, error) {
	b, ok := a[r.Digest]
	if !ok {
		return nil, ErrMissing
	}
	return b, nil
}
func (a fakeArtifacts) add(body []byte) document {
	sum := sha256.Sum256(body)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	a[digest] = body
	return document{"digest": digest, "media_type": "application/json"}
}

type rig struct {
	t         *testing.T
	raw       *backbone.Store
	store     *Store
	engine    *Engine
	registry  *fakeRegistry
	artifacts fakeArtifacts
	path      string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, registry: &fakeRegistry{scope: fixtureScope, docs: map[string][]byte{}}, artifacts: fakeArtifacts{}}
	for kind, name := range map[string]string{"iterations": "iteration", "metrics": "metric", "pipelines": "pipeline", "evaluators": "evaluator", "workflows": "workflow"} {
		r.registry.put(kind, fixture(t, name))
	}
	r.registry.put("pipelines", fixture(t, "pipeline-candidate"))
	ev := fixture(t, "evaluator")
	ev["output_schema"] = r.artifacts.add([]byte(`{"type":"boolean"}`))
	r.registry.put("evaluators", ev)
	r.snapshot(fixture(t, "iteration"), "snapshot-001")
	var err error
	r.raw, err = backbone.Open(filepath.Join(t.TempDir(), "inbox.db"), fixtureScope, "inbox", backbone.InboxLimits())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.raw.Close() })
	r.path = filepath.Join(t.TempDir(), "ledger.db")
	r.store, err = Open(r.path, fixtureScope, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.store.Close() })
	r.engine = &Engine{Source: r.raw, Registry: r.registry, Artifacts: r.artifacts, Repository: r.store}
	return r
}
func (r *rig) snapshot(iter document, id string) {
	e := document{}
	for _, key := range []string{"experiment_id", "experiment_version", "randomization_unit", "eligibility", "variants"} {
		e[key] = iter[key]
	}
	e["state"] = "running"
	e["traffic_basis_points"] = 10000
	d := document{"schema_version": "1.0.0", "algorithm": "xp-sha256-v1", "scope": fixtureScope, "snapshot_id": id, "revision": 1, "experiments": []any{e}}
	r.registry.docs[refKey("snapshots", id, 0)] = wire(d)
}
func (r *rig) add(kind, id string, change func(document)) []byte {
	r.t.Helper()
	d := fixture(r.t, kind)
	if id != "" {
		d["event_id"] = id
	}
	if change != nil {
		change(d)
	}
	b := wire(d)
	e, err := backbone.Parse(b)
	if err != nil {
		r.t.Fatal("invalid fixture", kind, err)
	}
	if err = r.raw.Accept(context.Background(), e.Subject(), b); err != nil {
		r.t.Fatal(err)
	}
	return b
}
func (r *rig) project() Projection {
	r.t.Helper()
	if err := r.engine.Reconcile(context.Background()); err != nil {
		r.t.Fatal(err)
	}
	p, err := r.store.Load()
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}
func fact(p Projection, id string) Fact {
	for _, f := range p.Facts {
		if f.EventID == id {
			return f
		}
	}
	return Fact{}
}
func configuredMetric(r *rig, kind, aggregation, missing string) {
	m := fixture(r.t, "metric")
	m["kind"] = kind
	m["aggregation"] = aggregation
	m["missing_value_policy"] = missing
	r.registry.put("metrics", m)
}

func TestDelayedReconciliationFallbackAndUnitWeight(t *testing.T) {
	r := newRig(t)
	r.add("outcome", "", nil)
	p := r.project()
	if f := fact(p, "event-outcome"); f.State != "pending" || f.Reason != "assignment_missing" || len(p.Units) != 0 {
		t.Fatal(f, p.Units)
	}
	r.add("assignment", "", nil)
	for i := 0; i < 25; i++ {
		r.add("exposure", fmt.Sprintf("exposure-%03d", i), func(d document) {
			d["trace"] = document{"trace_id": "11111111111111111111111111111111", "span_id": fmt.Sprintf("%016x", i+1)}
		})
	}
	r.add("feedback", "", nil)
	r.add("evaluation", "", nil)
	p = r.project()
	if len(p.Units) != 1 {
		t.Fatal(p.Units)
	}
	u := p.Units[0]
	if u.Weight != 1 || u.VariantID != "A" || len(u.ExposureIDs) != 25 || len(u.DeviationIDs) != 25 || u.Measurements[0].Boolean == nil || !*u.Measurements[0].Boolean {
		t.Fatal(u)
	}
	f := fact(p, "event-outcome")
	if f.State != "valid" || f.Subject.SubjectID != "user-001" || f.ExperimentID != "support-ab" || f.AssignmentID != "assignment-001" || f.ReceivedAt == "" {
		t.Fatal(f)
	}
	if fact(p, "event-evaluation").State != "valid" {
		t.Fatal("standalone evaluation not retained")
	}
	trace := readDoc(t, fact(p, "exposure-000").Envelope)["trace"]
	if str(obj(trace)["span_id"]) != "0000000000000001" {
		t.Fatal("trace lost")
	}
	revision := p.Revision
	r.add("outcome", "", nil)
	if next := r.project(); next.Revision != revision {
		t.Fatal("duplicate changed generation")
	}
	r.add("assignment", "assignment-repeated-envelope", nil)
	next := r.project()
	if !same(next.Units, p.Units) {
		t.Fatal("assignment alias changed weight")
	}
	r.store.Close()
	var err error
	r.store, err = Open(r.path, fixtureScope, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	r.engine.Repository = r.store
	r.registry.failure = errors.New("backend unavailable")
	if next = r.project(); next.Revision != revision+1 {
		t.Fatal("immutable references not retained across restart", next.Revision)
	}
}

func TestEventTimeAggregation(t *testing.T) {
	for _, tc := range []struct {
		aggregation string
		want        Rational
	}{{"sum", Rational{"9007199254740999", "1"}}, {"mean", Rational{"3002399751580333", "1"}}, {"last", Rational{"4", "1"}}} {
		t.Run(tc.aggregation, func(t *testing.T) {
			r := newRig(t)
			configuredMetric(r, "continuous", tc.aggregation, "missing")
			r.add("assignment", "", nil)
			for _, v := range []struct{ id, at, value string }{{"b", "2026-09-12T10:00:00.0000000001Z", "2"}, {"a", "2026-09-12T10:00:00Z", "9007199254740993"}, {"c", "2026-09-12T10:00:00.0000000001Z", "4"}, {"before", "2026-09-12T09:59:59.9999999999Z", "100"}, {"end", "2026-09-13T10:00:00Z", "100"}} {
				r.add("outcome", v.id, func(d document) { d["occurred_at"] = v.at; obj(d["payload"])["value"] = json.Number(v.value) })
			}
			p := r.project()
			m := p.Units[0].Measurements[0]
			if m.Number == nil || *m.Number != tc.want || len(m.EventIDs) != 3 {
				t.Fatal(m)
			}
			r.add("outcome", "late", func(d document) {
				d["occurred_at"] = "2026-09-12T23:00:00Z"
				obj(d["payload"])["value"] = json.Number("1")
			})
			next := r.project()
			if next.Revision != p.Revision+1 || next.SourceDigest == p.SourceDigest {
				t.Fatal("late evidence failed to revise provenance")
			}
		})
	}
	t.Run("nonterminating_mean", func(t *testing.T) {
		r := newRig(t)
		configuredMetric(r, "continuous", "mean", "zero")
		r.add("assignment", "", nil)
		for i, v := range []int{0, 0, 1} {
			r.add("outcome", fmt.Sprintf("mean-%d", i), func(d document) { obj(d["payload"])["value"] = v })
		}
		m := r.project().Units[0].Measurements[0]
		if m.Number == nil || *m.Number != (Rational{"1", "3"}) {
			t.Fatal(m)
		}
	})
}

func TestMissingAndInvalidMeasurement(t *testing.T) {
	for _, policy := range []string{"zero", "missing"} {
		t.Run(policy, func(t *testing.T) {
			r := newRig(t)
			configuredMetric(r, "binary", "any", policy)
			r.add("assignment", "", nil)
			m := r.project().Units[0].Measurements[0]
			if m.State != policy || policy == "zero" && (m.Boolean == nil || *m.Boolean) {
				t.Fatal(m)
			}
		})
	}
	r := newRig(t)
	r.add("assignment", "", nil)
	r.add("outcome", "", func(d document) { obj(d["payload"])["value"] = 1 })
	p := r.project()
	if fact(p, "event-outcome").Reason != "metric_value_mismatch" || p.Units[0].Measurements[0].State != "invalid" {
		t.Fatal(p.Facts, p.Units)
	}
}

func TestReferenceAndPurposeValidation(t *testing.T) {
	for name, tc := range map[string]struct {
		kind, reason string
		change       func(document)
	}{
		"variant": {"assignment", "assigned_treatment_mismatch", func(d document) { obj(d["payload"])["variant_id"] = "B" }},
		"unit":    {"assignment", "randomization_unit_mismatch", func(d document) { obj(obj(d["payload"])["subject"])["unit"] = "session" }},
		"purpose": {"outcome", "execution_purpose_mismatch", func(d document) { d["execution_purpose"] = "offline" }},
		"score":   {"evaluation", "evaluator_score_mismatch", func(d document) { obj(d["payload"])["score"] = 1 }},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if tc.kind != "assignment" {
				r.add("assignment", "", nil)
			}
			r.add(tc.kind, "bad", tc.change)
			p := r.project()
			f := fact(p, "bad")
			if f.State != "rejected" || f.Reason != tc.reason {
				t.Fatal(f)
			}
		})
	}
}

func TestPendingReferencesAndAtomicFailure(t *testing.T) {
	r := newRig(t)
	key := refKey("iterations", "support-ab", 1)
	iteration := r.registry.docs[key]
	delete(r.registry.docs, key)
	r.add("assignment", "", nil)
	r.add("outcome", "", nil)
	p := r.project()
	if len(p.Units) != 0 || fact(p, "event-assignment").State != "pending" {
		t.Fatal(p)
	}
	r.registry.failure = errors.New("temporary backend failure")
	if err := r.engine.Reconcile(context.Background()); err == nil {
		t.Fatal("backend failure ignored")
	}
	after, _ := r.store.Load()
	if after.Revision != p.Revision {
		t.Fatal("partial generation committed")
	}
	r.registry.failure = nil
	r.registry.docs[key] = iteration
	p = r.project()
	if len(p.Units) != 1 || fact(p, "event-outcome").State != "valid" {
		t.Fatal(p)
	}
	r.engine.MaxRecords = 1
	if err := r.engine.Reconcile(context.Background()); !errors.Is(err, backbone.ErrFull) {
		t.Fatal("truncated population", err)
	}
	after, _ = r.store.Load()
	if after.Revision != p.Revision {
		t.Fatal("capacity replaced generation")
	}
	r.engine.MaxRecords = 0
	r.store.maxBytes = 1
	r.add("feedback", "", nil)
	if err := r.engine.Reconcile(context.Background()); !errors.Is(err, ErrCapacity) {
		t.Fatal(err)
	}
	after, _ = r.store.Load()
	if after.Revision != p.Revision {
		t.Fatal("failed commit changed state")
	}
}

func TestWorkflowAgreementAndAppendOnlyPins(t *testing.T) {
	r := newRig(t)
	wf := fixture(t, "workflow")
	wf["pinned_assignments"] = []any{}
	r.registry.put("workflows", wf)
	r.add("assignment", "", func(d document) { d["workflow_instance_id"] = "workflow-001" })
	r.add("outcome", "", func(d document) { d["workflow_instance_id"] = "workflow-001" })
	p := r.project()
	if fact(p, "event-assignment").Reason != "workflow_pin_missing" || len(p.Units) != 0 {
		t.Fatal(p.Facts)
	}
	r.registry.put("workflows", fixture(t, "workflow"))
	p = r.project()
	if len(p.Units) != 1 || fact(p, "event-outcome").State != "valid" {
		t.Fatal(p.Facts)
	}
	r.registry.put("workflows", wf)
	if err := r.engine.Reconcile(context.Background()); !errors.Is(err, ErrReference) {
		t.Fatal("pin removal accepted", err)
	}
	after, _ := r.store.Load()
	if after.Revision != p.Revision {
		t.Fatal("workflow mutation rewrote projection")
	}
}

func TestAllRandomizationUnitsAndWorkflowIdentity(t *testing.T) {
	for _, unit := range []string{"request", "user", "session", "workflow_instance"} {
		t.Run(unit, func(t *testing.T) {
			r := newRig(t)
			iteration := fixture(t, "iteration")
			iteration["randomization_unit"] = unit
			r.registry.put("iterations", iteration)
			r.snapshot(iteration, "snapshot-001")
			metric := fixture(t, "metric")
			metric["analysis_unit"] = unit
			r.registry.put("metrics", metric)
			assignment := fixture(t, "assignment")
			subject := obj(obj(assignment["payload"])["subject"])
			subject["unit"] = unit
			if unit == "workflow_instance" {
				subject["subject_id"] = "workflow-001"
				assignment["workflow_instance_id"] = "workflow-001"
				wf := fixture(t, "workflow")
				wf["pinned_assignments"] = []any{assignment["payload"]}
				r.registry.put("workflows", wf)
			}
			r.add("assignment", "", func(d document) {
				for k, v := range assignment {
					d[k] = v
				}
			})
			r.add("outcome", "", func(d document) {
				if unit == "workflow_instance" {
					d["workflow_instance_id"] = "workflow-001"
				}
			})
			p := r.project()
			if len(p.Units) != 1 || p.Units[0].Subject.Unit != unit || p.Units[0].Weight != 1 {
				t.Fatal(p.Facts, p.Units)
			}
			if unit == "workflow_instance" {
				r.add("outcome", "missing-workflow", nil)
				p = r.project()
				if fact(p, "missing-workflow").Reason != "workflow_identity_mismatch" {
					t.Fatal(p.Facts)
				}
			}
		})
	}
}

func TestDistinctAssignmentIDsCannotAmplifyOrChooseWinner(t *testing.T) {
	r := newRig(t)
	r.add("assignment", "", nil)
	if len(r.project().Units) != 1 {
		t.Fatal("missing initial unit")
	}
	r.add("assignment", "regenerated", func(d document) { obj(d["payload"])["assignment_id"] = "another-assignment" })
	r.add("outcome", "", nil)
	p := r.project()
	if len(p.Units) != 0 || fact(p, "event-assignment").Reason != "unit_assignment_conflict" || fact(p, "event-outcome").Reason != "assignment_rejected" {
		t.Fatal(p)
	}
	records, err := r.raw.Snapshot(context.Background(), 100, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(records)
	other, err := Build(context.Background(), fixtureScope, records, nil, r.registry, r.artifacts)
	if err != nil {
		t.Fatal(err)
	}
	p.Revision = 0
	if !same(p, other) {
		t.Fatal("arrival order changed result")
	}
}

func TestFeedbackAndEvaluationMappings(t *testing.T) {
	for _, source := range []string{"feedback", "evaluation"} {
		t.Run(source, func(t *testing.T) {
			r := newRig(t)
			m := fixture(t, "metric")
			m["source"] = source
			mapping := document{"schema_version": "1.0.0", "input_kind": "number", "operation": "equals", "equals": 1}
			if source == "feedback" {
				m["source_key"] = "helpful"
			} else {
				m["source_key"] = "state-check"
				m["evaluator"] = document{"evaluator_id": "state-check", "evaluator_version": 1}
				mapping = document{"schema_version": "1.0.0", "input_kind": "boolean", "operation": "identity"}
			}
			m["source_configuration"] = r.artifacts.add(wire(mapping))
			r.registry.put("metrics", m)
			r.add("assignment", "", nil)
			change := func(d document) {
				if source == "evaluation" {
					target := obj(obj(d["payload"])["target"])
					target["execution_purpose"] = "production"
					target["assignment_id"] = "assignment-001"
					target["pipeline"] = document{"pipeline_id": "support", "pipeline_version": 2}
				}
			}
			r.add(source, "measurement", change)
			p := r.project()
			value := p.Units[0].Measurements[0]
			if value.State != "observed" || value.Boolean == nil || !*value.Boolean {
				t.Fatal(value, p.Facts)
			}
			if source == "evaluation" {
				r.add("evaluation", "repeat-evaluation", change)
				p = r.project()
				if len(p.Units[0].Measurements[0].EventIDs) != 1 {
					t.Fatal("evaluation ID counted twice")
				}
			}
		})
	}
}

func TestFailedEvaluationIsNotNumericZero(t *testing.T) {
	r := newRig(t)
	m := fixture(t, "metric")
	m["source"] = "evaluation"
	m["source_key"] = "state-check"
	m["evaluator"] = document{"evaluator_id": "state-check", "evaluator_version": 1}
	m["source_configuration"] = r.artifacts.add([]byte(`{"schema_version":"1.0.0","input_kind":"boolean","operation":"identity"}`))
	m["missing_value_policy"] = "missing"
	r.registry.put("metrics", m)
	r.add("assignment", "", nil)
	r.add("evaluation", "failed", func(d document) {
		p := obj(d["payload"])
		p["status"] = "failed"
		p["failure_code"] = "test_failure"
		delete(p, "score")
		target := obj(p["target"])
		target["assignment_id"] = "assignment-001"
		target["execution_purpose"] = "production"
	})
	p := r.project()
	mout := p.Units[0].Measurements[0]
	if fact(p, "failed").State != "valid" || mout.State != "missing" || mout.Boolean != nil || len(mout.EventIDs) != 0 {
		t.Fatal(p.Facts, mout)
	}
}

func TestScopeCorruptionAndProjectionCAS(t *testing.T) {
	r := newRig(t)
	r.add("assignment", "", nil)
	p := r.project()
	stale := p
	stale.SourceDigest = "sha256:" + string(bytes.Repeat([]byte("a"), 64))
	r.add("feedback", "", nil)
	r.project()
	if err := r.store.Commit(context.Background(), stale); !errors.Is(err, ErrStorage) {
		t.Fatal("stale generation accepted", err)
	}
	foreign := fixtureScope
	foreign.EnvironmentID = "foreign"
	if s, err := Open(r.path, foreign, 64<<20); err == nil {
		s.Close()
		t.Fatal("scope rebound")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.engine.Reconcile(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	bad := copyDoc(fixture(t, "iteration"))
	bad["scope"] = foreign
	r2 := newRig(t)
	r2.registry.put("iterations", bad)
	r2.add("assignment", "", nil)
	if err := r2.engine.Reconcile(context.Background()); !errors.Is(err, ErrReference) {
		t.Fatal("foreign reference accepted", err)
	}
}

func TestSnapshotOrderAndArtifactLocatorsAreNotTreatmentIdentity(t *testing.T) {
	r := newRig(t)
	key := refKey("snapshots", "snapshot-001", 0)
	snapshot := readDoc(t, r.registry.docs[key])
	e := obj(snapshot["experiments"].([]any)[0])
	v := e["variants"].([]any)
	v[0], v[1] = v[1], v[0]
	delete(obj(e["eligibility"]), "locator")
	r.registry.docs[key] = wire(snapshot)
	r.add("assignment", "", nil)
	if p := r.project(); len(p.Units) != 1 {
		t.Fatal(p.Facts)
	}
}

func TestSourceMappingMissingDigestAndEvaluatorSchemaIsolation(t *testing.T) {
	t.Run("pending_mapping_resolves_without_new_events", func(t *testing.T) {
		r := newRig(t)
		m := fixture(t, "metric")
		m["source"] = "feedback"
		m["source_key"] = "helpful"
		ref := r.artifacts.add([]byte(`{"schema_version":"1.0.0","input_kind":"number","operation":"equals","equals":1}`))
		m["source_configuration"] = ref
		r.registry.put("metrics", m)
		body := r.artifacts[str(ref["digest"])]
		delete(r.artifacts, str(ref["digest"]))
		r.add("assignment", "", nil)
		r.add("feedback", "", nil)
		p := r.project()
		if p.Units[0].Measurements[0].State != "pending" {
			t.Fatal(p.Units)
		}
		r.artifacts[str(ref["digest"])] = body
		next := r.project()
		if next.SourceDigest != p.SourceDigest || next.Revision != p.Revision+1 || next.Units[0].Measurements[0].State != "observed" {
			t.Fatal("reference-only reconciliation failed")
		}
	})
	t.Run("digest_mismatch", func(t *testing.T) {
		r := newRig(t)
		d := readDoc(t, r.registry.docs[refKey("evaluators", "state-check", 1)])
		digest := str(obj(d["output_schema"])["digest"])
		r.artifacts[digest] = []byte(`{"type":"number"}`)
		r.add("evaluation", "", nil)
		if err := r.engine.Reconcile(context.Background()); !errors.Is(err, ErrReference) {
			t.Fatal(err)
		}
	})
	t.Run("no_external_schema_retrieval", func(t *testing.T) {
		r := newRig(t)
		d := fixture(t, "evaluator")
		d["output_schema"] = r.artifacts.add([]byte(`{"$ref":"https://invalid.example/evaluator-schema"}`))
		r.registry.put("evaluators", d)
		r.add("evaluation", "", nil)
		if err := r.engine.Reconcile(context.Background()); !errors.Is(err, ErrReference) {
			t.Fatal(err)
		}
	})
}

func TestNonProductionAndBinaryLast(t *testing.T) {
	t.Run("purpose_separation", func(t *testing.T) {
		r := newRig(t)
		r.add("assignment", "", func(d document) { d["execution_purpose"] = "shadow" })
		r.add("outcome", "", func(d document) { d["execution_purpose"] = "shadow" })
		p := r.project()
		if len(p.Units) != 0 || fact(p, "event-outcome").State != "valid" {
			t.Fatal(p)
		}
	})
	t.Run("binary_last", func(t *testing.T) {
		r := newRig(t)
		configuredMetric(r, "binary", "last", "zero")
		r.add("assignment", "", nil)
		r.add("outcome", "z", func(d document) { obj(d["payload"])["value"] = false })
		r.add("outcome", "a", nil)
		p := r.project()
		m := p.Units[0].Measurements[0]
		if m.Boolean == nil || *m.Boolean || !same(m.EventIDs, []string{"a", "z"}) {
			t.Fatal(m)
		}
	})
}

func TestProjectionCannotRepurposeRawInbox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raw.db")
	raw, err := backbone.Open(path, fixtureScope, "inbox", backbone.InboxLimits())
	if err != nil {
		t.Fatal(err)
	}
	raw.Close()
	if projection, err := Open(path, fixtureScope, 1<<20); err == nil {
		projection.Close()
		t.Fatal("repurposed an existing raw inbox")
	}
	raw, err = backbone.Open(path, fixtureScope, "inbox", backbone.InboxLimits())
	if err != nil {
		t.Fatal("damaged original inbox", err)
	}
	raw.Close()
}
