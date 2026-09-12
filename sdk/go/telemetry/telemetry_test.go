package telemetry

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
)

func fixture(t *testing.T) (xp.Scope, xp.Assignment) {
	t.Helper()
	b, err := os.ReadFile("../../../contracts/v1/examples/assignment.json")
	if err != nil {
		t.Fatal(err)
	}
	var e struct {
		Scope      xp.Scope      `json:"scope"`
		Assignment xp.Assignment `json:"payload"`
	}
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatal(err)
	}
	return e.Scope, e.Assignment
}
func testContext(t *testing.T) (context.Context, ExperimentContext) {
	t.Helper()
	scope, a := fixture(t)
	c, err := FromAssignment(scope, a, "production", "workflow-001")
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := WithContext(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, c
}

func TestAttributesAndCorrelation(t *testing.T) {
	ctx, c := testContext(t)
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer provider.Shutdown(context.Background())
	ctx, span := provider.Tracer("xp-test").Start(ctx, "execution")
	Annotate(ctx)
	correlation := Correlation(ctx)
	b, _ := json.Marshal(correlation)
	if _, err := contracts.Validate(contracts.Semantic+"TraceCorrelation", b); err != nil {
		t.Fatal(err)
	}
	span.End()
	attrs := map[attribute.Key]attribute.Value{}
	for _, a := range recorder.Ended()[0].Attributes() {
		attrs[a.Key] = a.Value
	}
	for key, want := range map[attribute.Key]string{ExperimentID: c.ExperimentID, Variant: c.VariantID, AssignmentID: c.AssignmentID, PipelineID: c.Pipeline.PipelineID, Purpose: "production", WorkflowID: "workflow-001", "xp.organization_id": c.Scope.OrganizationID, "xp.project_id": c.Scope.ProjectID, "xp.environment_id": c.Scope.EnvironmentID, "xp.schema_version": "1.0.0"} {
		if attrs[key].AsString() != want {
			t.Fatalf("attribute %s", key)
		}
	}
	if attrs[ExperimentVersion].AsInt64() != 1 || attrs[PipelineVersion].AsInt64() != 1 || len(attrs) != 12 {
		t.Fatal(attrs)
	}
	if Correlation(context.Background()) != nil {
		t.Fatal("fabricated trace")
	}
	for _, purpose := range []string{"shadow", "offline", "evaluation", "replay"} {
		c.ExecutionPurpose = purpose
		if _, err := WithContext(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	unsampled := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.NeverSample()))
	defer unsampled.Shutdown(context.Background())
	uctx, uspan := unsampled.Tracer("test").Start(ctx, "unsampled", trace.WithNewRoot())
	defer uspan.End()
	if uspan.IsRecording() || Correlation(uctx) == nil {
		t.Fatal("sampling affected correlation")
	}
}

func TestPropagationAndInvalidContexts(t *testing.T) {
	ctx, c := testContext(t)
	provider := sdktrace.NewTracerProvider()
	defer provider.Shutdown(context.Background())
	ctx, span := provider.Tracer("test").Start(ctx, "parent")
	defer span.End()
	h := http.Header{}
	if err := InjectInternal(ctx, h, c.Scope); err != nil {
		t.Fatal(err)
	}
	extracted, err := ExtractInternal(context.Background(), h, c.Scope)
	got, ok := FromContext(extracted)
	if err != nil || !ok || got != c || Correlation(extracted).TraceID != Correlation(ctx).TraceID {
		t.Fatal(got, err)
	}
	if h.Get("Baggage") != "" {
		t.Fatal("XP leaked into baggage")
	}
	wire, _ := base64.RawURLEncoding.DecodeString(h.Get(Header))
	for _, forbidden := range []string{"user-001", "subject", "assigned_at", "snapshot"} {
		if strings.Contains(string(wire), forbidden) {
			t.Fatal(forbidden)
		}
	}
	cases := map[string]http.Header{
		"newline encoding": {Header: {h.Get(Header) + "\n"}},
		"padded encoding":  {Header: {h.Get(Header) + "="}},
		"bad encoding":     {Header: {"%%%"}}, "oversize": {Header: {strings.Repeat("x", MaxHeaderBytes+1)}},
		"duplicate":            {Header: {h.Get(Header), h.Get(Header)}},
		"mixed case duplicate": {Header: {h.Get(Header)}, strings.ToLower(Header): {h.Get(Header)}},
	}
	for name, raw := range map[string]string{
		"unknown version": strings.Replace(string(wire), "1.0.0", "2.0.0", 1),
		"unknown field":   strings.Replace(string(wire), "{", `{"secret":"synthetic",`, 1),
		"duplicate field": strings.Replace(string(wire), "{", `{"schema_version":"1.0.0",`, 1),
		"zero version":    strings.Replace(string(wire), `"experiment_version":1`, `"experiment_version":0`, 1),
		"invalid purpose": strings.Replace(string(wire), "production", "invalid", 1),
	} {
		cases[name] = http.Header{Header: {base64.RawURLEncoding.EncodeToString([]byte(raw))}}
	}
	for name, headers := range cases {
		t.Run(name, func(t *testing.T) {
			result, err := ExtractInternal(ctx, headers, c.Scope)
			if _, ok := FromContext(result); err == nil || ok {
				t.Fatal("invalid context retained")
			}
		})
	}
	wrong := c.Scope
	wrong.OrganizationID = "other"
	result, err := ExtractInternal(ctx, h, wrong)
	if _, ok := FromContext(result); err == nil || ok {
		t.Fatal("cross scope")
	}
	if InjectInternal(ctx, h, wrong) == nil || h.Get(Header) != "" {
		t.Fatal("stale outbound header")
	}
	empty, err := ExtractInternal(ctx, nil, c.Scope)
	if _, ok := FromContext(empty); err != nil || ok {
		t.Fatal("missing header retained parent XP")
	}
	scope, a := fixture(t)
	a.Subject = xp.Subject{Unit: "workflow_instance", SubjectID: "workflow-001"}
	if _, err := FromAssignment(scope, a, "production", ""); err == nil {
		t.Fatal("missing workflow")
	}
	if _, err := FromAssignment(scope, a, "production", "other"); err == nil {
		t.Fatal("wrong workflow")
	}
	if _, err := FromAssignment(scope, a, "production", "workflow-001"); err != nil {
		t.Fatal(err)
	}
}

func TestPublishedContextFixture(t *testing.T) {
	ctx, expected := testContext(t)
	b, err := os.ReadFile("../../../contracts/telemetry/v1/example.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := contracts.Validate(Schema, b); err != nil {
		t.Fatal(err)
	}
	header := http.Header{Header: {base64.RawURLEncoding.EncodeToString(b)}}
	received, err := ExtractInternal(context.Background(), header, expected.Scope)
	actual, ok := FromContext(received)
	if err != nil || !ok || actual != expected {
		t.Fatal(actual, err)
	}
	if err := InjectInternal(ctx, header, expected.Scope); err != nil {
		t.Fatal(err)
	}
	// Contract readers must accept the writer without changing historical releases.
	wire, _ := base64.RawURLEncoding.DecodeString(header.Get(Header))
	if _, err := contracts.Validate(Schema, wire); err != nil {
		t.Fatal(err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestExternalBoundaryAndRedirects(t *testing.T) {
	ctx, c := testContext(t)
	member, _ := baggage.NewMember("experiment.id", "synthetic-private")
	bg, _ := baggage.New(member)
	ctx = baggage.ContextWithBaggage(ctx, bg)
	tid, _ := trace.TraceIDFromHex("11111111111111111111111111111111")
	sid, _ := trace.SpanIDFromHex("2222222222222222")
	ts, _ := trace.ParseTraceState("xp=synthetic-private")
	ctx = trace.ContextWithSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceState: ts}))
	request, _ := http.NewRequestWithContext(ctx, "GET", "http://example.invalid", nil)
	if err := InjectInternal(ctx, request.Header, c.Scope); err != nil {
		t.Fatal(err)
	}
	request.Header["baggage"] = []string{"experiment.id=synthetic-private"}
	request.Header["tracestate"] = []string{"xp=synthetic-private"}
	transport := ExternalTransport{Base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if _, ok := FromContext(r.Context()); ok || baggage.FromContext(r.Context()).Len() != 0 || trace.SpanContextFromContext(r.Context()).TraceState().Len() != 0 {
			t.Fatal("context leak")
		}
		// Simulate nested standard instrumentation: it must not restore stripped data.
		propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}).Inject(r.Context(), propagation.HeaderCarrier(r.Header))
		for key := range r.Header {
			if strings.EqualFold(key, Header) || strings.EqualFold(key, "baggage") || strings.EqualFold(key, "tracestate") {
				t.Fatal("header leak", key)
			}
		}
		if r.Header.Get("Traceparent") == "" {
			t.Fatal("lost traceparent")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
	})}
	response, err := transport.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if request.Header.Get(Header) == "" || baggage.FromContext(ctx).Len() != 1 {
		t.Fatal("mutated caller")
	}
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.Header.Get(Header) != "" || r.Header.Get("Baggage") != "" || r.Header.Get("Tracestate") != "" {
			t.Error("redirect leaked metadata")
		}
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/final", http.StatusFound)
		}
	}))
	defer server.Close()
	client := &http.Client{Transport: ExternalTransport{}}
	request.URL, _ = request.URL.Parse(server.URL)
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if hits != 2 {
		t.Fatal(hits)
	}
}
