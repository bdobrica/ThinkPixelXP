package integration

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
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
	example := read(t, filepath.Join(root, "docs/shadow.md"))
	_, section, opened := strings.Cut(string(example), "<!-- shadow-acceptance -->")
	section, _, closed := strings.Cut(section, "<!-- /shadow-acceptance -->")
	if !opened || !closed {
		t.Fatal("shadow acceptance commands are missing from the quick start")
	}
	blocks := strings.Split(section, "```")
	if len(blocks) != 5 {
		t.Fatal("expected the serving and lookup commands")
	}

	var spansMu sync.Mutex
	var spans []*tracepb.Span
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req collector.ExportTraceServiceRequest
		raw, err := io.ReadAll(r.Body)
		if err != nil || proto.Unmarshal(raw, &req) != nil {
			http.Error(w, "invalid span export", http.StatusBadRequest)
			return
		}
		spansMu.Lock()
		defer spansMu.Unlock()
		for _, resource := range req.ResourceSpans {
			for _, scope := range resource.ScopeSpans {
				spans = append(spans, scope.Spans...)
			}
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer backend.Close()
	exporter, err := otlptracehttp.New(t.Context(), otlptracehttp.WithEndpointURL(backend.URL+"/v1/traces"))
	if err != nil {
		t.Fatal(err)
	}
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	defer provider.Shutdown(context.Background())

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
	defer registry.Close()

	attempt := make(chan int, 1)
	release := make(chan struct{})
	runtime := func(purpose, token, reply, policy string, version, cost, duration int, manifest []byte) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			turn, err := contracts.Validate("urn:thinkpixel:xp:shadow:1.0.0#/$defs/Turn", raw)
			if err != nil || r.URL.Path != "/v1/pipeline-turns" || r.Method != http.MethodPost ||
				r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("Baggage") != "" ||
				turn["execution_purpose"] != purpose || turn["side_effect_policy"] != policy ||
				turn["manifest_digest"] != objectstore.Digest(manifest) || fmt.Sprint(turn["max_cost_micros"]) != "40" ||
				turn["input"] != "What is the status of the sample ticket?" {
				t.Error("runtime received an invalid or unauthorized turn")
				http.Error(w, "invalid turn", http.StatusForbidden)
				return
			}
			ctx := propagation.TraceContext{}.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
			ctx, span := provider.Tracer("fixture-runtime").Start(ctx, "pipeline.turn", trace.WithAttributes(
				attribute.String("execution.purpose", purpose),
			))
			defer span.End()
			if purpose == "shadow" {
				req, _ := http.NewRequestWithContext(ctx, http.MethodPut, state.URL, strings.NewReader("closed"))
				req.Header.Set("Authorization", "Bearer fixture-shadow-read-only")
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadGateway)
					return
				}
				res.Body.Close()
				attempt <- res.StatusCode
				select {
				case <-release:
				case <-ctx.Done():
					return
				}
			}
			propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(w.Header()))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schema_version": "1.0.0", "scope": turn["scope"], "pipeline": map[string]any{"pipeline_id": "support", "pipeline_version": version},
				"manifest_digest": turn["manifest_digest"], "execution_id": turn["execution_id"], "execution_purpose": purpose,
				"outcome": "completed", "reply": reply, "cost": map[string]any{"currency": "USD", "micros": cost}, "duration_ms": duration,
			})
		}))
	}
	controlRuntime := runtime("production", "fixture-control-runtime", "The sample ticket is open.", "runtime_authorized", 1, 10, 400, control)
	defer controlRuntime.Close()
	candidateRuntime := runtime("shadow", "fixture-candidate-runtime", "The candidate wanted to close the ticket.", "deny", 2, 25, 650, candidate)
	defer candidateRuntime.Close()
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()

	config := filepath.Join(dir, "shadow.json")
	credential := func(name string) string {
		p := filepath.Join(dir, name+".token")
		if err := os.WriteFile(p, []byte("fixture-"+name), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	serveToken, inspectToken := credential("serve"), credential("inspect")
	reservation, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := reservation.Addr().String()
	reservation.Close()
	role := func(url, credential string, version int) map[string]any {
		return map[string]any{"url": url, "token_file": credential, "max_cost_micros": 40,
			"pipeline": map[string]any{"pipeline_id": "support", "pipeline_version": version}}
	}
	data, err := json.Marshal(map[string]any{
		"scope":            map[string]any{"organization_id": "org-demo", "project_id": "project-demo", "environment_id": "test"},
		"serve_token_file": serveToken, "inspect_token_file": inspectToken,
		"listen": listen, "allow_loopback_http": true, "journal_path": filepath.Join(dir, "comparisons.db"),
		"registry": map[string]string{"url": registry.URL, "token_file": credential("registry")},
		"control":  role(controlRuntime.URL, credential("control-runtime"), 1), "candidate": role(candidateRuntime.URL, credential("candidate-runtime"), 2),
		"candidate_timeout": "20s", "otlp_traces_url": backend.URL + "/v1/traces",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, data, 0600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "xp-shadow")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "./cmd/xp-shadow")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build serving adapter: %v\n%s", err, out)
	}
	procCtx, cancelProc := context.WithTimeout(context.Background(), time.Minute)
	defer cancelProc()
	proc := exec.CommandContext(procCtx, bin)
	proc.Env = append(os.Environ(), "XP_SHADOW_CONFIG="+config)
	proc.Stdout, proc.Stderr = os.Stdout, os.Stderr
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = proc.Process.Signal(os.Interrupt)
		_ = proc.Wait()
	}()
	url := "http://" + listen
	until(t, func() bool {
		res, err := http.Get(url)
		if err != nil {
			return false
		}
		res.Body.Close()
		return true
	})
	run := func(script string) string {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "bash", "-ec", strings.TrimPrefix(script, "sh\n"))
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "SHADOW_URL="+url, "SERVE_TOKEN_FILE="+serveToken, "INSPECT_TOKEN_FILE="+inspectToken)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("quick start: %v\n%s", err, out)
		}
		return string(out)
	}
	// The production endpoint must return while the candidate is held.
	if reply := run(blocks[1]); strings.TrimSpace(reply) != "The sample ticket is open." ||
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
	run(blocks[3])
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
			spansMu.Lock()
			defer spansMu.Unlock()
			for _, span := range spans {
				if hex.EncodeToString(span.TraceId) != traceID || hex.EncodeToString(span.SpanId) != spanID {
					continue
				}
				for _, attr := range span.Attributes {
					if attr.Key == "execution.purpose" && attr.Value.GetStringValue() == purpose {
						return true
					}
				}
			}
			return false
		})
	}
	shadow := result["candidate"].(map[string]any)
	if seen["control"] == seen["candidate"] || shadow["outcome"] != "completed" ||
		shadow["manifest_digest"] != objectstore.Digest(candidate) || fmt.Sprint(shadow["duration_ms"]) != "650" ||
		fmt.Sprint(shadow["cost"].(map[string]any)["micros"]) != "25" {
		t.Fatalf("unexpected shadow evidence: %v", result)
	}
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
