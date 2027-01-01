package statistics

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"os"
	"slices"
	"testing"
	"time"

	"thinkpixelxp/backbone"
	"thinkpixelxp/contracts"
	"thinkpixelxp/ledger"
	xp "thinkpixelxp/sdk/go/assignment"
)

type closed struct{ at string }

func (c closed) Closure(_ context.Context, _ xp.Scope, plan, projection string) (*Closure, error) {
	return &Closure{plan, projection, c.at}, nil
}
func fixture(t *testing.T, kind string) (Plan, ledger.Projection) {
	t.Helper()
	p, s, err := GenerateAA(context.Background(), 1, 400, "user", kind)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Units) != 400 {
		t.Fatal("generator units", len(s.Units), s.Facts[0])
	}
	return p, s
}
func analyze(t *testing.T, p Plan, s ledger.Projection, closure ClosureSource) Result {
	t.Helper()
	before := Digest(s)
	r, err := Analyze(context.Background(), p.Scope, p, s, "2026-09-15T00:00:00Z", closure)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := contracts.Validate(ResultSchema, wire(r)); err != nil {
		t.Fatal("result contract", err, string(wire(r)))
	}
	if Digest(s) != before {
		t.Fatal("analysis mutated input projection")
	}
	return r
}
func clone[T any](v T) T { var out T; _ = json.Unmarshal(wire(v), &out); return out }
func has(r Result, reason string) bool {
	for _, v := range r.Health.Reasons {
		if v == reason {
			return true
		}
	}
	return false
}

func TestITTHealthAndSampling(t *testing.T) {
	plan, p := fixture(t, "binary")
	baseline := analyze(t, plan, p, closed{plan.AnalysisAt})
	if !baseline.Health.DecisionGrade || baseline.Estimate.State != "available" || baseline.Arms[0].Assigned+baseline.Arms[1].Assigned != 400 {
		t.Fatal(baseline)
	}
	preview := analyze(t, plan, p, nil)
	if preview.Health.DecisionGrade || !has(preview, "evidence_not_closed") {
		t.Fatal(preview)
	}
	for i := range p.Units {
		p.Units[i].ExposureIDs = []string{"exposure"}
		p.Units[i].DeviationIDs = []string{"exposure"}
	}
	// Repeated spans are diagnostic facts, not units or SRM enrollments.
	f := p.Facts[0]
	var e map[string]any
	_ = json.Unmarshal(f.Envelope, &e)
	for i := 0; i < 100; i++ {
		copy := f
		copy.EventID = stringID(i)
		e["event_id"] = copy.EventID
		e["trace"] = map[string]any{"trace_id": "11111111111111111111111111111111", "span_id": "2222222222222222"}
		copy.Envelope = wire(e)
		p.Facts = append(p.Facts, copy)
	}
	r := analyze(t, plan, p, closed{plan.AnalysisAt})
	if r.Health.SRM.Counts != baseline.Health.SRM.Counts || Digest(r.Estimate) != Digest(baseline.Estimate) {
		t.Fatal("trace/event amplification")
	}
	for _, arm := range r.Arms {
		if arm.Exposed != arm.Assigned || arm.Deviated != arm.Assigned {
			t.Fatal(arm)
		}
	}
}
func stringID(i int) string { return big.NewInt(int64(i + 10000)).String() }

func TestRepeatedSpansThroughLedger(t *testing.T) {
	plan, p := fixture(t, "binary")
	baseline := analyze(t, plan, p, closed{plan.AnalysisAt})
	registry := syntheticRegistry{}
	for _, ref := range p.References {
		registry[fmt.Sprintf("%s/%s/%d", ref.Kind, ref.ID, ref.Version)] = ref.Body
	}
	records := []backbone.Record{}
	for _, f := range p.Facts {
		records = append(records, backbone.Record{Body: f.Envelope, ReceivedAt: time.Date(2026, 9, 14, 0, 0, 0, 0, time.UTC)})
	}
	unexposed := slices.IndexFunc(p.Units, func(unit ledger.Unit) bool { return len(unit.ExposureIDs) == 0 })
	if unexposed < 0 {
		t.Fatal("fixture must include an unexposed subject")
	}
	u := p.Units[unexposed]
	for i := 0; i < 100; i++ {
		e := map[string]any{"schema_version": "1.0.0", "scope": plan.Scope, "event_id": fmt.Sprintf("span-exposure-%d", i), "event_type": "exposure", "producer_id": "aa-generator", "execution_purpose": "production", "occurred_at": "2026-09-12T12:30:00Z", "trace": map[string]any{"trace_id": "11111111111111111111111111111111", "span_id": fmt.Sprintf("%016x", i+1)}, "payload": map[string]any{"assignment_id": u.AssignmentID, "execution_id": fmt.Sprintf("execution-%d", i), "exposure_point": "runtime.started", "realized_treatment": map[string]any{"components": []any{map[string]any{"component_id": "runtime", "role": "runtime", "artifact": xp.ArtifactReference{Digest: Digest(map[string]any{}), MediaType: "application/json"}}}, "protocol_deviations": []any{}}}}
		records = append(records, backbone.Record{Body: wire(e), ReceivedAt: time.Date(2026, 9, 14, 0, 0, 0, 0, time.UTC)})
	}
	q, err := ledger.Build(context.Background(), plan.Scope, records, nil, registry, nil)
	if err != nil {
		t.Fatal(err)
	}
	q.Revision = 2
	r := analyze(t, plan, q, closed{plan.AnalysisAt})
	wantExposed := baseline.Arms[0].Exposed + baseline.Arms[1].Exposed + 1
	if len(q.Units) != 400 || r.Health.SRM.Counts != baseline.Health.SRM.Counts || Digest(r.Estimate) != Digest(baseline.Estimate) || r.Arms[0].Exposed+r.Arms[1].Exposed != wantExposed || !r.Health.DecisionGrade {
		t.Fatal("repeated spans changed analysis", r)
	}
}

