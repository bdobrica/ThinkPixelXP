package integration

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"thinkpixelxp/contracts"
	"thinkpixelxp/objectstore"
)

func TestSessionShadowQuickStart(t *testing.T) {
	dir := t.TempDir()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	blocks := quickStart(t, filepath.Join(root, "docs/shadow.md"), "session-shadow-acceptance")
	traces, tracesURL, provider := startTraceBackend(t)
	control, candidate, registry := startShadowRegistry(t, root)
	buildShadow(t, root, dir)
	credential := fixtureCredentials(t, dir)
	serveToken, inspectToken := credential("serve"), credential("inspect")
	scope := map[string]any{"organization_id": "org-demo", "project_id": "project-demo", "environment_id": "test"}
	registryConfig := map[string]string{"url": registry, "token_file": credential("registry")}

	const sessionSchema = "urn:thinkpixel:xp:shadow-session:1.0.0#/$defs/"
	const session = "sample-ticket-session"
	const input = "What region is the sample ticket in? Record that I reviewed it."
	const answer = "The sample ticket is in west. Review recorded."
	var stateMu sync.Mutex
	// These are the saved results of the application's earlier turn.
	state := map[string]string{"region": "west", "status": "open", "transcript": "unshared earlier messages"}
	turns := 0
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stateMu.Lock()
		defer stateMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sessions/"+session &&
			r.Header.Get("Authorization") == "Bearer fixture-inspect":
			_ = json.NewEncoder(w).Encode(state)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/session-turns" &&
			r.Header.Get("Authorization") == "Bearer fixture-production-caller":
			raw, err := io.ReadAll(r.Body)
			req, invalid := contracts.Validate(sessionSchema+"SessionTurn", raw)
			if err != nil || invalid != nil || req["session_id"] != session || req["shadow_requested"] != true {
				t.Error("control did not receive the opted-in session turn")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			turn := req["turn"].(map[string]any)
			if turn["input"] != input || turn["manifest_digest"] != objectstore.Digest(control) {
				t.Error("control did not receive the original input and exact pipeline pin")
				w.WriteHeader(http.StatusBadRequest)
				return
			}

			// Export the fact as it was before recording the review.
			prior := map[string]string{"ticket_region": state["region"]}
			turns++
			if turns == 2 {
				prior["unexpected"] = state["transcript"]
			}
			state["reviewed"] = "true"
			ctx := propagation.TraceContext{}.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
			ctx, span := provider.Tracer("session-control").Start(ctx, "application.session.turn",
				trace.WithSpanKind(trace.SpanKindServer),
				trace.WithAttributes(attribute.String("execution.purpose", "production"),
					attribute.String("execution.id", turn["execution_id"].(string))))
			defer span.End()
			propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(w.Header()))
			receipt := map[string]any{
				"schema_version": "1.0.0", "scope": turn["scope"], "pipeline": turn["pipeline"],
				"manifest_digest": turn["manifest_digest"], "execution_id": turn["execution_id"],
				"execution_purpose": "production", "outcome": "completed", "reply": answer, "duration_ms": 400,
				"cost": map[string]any{"currency": "USD", "micros": 10},
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"schema_version": "1.0.0", "session_id": session,
				"receipt": receipt, "prior_context": prior})
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	t.Cleanup(app.Close)

	release := make(chan struct{})
	attempt := make(chan int, 1)
	reply := make(chan string, 1)
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	candidateRuntime := startGovernedArm(t, dir, scope, registryConfig, tracesURL, credential, provider, governedArm{
		purpose: "shadow", manifest: candidate, version: 2, cap: 30, costNano: 24501,
		duration: 650 * time.Millisecond,
		input:    `{"input":"What region is the sample ticket in? Record that I reviewed it.","prior_context":{"ticket_region":"west"}}`,
		replyForInput: func(input string) string {
			var data struct {
				Context map[string]string `json:"prior_context"`
			}
			if err := json.Unmarshal([]byte(input), &data); err != nil {
				t.Error(err)
			}
			answer := "Candidate saw " + data.Context["ticket_region"]
			reply <- answer
			return answer
		},
		beforeTerminal: func(ctx context.Context) {
			req, err := http.NewRequestWithContext(ctx, http.MethodPut, app.URL+"/sessions/"+session, strings.NewReader("closed"))
			if err != nil {
				t.Error(err)
				return
			}
			req.Header.Set("Authorization", "Bearer fixture-shadow-ar")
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
	listen := localListen(t)
	config := filepath.Join(dir, "shadow.json")
	role := func(url, name string, version int) map[string]any {
		return map[string]any{"url": url, "token_file": credential(name), "max_cost_micros": 40,
			"pipeline": map[string]any{"pipeline_id": "support", "pipeline_version": version}}
	}
	data, err := json.Marshal(map[string]any{
		"scope": scope, "serve_token_file": serveToken, "inspect_token_file": inspectToken,
		"listen": listen, "allow_loopback_http": true, "journal_path": filepath.Join(dir, "comparisons.db"),
		"registry": registryConfig, "otlp_traces_url": tracesURL, "candidate_timeout": "20s",
		"session": map[string]any{"id": session, "context_fact": "ticket_region", "allowed_values": []string{"west"}},
		"control": role(app.URL, "production-caller", 1), "candidate": role(candidateRuntime, "shadow-caller", 2),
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
		t.Fatalf("unexpected control response: %q", got)
	}
	select {
	case status := <-attempt:
		if status != http.StatusForbidden || <-reply != "Candidate saw west" {
			t.Fatal("candidate did not consume the projected fact or its write was accepted")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("candidate did not reach the isolated turn")
	}
	unblock()
	run(blocks[1])

	result, err := contracts.Validate("urn:thinkpixel:xp:shadow:1.0.0#/$defs/Comparison", read(t, filepath.Join(dir, "comparison.json")))
	if err != nil {
		t.Fatal(err)
	}
	for arm, spanName := range map[string]string{"control": "application.session.turn", "candidate": "thinkpixel.pipeline.turn"} {
		saved := result[arm].(map[string]any)
		correlation, ok := saved["trace"].(map[string]any)
		if !ok {
			t.Fatalf("%s trace missing", arm)
		}
		purpose := map[string]string{"control": "production", "candidate": "shadow"}[arm]
		until(t, func() bool {
			traces.mu.Lock()
			defer traces.mu.Unlock()
			for _, span := range traces.spans {
				if hex.EncodeToString(span.TraceId) == correlation["trace_id"] &&
					hex.EncodeToString(span.SpanId) == correlation["span_id"] &&
					span.Name == spanName && spanAttribute(span, "execution.purpose") == purpose &&
					spanAttribute(span, "execution.id") == saved["execution_id"] {
					return true
				}
			}
			return false
		})
	}

	// The same serving workflow keeps its control reply if the projection is rejected.
	if got := strings.TrimSpace(run(blocks[0])); got != answer ||
		strings.Contains(strings.ToLower(string(read(t, filepath.Join(dir, "turn.headers")))), "x-xp-comparison-id:") {
		t.Fatal("unexpected context was mirrored or prevented the control reply")
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, app.URL+"/sessions/"+session, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer fixture-inspect")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var saved map[string]string
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&saved) != nil ||
		!maps.Equal(saved, map[string]string{"region": "west", "reviewed": "true", "status": "open", "transcript": "unshared earlier messages"}) {
		t.Fatalf("unexpected serving state: %v", saved)
	}
}
