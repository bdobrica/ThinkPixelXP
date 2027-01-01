package integration_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/objectstore"
	"thinkpixelxp/offline/thinkpixel"
	"thinkpixelxp/offline/transport"
	xp "thinkpixelxp/sdk/go/assignment"
)

type toolTrialFixture struct {
	run, execution, session, attempt, agent, version string
	admitted, started                                atomic.Bool
	workspace                                        atomic.Pointer[string]
}

func startToolComparison(t *testing.T, ctx context.Context, root string, scope xp.Scope, registryURL, registryToken, callerToken string, seed []byte, ticketUpdates [2]string) (*httptest.Server, []*toolTrialFixture, *tracetest.InMemoryExporter) {
	t.Helper()
	registry, err := transport.New(registryURL, registryToken, 5*time.Second, true)
	if err != nil {
		t.Fatal(err)
	}
	govToken, arToken := rand.Text(), rand.Text()
	mux := http.NewServeMux()
	traces := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(traces))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	tracer := provider.Tracer("disposable-runtime")
	fixture := httptest.NewServer(mux)
	t.Cleanup(fixture.Close)
	gov, err := thinkpixel.NewService(fixture.URL, govToken, true)
	if err != nil {
		t.Fatal(err)
	}
	ar, err := thinkpixel.NewService(fixture.URL, arToken, true)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := bolt.Open(filepath.Join(root, "dispatch.db"), 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = journal.Close() })

	const pipelineID = "support"
	var trials []*toolTrialFixture
	var bindings []thinkpixel.Binding
	for i := 1; i <= 2; i++ {
		id := func(suffix int) string { return fmt.Sprintf("01941460-0000-7000-8000-%012d", i*10+suffix) }
		trial := &toolTrialFixture{run: id(1), execution: id(2), session: id(3), attempt: id(4), agent: id(5),
			version: objectstore.Digest([]byte(fmt.Sprint("agent-version-", i)))}
		pin := xp.PipelineReference{PipelineID: pipelineID, PipelineVersion: int64(i)}
		raw, err := registry.Get(ctx, scope, cp.Pipelines, pipelineID, pin.PipelineVersion)
		if err != nil {
			t.Fatal(err)
		}
		var manifest struct {
			Components []struct{ Artifact xp.ArtifactReference }
		}
		if err := json.Unmarshal(raw, &manifest); err != nil || len(manifest.Components) != 1 {
			t.Fatal("fixture pipeline was not an immutable runtime bundle")
		}
		initial := objectstore.Digest(seed)
		binding := thinkpixel.Binding{Pipeline: pin, AgentID: trial.agent, VersionDigest: trial.version,
			ManifestDigest: objectstore.Digest(raw), ArtifactDigest: manifest.Components[0].Artifact.Digest,
			Runtime: ar, RuntimeSpec: fmt.Sprint("spec-", i), Profile: "tool-profile",
			SourceReference: "ticket-fixture", InitialDigest: initial, ToolCalls: 1}
		bindings, trials = append(bindings, binding), append(trials, trial)
		state := ""
		var toolCalls int
		reply := func(w http.ResponseWriter, status int, value any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(value)
		}
		read := func(w http.ResponseWriter, r *http.Request, token string, dest any) bool {
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(http.StatusUnauthorized)
				return false
			}
			if dest != nil && json.NewDecoder(r.Body).Decode(dest) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return false
			}
			return true
		}
		event := func(w http.ResponseWriter, kind, execution, attempt, source string, payload any) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: %s\n\n", wire(t, map[string]any{"type": kind, "aggregate_version": 2, "session_id": trial.session,
				"execution_id": execution, "attempt_id": attempt, "source": source, "payload": payload}))
		}
		mux.HandleFunc("POST /v1/agents/"+trial.agent+"/runs", func(w http.ResponseWriter, r *http.Request) {
			var request struct {
				Version     string `json:"requested_version_digest"`
				Constraints struct {
					Calls uint64 `json:"max_tool_calls"`
					Cost  uint64 `json:"max_budget_usd_microunits"`
				}
			}
			if !read(w, r, govToken, &request) {
				return
			}
			if request.Version != trial.version || request.Constraints.Calls != 1 || request.Constraints.Cost != 40 || trial.admitted.Swap(true) {
				t.Error("unexpected one-call Run admission")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			reply(w, 201, map[string]any{"id": trial.run, "agent_id": trial.agent, "version_digest": trial.version,
				"state": "ADMITTED", "envelope": map[string]any{"run_deadline": time.Now().Add(20 * time.Second)}})
		})
		session := "/v1/sessions/" + trial.session
		mux.HandleFunc("GET "+session+"/events/stream", func(w http.ResponseWriter, r *http.Request) {
			if read(w, r, arToken, nil) {
				event(w, "session.state_changed", "", "", "agent-runtime", map[string]string{"state": "READY"})
			}
		})
		mux.HandleFunc("POST "+session+"/executions", func(w http.ResponseWriter, r *http.Request) {
			ctx, span := tracer.Start(r.Context(), "runtime.create_execution", trace.WithSpanKind(trace.SpanKindServer),
				trace.WithAttributes(attribute.String("thinkpixelar.execution.id", trial.execution)))
			defer span.End()
			propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(w.Header()))
			var request struct {
				Run string `json:"run_reference"`
			}
			if !read(w, r, arToken, &request) {
				return
			}
			if !trial.admitted.Load() || request.Run != trial.run || r.Header.Get("If-Match") != `"2"` || trial.started.Swap(true) {
				t.Error("tool invocation did not have an independent Run")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			dir, digest, calls, err := runTicketTrial(r.Context(), root, seed, ticketUpdates[i-1])
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			state, toolCalls = digest, calls
			trial.workspace.Store(&dir)
			reply(w, 201, map[string]any{"id": trial.execution, "session_id": trial.session, "authority_mode": "thinkpixelag"})
		})
		execution := "/v1/executions/" + trial.execution
		mux.HandleFunc("GET "+execution+"/events/stream", func(w http.ResponseWriter, r *http.Request) {
			if !read(w, r, arToken, nil) {
				return
			}
			if trial.workspace.Load() == nil {
				w.WriteHeader(http.StatusConflict)
				return
			}
			event(w, "execution.started", trial.execution, trial.attempt, "agent-runtime", map[string]any{
				"initial_workspace_artifact_digest": initial, "tool_calls_limit": 1})
			event(w, "assistant.message.delta", trial.execution, trial.attempt, "harness-adapter", map[string]any{"message_id": "1", "text": "{}"})
			event(w, "assistant.message.completed", trial.execution, trial.attempt, "harness-adapter", map[string]any{"message_id": "1"})
			event(w, "execution.completed", trial.execution, trial.attempt, "agent-runtime", map[string]any{"state": "SUCCEEDED",
				"model_cost_nano_usd": 1234, "tool_calls": toolCalls, "final_workspace_artifact_digest": state})
		})
		mux.HandleFunc("GET "+execution, func(w http.ResponseWriter, r *http.Request) {
			if read(w, r, arToken, nil) && r.URL.Query().Get("include") == "compute_release" {
				reply(w, 200, map[string]any{"id": trial.execution, "session_id": trial.session,
					"run_reference": trial.run, "state": "SUCCEEDED", "compute_release_confirmed": true})
			}
		})
	}

	mux.HandleFunc("POST /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Runtime string `json:"agent_runtime_spec_id"`
			Profile string `json:"runtime_profile_id"`
			Source  struct{ Kind, Digest, Reference string }
		}
		if r.Header.Get("Authorization") != "Bearer "+arToken || json.NewDecoder(r.Body).Decode(&request) != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		for i, binding := range bindings {
			if request.Runtime == binding.RuntimeSpec && request.Profile == binding.Profile && request.Source.Kind == "artifact" &&
				request.Source.Digest == binding.InitialDigest && request.Source.Reference == binding.SourceReference {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(201)
				_ = json.NewEncoder(w).Encode(map[string]any{"id": trials[i].session, "authority_mode": "thinkpixelag",
					"agent_runtime_spec_id": binding.RuntimeSpec, "runtime_profile_id": binding.Profile})
				return
			}
		}
		t.Error("tool trial did not request its approved initial Workspace")
		w.WriteHeader(http.StatusUnprocessableEntity)
	})
	adapter, err := thinkpixel.New(thinkpixel.Options{Scope: scope, Token: callerToken, Registry: registry, Governance: gov,
		DB: journal, Bindings: bindings, PollInterval: time.Millisecond, CleanupTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(adapter)
	t.Cleanup(server.Close)
	return server, trials, traces
}

// runTicketTrial leaves the initial Workspace intact when there is no ticket update.
// The disposable runtime fixture limits authorized writes to one per trial.
func runTicketTrial(ctx context.Context, root string, seed []byte, update string) (string, string, int, error) {
	dir, err := os.MkdirTemp(root, "ticket-workspace-")
	if err != nil {
		return "", "", 0, err
	}
	file := filepath.Join(dir, "ticket.json")
	if err := os.WriteFile(file, seed, 0600); err != nil {
		return "", "", 0, err
	}
	var calls int
	invoke := func(state string) (bool, error) {
		if calls != 0 || ctx.Err() != nil {
			return false, nil
		}
		calls++
		body, _ := json.Marshal(map[string]string{"ticket_status": state})
		return true, os.WriteFile(file, body, 0600)
	}
	if update != "" {
		if allowed, err := invoke(update); err != nil || !allowed {
			return "", "", 0, fmt.Errorf("authorized fixture tool did not run: %v", err)
		}
		if allowed, err := invoke("second-write"); err != nil || allowed {
			return "", "", 0, fmt.Errorf("the fixture tool crossed its call ceiling: %v", err)
		}
	}
	body, err := os.ReadFile(file)
	if err != nil {
		return "", "", 0, fmt.Errorf("fixture Workspace outcome unavailable: %v", err)
	}
	return dir, objectstore.Digest(body), calls, nil
}
