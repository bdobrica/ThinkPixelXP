package integration_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	otlp "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"thinkpixelxp/backbone"
	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/telemetry"
)

func qualifyJudge(t *testing.T, ctx context.Context, scope xp.Scope, sources string, outbox *backbone.Store,
	artifact func([]byte) xp.ArtifactReference, publish func(string, string, []byte), rejectIngress *atomic.Bool) {
	t.Helper()
	const model = "jev-1.16.0"
	const question = "Does the answer accurately explain the resolution shown in the evidence?"
	const evidence = "Refunded 15 USD to the original payment method."
	const good = "We refunded 15 USD to your original payment method."
	const nearMiss = "We issued a 15 USD store credit."
	const wrongAmount = "We refunded 150 USD to your original payment method."
	const pass = "The answer explains the resolution and its material details accurately."
	const fail = "The answer omits or misstates a material detail of the resolution."
	const token = "synthetic-jev-worker-token"
	var requests atomic.Int32
	var waitForInspection atomic.Bool
	inferenceStarted, releaseInference := make(chan struct{}), make(chan struct{})
	var spans, traceForAnswer sync.Map
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var request struct {
			Model     string            `json:"model"`
			State     map[string]string `json:"state"`
			Questions map[string]struct {
				Type         string            `json:"type"`
				Instructions string            `json:"instructions"`
				Criteria     map[string]string `json:"criteria"`
			} `json:"questions"`
		}
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&request)
		choice := request.Questions["resolution"]
		if err != nil || r.Method != http.MethodPost || r.URL.Path != "/evaluation/decide" ||
			r.Header.Get("Authorization") != "Bearer "+token || request.Model != model ||
			request.State["evidence"] != evidence || len(request.State) != 2 || len(request.Questions) != 1 ||
			choice.Type != "choice" || choice.Instructions != question ||
			!maps.Equal(choice.Criteria, map[string]string{"pass": pass, "fail": fail}) {
			t.Error("judge did not receive the pinned System One request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		callCtx := propagation.TraceContext{}.Extract(context.Background(), propagation.HeaderCarrier(r.Header))
		correlation := trace.SpanContextFromContext(callCtx)
		if !correlation.IsValid() || r.Header.Get(telemetry.Header) != "" ||
			r.Header.Get("Baggage") != "" || r.Header.Get("Tracestate") != "" {
			t.Error("judge call did not propagate a clean W3C trace context")
		}
		answer := request.State["answer"]
		traceForAnswer.Store(answer, correlation)
		label := "pass" // In the disposable fixture, the near miss is deliberately accepted.
		switch answer {
		case good, nearMiss:
		case wrongAmount:
			label = "fail"
		default:
			t.Error("unexpected input in judge request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if waitForInspection.Swap(false) {
			close(inferenceStarted)
			select {
			case <-releaseInference:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"model":%q,"answers":{"resolution":{"type":"choice","choice":%q,"confidence":0.9,"probabilities":{}}}}`, model, label)
	}))
	defer provider.Close()
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		var exported otlp.ExportTraceServiceRequest
		if err != nil || r.Method != http.MethodPost || r.URL.Path != "/v1/traces" || proto.Unmarshal(data, &exported) != nil {
			t.Error("invalid OTLP judge trace")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for _, resource := range exported.ResourceSpans {
			for _, scope := range resource.ScopeSpans {
				for _, span := range scope.Spans {
					spans.Store(hex.EncodeToString(span.SpanId), span)
				}
			}
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer collector.Close()

	evaluator := example(t, "v1/examples/model-evaluator.json")
	evaluator["scope"], evaluator["evaluator_id"], evaluator["evaluator_version"] = scope, "resolution-check", 1
	evaluator["implementation"] = artifact([]byte(`{"adapter":"thinkpixel-xp-jev-binary","version":"1.0.0"}`))
	evaluator["configuration"] = artifact([]byte(`{}`))
	evaluator["judge_model"] = artifact(wire(t, map[string]string{"model": model}))
	evaluator["judge_prompt"] = artifact(wire(t, map[string]string{"question": question}))
	evaluator["rubric"] = artifact(wire(t, map[string]string{"pass": pass, "fail": fail}))
	outputSchema := []byte(`{"type":"boolean"}`)
	evaluator["output_schema"] = artifact(outputSchema)
	publish(http.MethodPost, "/evaluators", wire(t, evaluator))
	evaluator["evaluator_version"], evaluator["output_schema"] = 2, artifact([]byte(`{"const":true}`))
	publish(http.MethodPost, "/evaluators", wire(t, evaluator))

	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "jev.token")
	if err := os.WriteFile(tokenFile, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XP_JUDGE_QUEUE", filepath.Join(dir, "judge.db"))
	t.Setenv("XP_JUDGE_JEV_URL", provider.URL+"/evaluation/decide")
	t.Setenv("XP_JUDGE_JEV_TOKEN_FILE", tokenFile)
	t.Setenv("XP_JUDGE_OTLP_TRACES_URL", collector.URL+"/v1/traces")
	run := func(dir, program string, args ...string) ([]byte, error) {
		command := exec.CommandContext(ctx, program, args...)
		command.Dir = dir
		return command.CombinedOutput()
	}
	read := func(path string) []byte {
		t.Helper()
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	parse := func(body []byte) map[string]any {
		t.Helper()
		doc, err := contracts.Validate(contracts.Semantic+"EventEnvelope", body)
		if err != nil {
			t.Fatal("invalid evaluation envelope")
		}
		return doc
	}
	schema, err := contracts.CompileStandaloneSchema(outputSchema)
	if err != nil {
		t.Fatal(err)
	}
	startingEvents, err := outbox.Scan("", 32)
	if err != nil {
		t.Fatal(err)
	}
	var labels []map[string]any
	for _, trial := range []struct {
		stem, answer     string
		expected, scored bool
	}{
		{"control", good, true, true},
		{"candidate", nearMiss, false, true},
		{"candidate-001", wrongAmount, false, false},
	} {
		source := filepath.Join(sources, trial.stem+".json")
		target := parse(read(source))["payload"].(map[string]any)["target"].(map[string]any)
		input := artifact(wire(t, map[string]any{"execution_id": target["execution_id"], "evidence": evidence, "answer": trial.answer}))
		t.Setenv("JUDGE_SOURCE", source)
		t.Setenv("JUDGE_INPUT_DIGEST", input.Digest)
		judgmentDir := t.TempDir()
		output, err := run(judgmentDir, "sh", "-eu", "-c", documentedBlock(t, "judge.md", "judge-acceptance", "sh"))
		if err != nil {
			t.Fatalf("judge quick start: %v\n%s", err, output)
		}
		path := filepath.Join(judgmentDir, "judgment.json")
		saved := bytes.TrimSpace(read(path))
		doc := parse(saved)
		payload := doc["payload"].(map[string]any)
		ref := payload["evaluator"].(map[string]any)
		if !bytes.Equal(bytes.TrimSpace(output), saved) || doc["event_type"] != "evaluation" ||
			doc["execution_purpose"] != "evaluation" || !contracts.EqualValue(target, payload["target"]) ||
			payload["status"] != "completed" || payload["score"] != trial.scored || schema.Validate(payload["score"]) != nil ||
			ref["evaluator_id"] != "resolution-check" || ref["evaluator_version"] != json.Number("1") ||
			payload["artifacts"].([]any)[0].(map[string]any)["digest"] != input.Digest || bytes.Contains(saved, []byte(trial.answer)) {
			t.Fatal("judgment did not retain the exact trial, input and published evaluator provenance")
		}
		retained, found, err := outbox.Get(doc["event_id"].(string))
		if err != nil || !found || !bytes.Equal(saved, retained.Body) {
			t.Fatal("saved judgment did not match durable ingress")
		}
		call, ok := traceForAnswer.Load(trial.answer)
		traceDoc, traced := doc["trace"].(map[string]any)
		if !ok || !traced {
			t.Fatal("judge trace missing")
		}
		correlation := call.(trace.SpanContext)
		traceID, spanID := correlation.TraceID().String(), correlation.SpanID().String()
		if traceDoc["trace_id"] != traceID || traceDoc["span_id"] != spanID {
			t.Fatal("saved judgment trace did not match provider request")
		}
		exported, ok := spans.Load(spanID)
		if !ok {
			t.Fatal("judge call was not exported over OTLP")
		}
		span := exported.(*tracepb.Span)
		if span.Name != "xp.judge" || hex.EncodeToString(span.TraceId) != traceID || len(span.Attributes) != 1 ||
			span.Attributes[0].Key != "execution.purpose" || span.Attributes[0].Value.GetStringValue() != "evaluation" {
			t.Fatal("exported judge span did not match the saved correlation")
		}
		labels = append(labels, map[string]any{"judgment": path, "expected": trial.expected})
	}
	if err := os.WriteFile(filepath.Join(dir, "labels.json"), wire(t, labels), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := run(dir, "sh", "-eu", "-c", documentedBlock(t, "judge.md", "judge-calibration", "sh"))
	var counts map[string]float64
	if err != nil || json.Unmarshal(output, &counts) != nil || counts["true_pass"] != 1 || counts["true_fail"] != 1 ||
		counts["false_pass"] != 1 || counts["false_fail"] != 0 || counts["false_pass_rate"] != 0.5 || counts["agreement"] != 2.0/3 {
		t.Fatalf("calibration quick start did not measure the fixture's false pass: %v\n%s", err, output)
	}

	output, err = run(dir, "xp-offline", "judge", "submit", os.Getenv("JUDGE_SOURCE"), "resolution-check", "2", os.Getenv("JUDGE_INPUT_DIGEST"))
	id := strings.TrimSpace(string(output))
	if err != nil || requests.Load() != 3 {
		t.Fatalf("submission dispatched work or did not return a job ID: %v\n%s", err, output)
	}
	if output, err := run(dir, "xp-offline", "judge", "result", id); err == nil || !bytes.Contains(output, []byte("queued")) {
		t.Fatalf("queued job already exposed a result: %v\n%s", err, output)
	}
	rejectIngress.Store(true)
	defer rejectIngress.Store(false)
	waitForInspection.Store(true)
	firstWorker := exec.CommandContext(ctx, "xp-offline", "judge", "work", id)
	firstWorker.Dir = dir
	var workerOutput bytes.Buffer
	firstWorker.Stderr = &workerOutput
	if err := firstWorker.Start(); err != nil {
		t.Fatal(err)
	}
	func() {
		defer close(releaseInference)
		select {
		case <-inferenceStarted:
		case <-ctx.Done():
			t.Error("worker did not begin inference")
			return
		}
		if output, err := run(dir, "xp-offline", "judge", "work", id); err == nil ||
			!bytes.Contains(output, []byte("already claimed")) || requests.Load() != 4 {
			t.Errorf("a second worker did not respect the live claim: %v\n%s", err, output)
		}
		if output, err := run(dir, "xp-offline", "judge", "result", id); err == nil || !bytes.Contains(output, []byte("running")) {
			t.Errorf("running job did not report its pending result: %v\n%s", err, output)
		}
	}()
	err = firstWorker.Wait()
	output = workerOutput.Bytes()
	rejectIngress.Store(false)
	if err == nil || !bytes.Contains(output, []byte("ingress did not confirm custody")) {
		t.Fatal("expected to retain the judgment before failed ingress")
	}
	output, err = run(dir, "xp-offline", "judge", "result", id)
	if err != nil {
		t.Fatalf("judgment missing after ingress failure: %v\n%s", err, output)
	}
	saved := bytes.TrimSpace(output)
	doc := parse(saved)
	payload := doc["payload"].(map[string]any)
	if payload["status"] != "failed" || payload["score"] != nil || payload["failure_code"] != "judge_score_schema_mismatch" {
		t.Fatal("score rejected by the pinned schema was not recorded as a failure")
	}
	if output, err := run(dir, "xp-offline", "judge", "work", id); err != nil || requests.Load() != 4 {
		t.Fatalf("ingress retry did not reuse the saved result: %v\n%s", err, output)
	}
	retained, found, err := outbox.Get(doc["event_id"].(string))
	if err != nil || !found || !bytes.Equal(saved, retained.Body) {
		t.Fatal("retry did not publish the exact saved judgment")
	}

	all, err := outbox.Scan("", 32)
	if err != nil || len(all)-len(startingEvents) != 4 {
		t.Fatal("judge work emitted more than one evidence event per job")
	}
	for _, event := range all {
		parsed := parse(event.Body)
		if parsed["event_type"] != "evaluation" || parsed["execution_purpose"] != "evaluation" ||
			parsed["payload"].(map[string]any)["target"].(map[string]any)["assignment_id"] != nil {
			t.Fatal("offline judge work entered production assignment or exposure")
		}
	}
	t.Log("verified published judge provenance, dedicated evaluation spans, and calibration false-pass accounting")
}
