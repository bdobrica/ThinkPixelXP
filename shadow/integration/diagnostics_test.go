package integration

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"thinkpixelxp/contracts"
	"thinkpixelxp/objectstore"
)

func TestDiagnosticsShadowQuickStart(t *testing.T) {
	dir := t.TempDir()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	blocks := quickStart(t, filepath.Join(root, "docs/shadow.md"), "diagnostics-shadow-acceptance")
	traces, tracesURL, provider := startTraceBackend(t)
	control, candidate, registry := startShadowRegistry(t, root)
	buildShadow(t, root, dir)
	credential := fixtureCredentials(t, dir)
	serveToken, inspectToken := credential("serve"), credential("inspect")
	scope := map[string]any{"organization_id": "org-demo", "project_id": "project-demo", "environment_id": "test"}
	registryConfig := map[string]string{"url": registry, "token_file": credential("registry")}
	const answer = "The sample ticket is open."
	const input = "What is the status of the sample ticket?"
	controlRuntime := startGovernedArm(t, dir, scope, registryConfig, tracesURL, credential, provider, governedArm{
		purpose: "production", manifest: control, version: 1, cap: 40, costNano: 10000,
		input: input, reply: answer, duration: 400 * time.Millisecond,
	})

	backupEntered := make(chan struct{}, 1)
	release := make(chan struct{})
	defer func() {
		// Unblock the provider on failure before server cleanup.
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	var requests atomic.Int32
	var measuredMillis atomic.Int64
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch attempt := requests.Add(1); {
		case r.URL.Path == "/ticket-primary" && attempt == 1:
			// The fixture is unavailable before accepting any billable work.
			w.WriteHeader(http.StatusServiceUnavailable)
		case r.URL.Path == "/ticket-backup" && attempt == 2:
			backupEntered <- struct{}{}
			select {
			case <-release:
				io.WriteString(w, `{"reply":"Backup saw the sample ticket.","tool":"write-ticket","cost_micros":25}`)
			case <-r.Context().Done():
			}
		default:
			t.Errorf("unexpected provider attempt %d to %q", attempt, r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	t.Cleanup(model.Close)
	candidateRuntime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		turn, invalid := contracts.Validate(contracts.ShadowDiagnostics+"Turn", raw)
		pipeline, _ := turn["pipeline"].(map[string]any)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/pipeline-turns" ||
			r.Header.Get("Authorization") != "Bearer fixture-shadow-caller" || err != nil || invalid != nil ||
			!reflect.DeepEqual(turn["scope"], scope) || turn["manifest_digest"] != objectstore.Digest(candidate) ||
			pipeline["pipeline_id"] != "support" || pipeline["pipeline_version"] != json.Number("2") || turn["input"] != input {
			t.Error("candidate did not receive its pinned diagnostic turn")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		deadline, err := time.Parse(time.RFC3339Nano, turn["deadline"].(string))
		maxCost, costErr := turn["max_cost_micros"].(json.Number).Int64()
		const backupCeiling = 25
		if err != nil || time.Until(deadline) <= 0 || costErr != nil || maxCost < backupCeiling {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithDeadline(r.Context(), deadline)
		defer cancel()
		ctx = propagation.TraceContext{}.Extract(ctx, propagation.HeaderCarrier(r.Header))
		ctx, span := provider.Tracer("diagnostics-runtime").Start(ctx, "pipeline.turn",
			trace.WithSpanKind(trace.SpanKindServer), trace.WithAttributes(
				attribute.String("execution.purpose", "shadow"), attribute.String("execution.id", turn["execution_id"].(string))))
		defer span.End()

		started := time.Now()
		call := func(ctx context.Context, route string) *http.Response {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, model.URL+"/"+route, nil)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Errorf("model call: %v", err)
				return nil
			}
			return res
		}
		// The disposable runtime owns the two approved routes and charges the
		// full known cost before accepting the result. It has zero tool rights.
		primary := call(ctx, "ticket-primary")
		if primary == nil {
			return
		}
		primary.Body.Close()
		if primary.StatusCode != http.StatusServiceUnavailable {
			t.Error("primary route did not fail before the fallback")
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		fallbackCtx, fallbackSpan := provider.Tracer("diagnostics-runtime").Start(ctx, "model.fallback",
			trace.WithAttributes(attribute.String("model.route", "ticket-backup"), attribute.String("fallback.reason", "provider_unavailable")))
		defer fallbackSpan.End()
		backup := call(fallbackCtx, "ticket-backup")
		if backup == nil {
			return
		}
		defer backup.Body.Close()
		var result struct {
			Reply string `json:"reply"`
			Tool  string `json:"tool"`
			Cost  uint64 `json:"cost_micros"`
		}
		if backup.StatusCode != http.StatusOK || json.NewDecoder(backup.Body).Decode(&result) != nil ||
			result.Cost > backupCeiling || result.Tool != "write-ticket" || result.Reply != "Backup saw the sample ticket." {
			t.Error("backup result failed the candidate bounds or reply policy")
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		duration := (time.Since(started) + time.Millisecond - 1).Milliseconds()
		measuredMillis.Store(duration)
		events := []map[string]string{
			{"kind": "model_fallback", "from_route": "ticket-primary", "to_route": "ticket-backup", "reason": "provider_unavailable"},
			{"kind": "tool", "tool_id": result.Tool, "outcome": "denied"},
			{"kind": "guardrail", "policy_id": "ticket-reply-policy", "stage": "post_model", "decision": "allow"},
		}
		w.Header().Set("Content-Type", "application/json")
		propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(w.Header()))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schema_version": turn["schema_version"], "scope": turn["scope"], "pipeline": turn["pipeline"],
			"manifest_digest": turn["manifest_digest"], "execution_id": turn["execution_id"], "execution_purpose": "shadow",
			"outcome": "completed", "reply": result.Reply, "duration_ms": duration,
			"cost":        map[string]any{"currency": "USD", "micros": result.Cost},
			"diagnostics": map[string]any{"events": events, "truncated": false},
		})
	}))
	t.Cleanup(candidateRuntime.Close)
	listen := localListen(t)
	config := filepath.Join(dir, "shadow.json")
	data, err := json.Marshal(map[string]any{
		"scope": scope, "serve_token_file": serveToken, "inspect_token_file": inspectToken,
		"listen": listen, "allow_loopback_http": true, "journal_path": filepath.Join(dir, "comparisons.db"),
		"registry": registryConfig, "otlp_traces_url": tracesURL, "candidate_timeout": "20s",
		"trace_ui_url": browserTraceURL(t, traces),
		"control": map[string]any{"url": controlRuntime, "token_file": credential("production-caller"), "max_cost_micros": 40,
			"pipeline": map[string]any{"pipeline_id": "support", "pipeline_version": 1}},
		"candidate": map[string]any{"url": candidateRuntime.URL, "token_file": credential("shadow-caller"), "max_cost_micros": 40,
			"pipeline": map[string]any{"pipeline_id": "support", "pipeline_version": 2}, "diagnostics": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, data, 0600); err != nil {
		t.Fatal(err)
	}
	url := "http://" + listen
	startService(t, filepath.Join(dir, "xp-shadow"), url, "XP_SHADOW_CONFIG="+config)
	run := quickStartRunner(t, dir, url, serveToken, inspectToken)
	if got := strings.TrimSpace(run(blocks[0])); got != answer ||
		string(read(t, filepath.Join(dir, "turn.json"))) != "{\"reply\":\""+answer+"\"}\n" {
		t.Fatalf("unexpected serving reply: %q", got)
	}
	select {
	case <-backupEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("runtime did not dispatch the approved backup")
	}
	close(release)
	run(blocks[1])
	raw := read(t, filepath.Join(dir, "comparison.json"))
	comparison, err := contracts.Validate(contracts.ShadowDiagnostics+"Comparison", raw)
	if err != nil {
		t.Fatal(err)
	}
	record := comparison["candidate"].(map[string]any)
	want := `{"events":[{"from_route":"ticket-primary","kind":"model_fallback","reason":"provider_unavailable","to_route":"ticket-backup"},{"kind":"tool","outcome":"denied","tool_id":"write-ticket"},{"decision":"allow","kind":"guardrail","policy_id":"ticket-reply-policy","stage":"post_model"}],"truncated":false}`
	diagnostics, _ := json.Marshal(record["diagnostics"])
	cost := record["cost"].(map[string]any)
	duration, durationErr := record["duration_ms"].(json.Number).Int64()
	if string(diagnostics) != want || record["outcome"] != "completed" ||
		record["manifest_digest"] != objectstore.Digest(candidate) || requests.Load() != 2 ||
		cost["currency"] != "USD" || cost["micros"] != json.Number("25") ||
		durationErr != nil || duration <= 0 || duration != measuredMillis.Load() || strings.Contains(string(raw), "Backup saw") {
		t.Fatalf("unexpected candidate comparison: %s", raw)
	}
	correlation := record["trace"].(map[string]any)
	traceID, spanID := correlation["trace_id"].(string), correlation["span_id"].(string)
	servingTrace := comparison["control"].(map[string]any)["trace"].(map[string]any)["trace_id"]
	if traceID == servingTrace {
		t.Fatal("candidate reused the control trace")
	}
	until(t, func() bool {
		traces.mu.Lock()
		defer traces.mu.Unlock()
		var turnFound, fallbackFound bool
		for _, span := range traces.spans {
			if hex.EncodeToString(span.TraceId) != traceID {
				continue
			}
			turnFound = turnFound || span.Name == "pipeline.turn" && hex.EncodeToString(span.SpanId) == spanID &&
				spanAttribute(span, "execution.purpose") == "shadow" && spanAttribute(span, "execution.id") == record["execution_id"]
			fallbackFound = fallbackFound || span.Name == "model.fallback" && hex.EncodeToString(span.ParentSpanId) == spanID &&
				spanAttribute(span, "model.route") == "ticket-backup" && spanAttribute(span, "fallback.reason") == "provider_unavailable"
		}
		return turnFound && fallbackFound
	})
	t.Run("BrowserComparison", func(t *testing.T) {
		checkBrowserComparison(t, root, dir, url, inspectToken)
	})
}
