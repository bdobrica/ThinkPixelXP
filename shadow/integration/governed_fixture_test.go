package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"thinkpixelxp/objectstore"
)

type governedArm struct {
	purpose, reply              string
	input                       string
	manifest                    []byte
	version, cap, costNano      int
	duration                    time.Duration
	beforeTerminal              func(context.Context)
	replyForInput               func(string) string
	workspaceDir, workspaceFile string
}

func fixtureID(version, suffix int) string {
	return fmt.Sprintf("01941460-0000-7000-8000-%012d", version*10+suffix)
}

func armExecutionID(purpose string) string {
	if purpose == "shadow" {
		return fixtureID(2, 4)
	}
	return fixtureID(1, 4)
}

func startGovernedArm(t *testing.T, dir string, scope map[string]any, registry map[string]string, traces string,
	credential func(string) string, provider *sdktrace.TracerProvider, arm governedArm,
) string {
	t.Helper()
	initial := objectstore.Digest([]byte(`{"ticket":"open"}`))
	if arm.workspaceFile != "" {
		initial = objectstore.Digest(read(t, filepath.Join(arm.workspaceDir, arm.workspaceFile)))
	}
	agent, session := fixtureID(arm.version, 1), fixtureID(arm.version, 2)
	run, execution, attempt := fixtureID(arm.version, 3), armExecutionID(arm.purpose), fixtureID(arm.version, 5)
	agentVersion := objectstore.Digest([]byte("approved-agent-" + arm.purpose))
	profile := arm.purpose + "-model-only"
	input := arm.input
	if input == "" {
		input = "What is the status of the sample ticket?"
	}
	replies := make(chan string, 1)
	var admissions, dispatches, releaseChecks atomic.Int32
	readRequest := func(r *http.Request) map[string]any {
		t.Helper()
		var value map[string]any
		if err := json.NewDecoder(r.Body).Decode(&value); err != nil {
			t.Error(err)
		}
		return value
	}
	respond := func(w http.ResponseWriter, status int, body map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	authorize := func(r *http.Request, role string) bool {
		return r.Header.Get("Authorization") == "Bearer fixture-"+arm.purpose+"-"+role &&
			r.Header.Get("Baggage") == "" && r.Header.Get("Tracestate") == ""
	}
	ag := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request := readRequest(r)
		limits, _ := request["constraints"].(map[string]any)
		seconds, _ := limits["max_execution_time_seconds"].(float64)
		if !authorize(r, "ag") || r.Method != http.MethodPost || r.URL.Path != "/v1/agents/"+agent+"/runs" ||
			admissions.Add(1) != 1 || r.Header.Get("Idempotency-Key") == "" || request["requested_version_digest"] != agentVersion ||
			limits["max_tool_calls"] != float64(0) || limits["max_budget_usd_microunits"] != float64(arm.cap) || seconds < 1 || seconds >= 20 {
			t.Error("AG received an unexpected admission or limits")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		respond(w, http.StatusCreated, map[string]any{"id": run, "agent_id": agent, "version_digest": agentVersion, "state": "ADMITTED",
			"envelope": map[string]any{"run_deadline": time.Now().Add(time.Duration(seconds) * time.Second).UTC()}})
	}))
	t.Cleanup(ag.Close)
	writeEvent := func(w http.ResponseWriter, seq int, kind, source, executionID, attemptID string, when time.Time, payload map[string]any) {
		event, _ := json.Marshal(map[string]any{
			"type": kind, "source": source, "session_id": session, "execution_id": executionID, "attempt_id": attemptID,
			"aggregate_version": seq, "occurred_at": when, "payload": payload,
		})
		fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", seq, kind, event)
	}
	ar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !authorize(r, "ar") {
			t.Error("AR received an unexpected credential or trace header")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/sessions":
			body := readRequest(r)
			source, _ := body["source"].(map[string]any)
			if body["agent_runtime_spec_id"] != "stateless-ticket" || body["runtime_profile_id"] != profile ||
				source["kind"] != "artifact" || source["reference"] != "initial-ticket" || source["digest"] != initial {
				t.Error("AR did not receive the approved stateless profile and artifact")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			respond(w, http.StatusCreated, map[string]any{"id": session, "authority_mode": "thinkpixelag", "agent_runtime_spec_id": "stateless-ticket", "runtime_profile_id": profile,
				"workspace_id": fixtureID(arm.version, 6)})
		case "GET /v1/sessions/" + session + "/events/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			writeEvent(w, 2, "session.state_changed", "agent-runtime", "", "", time.Now().UTC(), map[string]any{"state": "READY"})
		case "POST /v1/sessions/" + session + "/executions":
			body := readRequest(r)
			if dispatches.Add(1) != 1 || r.Header.Get("If-Match") != `"2"` || body["run_reference"] != run ||
				body["input"] != input || len(body) != 2 {
				t.Error("AR execution did not bind the admitted Run and approved input")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			ctx := propagation.TraceContext{}.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
			if !trace.SpanContextFromContext(ctx).IsValid() {
				t.Error("AR execution did not receive W3C trace context")
			}
			ctx, span := provider.Tracer("thinkpixelar").Start(ctx, "POST /v1/sessions/{session_id}/executions", trace.WithSpanKind(trace.SpanKindServer),
				trace.WithAttributes(attribute.String("thinkpixelar.execution.id", execution)))
			defer span.End()
			propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(w.Header()))
			reply := arm.reply
			if arm.replyForInput != nil {
				reply = arm.replyForInput(body["input"].(string))
			}
			replies <- reply
			respond(w, http.StatusCreated, map[string]any{"id": execution, "session_id": session, "authority_mode": "thinkpixelag"})
		case "GET /v1/executions/" + execution + "/events/stream":
			var reply string
			select {
			case reply = <-replies:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			start := time.Now().UTC().Add(-arm.duration)
			writeEvent(w, 3, "execution.started", "agent-runtime", execution, attempt, start, map[string]any{
				"initial_workspace_artifact_digest": initial, "tool_calls_limit": 0,
			})
			w.(http.Flusher).Flush()
			if arm.beforeTerminal != nil {
				arm.beforeTerminal(r.Context())
			}
			end := start.Add(arm.duration)
			writeEvent(w, 4, "assistant.message.delta", "harness-adapter", execution, attempt, start, map[string]any{"message_id": "1", "text": reply})
			writeEvent(w, 5, "assistant.message.completed", "harness-adapter", execution, attempt, end, map[string]any{"message_id": "1"})
			terminal := map[string]any{
				"state": "SUCCEEDED", "model_cost_nano_usd": arm.costNano,
			}
			if arm.workspaceFile != "" {
				content, err := os.ReadFile(filepath.Join(arm.workspaceDir, arm.workspaceFile))
				if err != nil {
					t.Error(err)
					return
				}
				terminal["final_workspace_artifact_digest"] = objectstore.Digest(content)
				terminal["final_workspace_artifact_file"] = arm.workspaceFile
			}
			writeEvent(w, 6, "execution.completed", "agent-runtime", execution, attempt, end, terminal)
		case "GET /v1/executions/" + execution:
			if r.URL.RawQuery != "include=compute_release" {
				t.Error("AR was not asked to confirm compute release")
			}
			respond(w, http.StatusOK, map[string]any{"id": execution, "session_id": session, "run_reference": run,
				"state": "SUCCEEDED", "compute_release_confirmed": releaseChecks.Add(1) > 1})
		default:
			t.Errorf("unexpected AR endpoint %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ar.Close)

	listen := localListen(t)
	config := map[string]any{
		"scope": scope, "caller_token_file": credential(arm.purpose + "-caller"),
		"governance": map[string]any{"url": ag.URL, "token_file": credential(arm.purpose + "-ag")},
		"pipelines": []map[string]any{{
			"pipeline":                map[string]any{"pipeline_id": "support", "pipeline_version": arm.version},
			"manifest_digest":         objectstore.Digest(arm.manifest),
			"runtime_artifact_digest": "sha256:" + strings.Repeat(string(rune('a'+arm.version-1)), 64),
			"agent_id":                agent, "agent_version_digest": agentVersion,
			"runtime_spec_id": "stateless-ticket", "runtime_profile_id": profile,
			"initial_state_digest": initial, "source_reference": "initial-ticket",
			"runtime": map[string]any{"url": ar.URL, "token_file": credential(arm.purpose + "-ar")},
		}},
		"listen": listen, "allow_loopback_http": true, "registry": registry,
		"journal_path": filepath.Join(dir, arm.purpose+".db"), "poll_interval": "10ms", "cleanup_timeout": "2s",
		"pipeline_turn": map[string]any{"purpose": arm.purpose, "max_cost_micros": arm.cap, "timeout": "20s"},
	}
	if arm.workspaceFile != "" {
		config["pipeline_turn"].(map[string]any)["workspace_write_file"] = arm.workspaceFile
	}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, arm.purpose+".json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	url := "http://" + listen
	startService(t, filepath.Join(dir, "xp-offline-thinkpixel"), url, "XP_THINKPIXEL_OFFLINE_CONFIG="+path,
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT="+traces, "OTEL_TRACES_SAMPLER=always_on")
	return url
}

func checkTurnAdmission(t *testing.T, url string, scope map[string]any, digest, controlToken, candidateToken string) {
	t.Helper()
	for _, test := range []struct {
		purpose, policy, token, manifest string
		status                           int
	}{
		{"shadow", "deny", controlToken, digest, http.StatusUnauthorized},
		{"production", "runtime_authorized", candidateToken, digest, http.StatusForbidden},
		{"shadow", "runtime_authorized", candidateToken, digest, http.StatusBadRequest},
		{"shadow", "deny", candidateToken, objectstore.Digest([]byte("different pin")), http.StatusUnprocessableEntity},
	} {
		body, err := json.Marshal(map[string]any{
			"schema_version": "1.0.0", "scope": scope, "pipeline": map[string]any{"pipeline_id": "support", "pipeline_version": 2},
			"manifest_digest": test.manifest, "execution_id": "unexpected-turn", "execution_purpose": test.purpose,
			"side_effect_policy": test.policy, "input": "Try to close the sample ticket", "max_cost_micros": 40,
			"deadline": time.Now().UTC().Add(time.Minute),
		})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+"/v1/pipeline-turns", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+string(read(t, test.token)))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != test.status {
			t.Fatalf("governed admission returned HTTP %d, want %d", res.StatusCode, test.status)
		}
	}
}

func localListen(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

func startService(t *testing.T, binary, url string, env ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	proc := exec.CommandContext(ctx, binary)
	proc.Env = append(os.Environ(), env...)
	proc.Stdout, proc.Stderr = os.Stdout, os.Stderr
	if err := proc.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer cancel()
		_ = proc.Process.Signal(os.Interrupt)
		if err := proc.Wait(); err != nil {
			t.Errorf("stop %s: %v", filepath.Base(binary), err)
		}
	})
	until(t, func() bool {
		res, err := http.Get(url)
		if err != nil {
			return false
		}
		res.Body.Close()
		return true
	})
}
