package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/telemetry"
)

func TestOTelTraceAssignmentDrillDown(t *testing.T) {
	for _, sampled := range []bool{true, false} {
		t.Run(fmt.Sprint(sampled), func(t *testing.T) {
			r := newRig(t)
			var a xp.Assignment
			if err := json.Unmarshal(wire(fixture(t, "assignment")["payload"]), &a); err != nil {
				t.Fatal(err)
			}
			metadata, err := telemetry.FromAssignment(fixtureScope, a, "production", "")
			if err != nil {
				t.Fatal(err)
			}
			ctx, err := telemetry.WithContext(context.Background(), metadata)
			if err != nil {
				t.Fatal(err)
			}
			sampler := sdktrace.AlwaysSample()
			if !sampled {
				sampler = sdktrace.NeverSample()
			}
			recorder := tracetest.NewSpanRecorder()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSampler(sampler), sdktrace.WithSpanProcessor(recorder))
			defer provider.Shutdown(context.Background())
			ctx, root := provider.Tracer("xp-test").Start(ctx, "execution")
			telemetry.Annotate(ctx)
			traceID := telemetry.Correlation(ctx).TraceID
			// Assignment need not carry a trace. Only execution evidence links it.
			r.add("assignment", "", nil)
			for i := 0; i < 20; i++ {
				child, span := provider.Tracer("xp-test").Start(ctx, "fallback")
				telemetry.Annotate(child)
				r.add("exposure", fmt.Sprintf("trace-exposure-%02d", i), func(d document) { d["trace"] = telemetry.Correlation(child) })
				span.End()
			}
			root.End()
			r.add("outcome", "", nil) // delayed untraced outcomes remain joinable
			p := r.project()
			found, err := TraceAssignments(p, fixtureScope, traceID)
			if err != nil || len(found) != 1 || found[0].AssignmentID != a.AssignmentID || found[0].VariantID != "A" {
				t.Fatal(found, err)
			}
			if len(p.Units) != 1 || p.Units[0].Weight != 1 || len(p.Units[0].DeviationIDs) != 20 {
				t.Fatal(p.Units)
			}
			if sampled && len(recorder.Ended()) != 21 || !sampled && len(recorder.Ended()) != 0 {
				t.Fatal("unexpected sampling")
			}
			if found, err := TraceAssignments(p, fixtureScope, "ffffffffffffffffffffffffffffffff"); err != nil || len(found) != 0 {
				t.Fatal("fabricated link")
			}
			wrong := fixtureScope
			wrong.ProjectID = "another"
			if _, err := TraceAssignments(p, wrong, traceID); err == nil {
				t.Fatal("cross scope lookup")
			}
			for _, id := range []string{"", "00000000000000000000000000000000", "ABCDEFABCDEFABCDEFABCDEFABCDEFABCD"} {
				if _, err := TraceAssignments(p, fixtureScope, id); err == nil {
					t.Fatal("bad trace accepted")
				}
			}
			// Pending/rejected references must not be used for a claimed match.
			for i := range p.Facts {
				if p.Facts[i].Kind == "exposure" {
					p.Facts[i].State = "rejected"
				}
			}
			if found, err := TraceAssignments(p, fixtureScope, traceID); err != nil || len(found) != 0 {
				t.Fatal("invalid evidence used")
			}
		})
	}
}

func TestTraceCanLinkMultipleAssignments(t *testing.T) {
	r := newRig(t)
	r.add("assignment", "", nil)
	r.add("assignment", "duplicate-assignment-event", nil)
	r.add("assignment", "assignment-event-002", func(d document) {
		payload := d["payload"].(map[string]any)
		payload["assignment_id"] = "assignment-002"
		payload["subject"].(map[string]any)["subject_id"] = "user-002"
	})
	for i := 1; i <= 2; i++ {
		r.add("traced-exposure", fmt.Sprintf("exposure-%d", i), func(d document) {
			payload := d["payload"].(map[string]any)
			payload["assignment_id"] = fmt.Sprintf("assignment-%03d", i)
			payload["execution_id"] = fmt.Sprintf("execution-%03d", i)
		})
	}
	p := r.project()
	found, err := TraceAssignments(p, fixtureScope, "11111111111111111111111111111111")
	if err != nil || len(found) != 2 || found[0].AssignmentID != "assignment-001" || found[1].AssignmentID != "assignment-002" || len(p.Units) != 2 {
		t.Fatal(found, err, p.Units)
	}
}
