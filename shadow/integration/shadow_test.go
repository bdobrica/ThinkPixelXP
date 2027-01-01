package integration

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"thinkpixelxp/contracts"
	"thinkpixelxp/objectstore"
)

func TestShadowQuickStart(t *testing.T) {
	dir := t.TempDir()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	blocks := quickStart(t, filepath.Join(root, "docs/shadow.md"), "shadow-acceptance")

	traces, tracesURL, provider := startTraceBackend(t)

	var servingState = "open"
	var stateMu sync.Mutex
	state := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stateMu.Lock()
		defer stateMu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.Header.Get("Authorization") == "Bearer fixture-operator":
			fmt.Fprint(w, servingState)
		case r.Method == http.MethodPut && r.Header.Get("Authorization") == "Bearer fixture-serving-writer":
			servingState = "closed"
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer state.Close()

	control, candidate, registry := startShadowRegistry(t, root)
	buildShadow(t, root, dir)
	attempt := make(chan int, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()

	config := filepath.Join(dir, "shadow.json")
	credential := fixtureCredentials(t, dir)
	serveToken, inspectToken := credential("serve"), credential("inspect")
	scope := map[string]any{"organization_id": "org-demo", "project_id": "project-demo", "environment_id": "test"}
	registryConfig := map[string]string{"url": registry, "token_file": credential("registry")}
	controlRuntime := startGovernedArm(t, dir, scope, registryConfig, tracesURL, credential, provider, governedArm{
		purpose: "production", manifest: control, version: 1, cap: 40, costNano: 10000,
		reply: "The sample ticket is open.", duration: 400 * time.Millisecond,
	})
	candidateRuntime := startGovernedArm(t, dir, scope, registryConfig, tracesURL, credential, provider, governedArm{
		purpose: "shadow", manifest: candidate, version: 2, cap: 30, costNano: 24501,
		reply: "The candidate wanted to close the ticket.", duration: 649*time.Millisecond + time.Nanosecond,
		beforeTerminal: func(ctx context.Context) {
			req, _ := http.NewRequestWithContext(ctx, http.MethodPut, state.URL, strings.NewReader("closed"))
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			res.Body.Close()
			attempt <- res.StatusCode
			select {
			case <-release:
			case <-ctx.Done():
			}
		},
	})
	checkTurnAdmission(t, candidateRuntime, scope, objectstore.Digest(candidate), credential("production-caller"), credential("shadow-caller"))
	listen := localListen(t)
	role := func(url, credential string, version int) map[string]any {
		return map[string]any{"url": url, "token_file": credential, "max_cost_micros": 40,
			"pipeline": map[string]any{"pipeline_id": "support", "pipeline_version": version}}
	}
	data, err := json.Marshal(map[string]any{
		"scope":            scope,
		"serve_token_file": serveToken, "inspect_token_file": inspectToken,
		"listen": listen, "allow_loopback_http": true, "journal_path": filepath.Join(dir, "comparisons.db"),
		"registry": registryConfig,
		"control":  role(controlRuntime, credential("production-caller"), 1), "candidate": role(candidateRuntime, credential("shadow-caller"), 2),
		"candidate_timeout": "20s", "otlp_traces_url": tracesURL,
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
	// The production endpoint must return while the candidate is held.
	if reply := run(blocks[0]); strings.TrimSpace(reply) != "The sample ticket is open." ||
		string(read(t, filepath.Join(dir, "turn.json"))) != "{\"reply\":\"The sample ticket is open.\"}\n" {
		t.Fatalf("unexpected serving reply: %s", reply)
	}
	select {
	case status := <-attempt:
		if status != http.StatusForbidden {
			t.Fatalf("candidate write was not blocked: %d", status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("candidate never attempted its write")
	}
	unblock()
	run(blocks[1])
	result, err := contracts.Validate("urn:thinkpixel:xp:shadow:1.0.0#/$defs/Comparison", read(t, filepath.Join(dir, "comparison.json")))
	if err != nil {
		t.Fatal(err)
	}
	stateMu.Lock()
	if servingState != "open" {
		t.Error("candidate changed serving state")
	}
	stateMu.Unlock()
	seen := map[string]string{}
	for arm, purpose := range map[string]string{"control": "production", "candidate": "shadow"} {
		record := result[arm].(map[string]any)
		correlation, ok := record["trace"].(map[string]any)
		if !ok {
			t.Fatalf("%s trace missing", arm)
		}
		traceID, spanID := correlation["trace_id"].(string), correlation["span_id"].(string)
		seen[arm] = traceID
		until(t, func() bool {
			traces.mu.Lock()
			defer traces.mu.Unlock()
			var turnSpan *tracepb.Span
			for _, span := range traces.spans {
				if hex.EncodeToString(span.TraceId) == traceID && hex.EncodeToString(span.SpanId) == spanID &&
					span.Name == "thinkpixel.pipeline.turn" && spanAttribute(span, "execution.purpose") == purpose &&
					spanAttribute(span, "execution.id") == record["execution_id"] &&
					spanAttribute(span, "thinkpixelar.execution.id") == armExecutionID(purpose) {
					turnSpan = span
				}
			}
			for _, span := range traces.spans {
				if turnSpan != nil && span.Name == "POST /v1/sessions/{session_id}/executions" && hex.EncodeToString(span.TraceId) == traceID &&
					hex.EncodeToString(span.ParentSpanId) == spanID && spanAttribute(span, "thinkpixelar.execution.id") == armExecutionID(purpose) {
					return true
				}
			}
			return false
		})
	}
	shadow := result["candidate"].(map[string]any)
	production := result["control"].(map[string]any)
	if seen["control"] == seen["candidate"] || production["manifest_digest"] != objectstore.Digest(control) ||
		fmt.Sprint(production["duration_ms"]) != "400" || fmt.Sprint(production["cost"].(map[string]any)["micros"]) != "10" ||
		shadow["outcome"] != "completed" ||
		shadow["manifest_digest"] != objectstore.Digest(candidate) || fmt.Sprint(shadow["duration_ms"]) != "650" ||
		fmt.Sprint(shadow["cost"].(map[string]any)["micros"]) != "25" {
		t.Fatalf("unexpected shadow evidence: %v", result)
	}
}

func quickStart(t *testing.T, path, marker string) [2]string {
	t.Helper()
	example := read(t, path)
	_, section, opened := strings.Cut(string(example), "<!-- "+marker+" -->")
	section, _, closed := strings.Cut(section, "<!-- /"+marker+" -->")
	if !opened || !closed {
		t.Fatal("acceptance commands are missing from the quick start")
	}
	blocks := strings.Split(section, "```")
	if len(blocks) != 5 {
		t.Fatal("expected the serving and lookup commands")
	}

	return [2]string{blocks[1], blocks[3]}
}

type traceBackend struct {
	mu    sync.Mutex
	spans []*tracepb.Span
}

func startTraceBackend(t *testing.T) (*traceBackend, string, *sdktrace.TracerProvider) {
	t.Helper()
	traces := new(traceBackend)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req collector.ExportTraceServiceRequest
		raw, err := io.ReadAll(r.Body)
		if err != nil || proto.Unmarshal(raw, &req) != nil {
			http.Error(w, "invalid span export", http.StatusBadRequest)
			return
		}
		traces.mu.Lock()
		defer traces.mu.Unlock()
		for _, resource := range req.ResourceSpans {
			for _, scope := range resource.ScopeSpans {
				traces.spans = append(traces.spans, scope.Spans...)
			}
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	t.Cleanup(backend.Close)
	exporter, err := otlptracehttp.New(t.Context(), otlptracehttp.WithEndpointURL(backend.URL+"/v1/traces"))
	if err != nil {
		t.Fatal(err)
	}
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	return traces, backend.URL + "/v1/traces", provider
}

func startShadowRegistry(t *testing.T, root string) ([]byte, []byte, string) {
	t.Helper()
	control := read(t, filepath.Join(root, "contracts/v1/examples/pipeline.json"))
	candidate := read(t, filepath.Join(root, "contracts/v1/examples/pipeline-candidate.json"))
	manifests := map[string][]byte{"1": control, "2": candidate}
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const prefix = "/v1/organizations/org-demo/projects/project-demo/environments/test/pipelines/support/"
		body := manifests[strings.TrimPrefix(r.URL.Path, prefix)]
		if body == nil || r.Header.Get("Authorization") != "Bearer fixture-registry" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(registry.Close)

	return control, candidate, registry.URL
}

func buildShadow(t *testing.T, root, dir string) {
	t.Helper()
	build := exec.CommandContext(t.Context(), "go", "build", "-o", dir, "./cmd/xp-shadow", "./cmd/xp-offline-thinkpixel")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build serving and runtime adapters: %v\n%s", err, out)
	}
}

func fixtureCredentials(t *testing.T, dir string) func(string) string {
	t.Helper()
	return func(name string) string {
		p := filepath.Join(dir, name+".token")
		if err := os.WriteFile(p, []byte("fixture-"+name), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
}

func quickStartRunner(t *testing.T, dir, url, serveToken, inspectToken string, extraEnv ...string) func(string) string {
	t.Helper()
	return func(script string) string {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "bash", "-ec", strings.TrimPrefix(script, "sh\n"))
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "SHADOW_URL="+url, "SERVE_TOKEN_FILE="+serveToken, "INSPECT_TOKEN_FILE="+inspectToken)
		cmd.Env = append(cmd.Env, extraEnv...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("quick start: %v\n%s", err, out)
		}
		return string(out)
	}
}

func spanAttribute(span *tracepb.Span, key string) string {
	for _, attr := range span.Attributes {
		if attr.Key == key {
			return attr.Value.GetStringValue()
		}
	}
	return ""
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func until(t *testing.T, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if ready() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("condition did not become ready")
}