func TestMissingInvalidAndInsufficient(t *testing.T) {
	plan, p := fixture(t, "continuous")
	p.Units[0].Measurements[0].State = "missing"
	p.Units[0].Measurements[0].Number = nil
	p.Units[0].Measurements[0].EventIDs = []string{}
	r := analyze(t, plan, p, closed{plan.AnalysisAt})
	if r.Health.DecisionGrade || !has(r, "missing_outcomes") || r.Estimate.Population != "observed_only_diagnostic" || r.Health.SRM.Counts[0]+r.Health.SRM.Counts[1] != 400 {
		t.Fatal(r)
	}
	p.Units[0].Measurements[0].State = "invalid"
	r = analyze(t, plan, p, closed{plan.AnalysisAt})
	if r.Health.State != "invalid" || r.Health.DecisionGrade {
		t.Fatal(r)
	}
	plan.MinPerVariant = 1000
	r = analyze(t, plan, p, closed{plan.AnalysisAt})
	if r.Estimate.State != "insufficient_data" || r.Estimate.Lower != nil {
		t.Fatal(r)
	}
	p.Units = append(p.Units, p.Units[0])
	if _, err := Analyze(context.Background(), plan.Scope, plan, p, "2026-09-15T00:00:00Z", nil); err == nil {
		t.Fatal("duplicate unit accepted")
	}
}
func TestHorizonAndScope(t *testing.T) {
	plan, p := fixture(t, "binary")
	r, err := Analyze(context.Background(), plan.Scope, plan, p, "2026-09-13T00:00:00Z", nil)
	if err != nil || r.Health.DecisionGrade || !has(r, "horizon_open") {
		t.Fatal(r, err)
	}
	bad := plan
	bad.AnalysisAt = "2026-09-13T00:00:00Z"
	if _, err := Analyze(context.Background(), plan.Scope, bad, p, "2026-09-15T00:00:00Z", nil); err == nil {
		t.Fatal("immature horizon accepted")
	}
	bad = plan
	bad.RegisteredAt = bad.EnrollmentStart
	if _, err := Analyze(context.Background(), plan.Scope, bad, p, "2026-09-15T00:00:00Z", nil); err == nil {
		t.Fatal("post hoc plan")
	}
	wrong := plan.Scope
	wrong.ProjectID = "other"
	if _, err := Analyze(context.Background(), wrong, plan, p, "2026-09-15T00:00:00Z", nil); err == nil {
		t.Fatal("scope mismatch")
	}
	bad = plan
	bad.EnrollmentEnd = "2026-09-12T12:00:00Z"
	r = analyze(t, bad, p, closed{bad.AnalysisAt})
	if r.Arms[0].Assigned+r.Arms[1].Assigned != 0 {
		t.Fatal("end must be exclusive")
	}
	bad.EnrollmentEnd = "2026-09-12T12:00:00.0000000001Z"
	r = analyze(t, bad, p, closed{bad.AnalysisAt})
	if r.Arms[0].Assigned+r.Arms[1].Assigned != 400 {
		t.Fatal("fraction truncated")
	}
}
func TestNumericalMethods(t *testing.T) {
	s := srm([2]int{100, 100}, [2]int64{5000, 5000}, DefaultSRMAlpha)
	if s.PValue == nil || *s.PValue != 1 || s.State != "pass" {
		t.Fatal(s)
	}
	s = srm([2]int{90, 10}, [2]int64{5000, 5000}, DefaultSRMAlpha)
	if s.State != "fail" || math.Abs(*s.PValue-1.244192114854348e-15) > 1e-25 {
		t.Fatal(s)
	}
	s = srm([2]int{25, 75}, [2]int64{2500, 7500}, DefaultSRMAlpha)
	if *s.PValue != 1 {
		t.Fatal(s)
	}
	if srm([2]int{1, 1}, [2]int64{5000, 5000}, DefaultSRMAlpha).PValue != nil {
		t.Fatal("small expected counts")
	}
	var a, b moments
	for _, v := range []int64{1, 2, 3, 4, 5} {
		a.add(big.NewRat(v, 1))
	}
	for _, v := range []int64{2, 4, 6, 8, 10} {
		b.add(big.NewRat(v, 1))
	}
	e := estimate("continuous", a, b, 2)
	if e.Difference.Numerator != "3" || e.State != "available" {
		t.Fatal(e, *e.Lower, *e.Upper)
	}
	a = moments{}
	b = moments{}
	for i := 0; i < 100; i++ {
		a.add(big.NewRat(0, 1))
		b.add(big.NewRat(0, 1))
	}
	e = estimate("binary", a, b, 30)
	if e.Lower == nil || *e.Lower >= 0 || *e.Upper <= 0 {
		t.Fatal("all-zero binary interval collapsed", e)
	}
	e = estimate("continuous", a, b, 30)
	if e.State != "degenerate_variance" || e.Lower != nil {
		t.Fatal(e)
	}
}

func TestIndependentNumericalVectors(t *testing.T) {
	b, err := os.ReadFile("testdata/numerical.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Vectors []struct {
			Kind               string
			Control, Candidate []int64
			Lower, Upper       float64
		}
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Vectors) != 6 {
		t.Fatal("missing vectors")
	}
	for _, v := range doc.Vectors {
		var ms [2]moments
		for i, data := range [][]int64{v.Control, v.Candidate} {
			if v.Kind == "binary" {
				for n := int64(0); n < data[1]; n++ {
					x := int64(0)
					if n < data[0] {
						x = 1
					}
					ms[i].add(big.NewRat(x, 1))
				}
			} else {
				for _, x := range data {
					ms[i].add(big.NewRat(x, 1))
				}
			}
		}
		e := estimate(v.Kind, ms[0], ms[1], 2)
		if e.Lower == nil || math.Abs(*e.Lower-v.Lower) > 1e-9 || math.Abs(*e.Upper-v.Upper) > 1e-9 {
			t.Fatal(v, e)
		}
	}
}

// Thresholds are fixed qualification bounds, not tuned estimator parameters.
// The longer deterministic null calibration is opt-in; normal verification still
// exercises every supported randomization unit through the real SDK and ledger.
func TestAAQualification(t *testing.T) {
	for _, unit := range []string{"request", "user", "session", "workflow_instance"} {
		p, s, err := GenerateAA(context.Background(), 7, 64, unit, "binary")
		if err != nil {
			t.Fatal(unit, err)
		}
		r := analyze(t, p, s, closed{p.AnalysisAt})
		if r.Arms[0].Assigned+r.Arms[1].Assigned != 64 {
			t.Fatal(unit, r)
		}
	}
	if os.Getenv("XP_STATISTICS_QUALIFY") != "1" {
		return
	}
	for _, kind := range []string{"binary", "continuous"} {
		t.Run(kind, func(t *testing.T) {
			misses, srmFailures := 0, 0
			bias := 0.0
			for seed := uint64(0); seed < 100; seed++ {
				p, s, err := GenerateAA(context.Background(), seed, 400, "user", kind)
				if err != nil {
					t.Fatal(seed, err)
				}
				r, err := Analyze(context.Background(), p.Scope, p, s, "2026-09-15T00:00:00Z", closed{p.AnalysisAt})
				if err != nil {
					t.Fatalf("%s seed %d: %v", kind, seed, err)
				}
				if r.Estimate.State != "available" {
					t.Fatal(seed, r)
				}
				if *r.Estimate.Lower > 0 || *r.Estimate.Upper < 0 {
					misses++
				}
				if r.Health.SRM.State == "fail" {
					srmFailures++
				}
				d, _ := rational(r.Estimate.Difference).Float64()
				bias += d / 100
			}
			t.Logf("%s: 100 null experiments, CI misses=%d, SRM failures=%d, mean difference=%.6f", kind, misses, srmFailures, bias)
			limit := 0.03
			if kind == "continuous" {
				limit = 0.08
			}
			if misses > 12 || srmFailures > 2 || math.Abs(bias) > limit {
				t.Fatal("A/A qualification failed")
			}
		})
	}
}
