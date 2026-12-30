package thinkpixel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"thinkpixelxp/contracts"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/objectstore"
	"thinkpixelxp/offline/replay"
	xp "thinkpixelxp/sdk/go/assignment"
)

type registryFixture []byte

func (f registryFixture) Get(context.Context, xp.Scope, cp.Kind, string, int64) ([]byte, error) {
	return []byte(f), nil
}

func TestAdapterConfirmsGovernedTrials(t *testing.T) {
	const (
		token     = "external-test-caller-token"
		agent     = "01941460-0000-7000-8000-000000000001"
		session   = "01941460-0000-7000-8000-000000000002"
		run       = "01941460-0000-7000-8000-000000000003"
		execution = "01941460-0000-7000-8000-000000000004"
		attempt   = "01941460-0000-7000-8000-000000000005"
	)
	scope := xp.Scope{OrganizationID: "test-org", ProjectID: "test-project", EnvironmentID: "test"}
	initial := []byte(`{"ticket_status":"open"}`)
	initialDigest := objectstore.Digest(initial)
	versionDigest := objectstore.Digest([]byte("approved-version"))
	pipeline := xp.PipelineReference{PipelineID: "support", PipelineVersion: 1}
	artifactDigest := objectstore.Digest([]byte("retained approved runtime"))
	manifestBody, err := json.Marshal(record{"scope": scope, "pipeline_id": pipeline.PipelineID, "pipeline_version": pipeline.PipelineVersion,
		"components": []record{{"role": "runtime", "artifact": record{"digest": artifactDigest}}}})
	if err != nil {
		t.Fatal(err)
	}
	manifest := registryFixture(manifestBody)
	deadline := time.Now().Add(time.Minute).UTC()
	var admissions, dispatches, releaseChecks atomic.Int32
	var toolLimit atomic.Uint64
	var omitToolProof, missingRecordingProof, diverged atomic.Bool
	var replayDigest atomic.Value
	replayDigest.Store("")
	finalDigest := objectstore.Digest([]byte(`{"ticket_status":"resolved"}`))
	eventFrame := func(w http.ResponseWriter, n int, eventType, source string, payload record, executionID, attemptID string) {
		t.Helper()
		value, _ := json.Marshal(record{"type": eventType, "session_id": session, "execution_id": executionID,
			"attempt_id": attemptID, "aggregate_version": n, "source": source, "payload": payload})
		fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", n, eventType, value)
	}
	write := func(w http.ResponseWriter, status int, value any) {
		t.Helper()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	read := func(r *http.Request) record {
		t.Helper()
		var value record
		if err := json.NewDecoder(r.Body).Decode(&value); err != nil {
			t.Error(err)
		}
		return value
	}
	governanceServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/runs/"+run+"/cancel" && r.Header.Get("Authorization") == "Bearer "+token {
			write(w, 200, record{})
			return
		}
		admissions.Add(1)
		if r.URL.Path != "/v1/agents/"+agent+"/runs" || r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("unexpected AG authorization or endpoint")
			w.WriteHeader(403)
			return
		}
		request := read(r)
		constraints := request["constraints"].(map[string]any)
		if request["requested_version_digest"] != versionDigest || constraints["max_tool_calls"] != float64(toolLimit.Load()) ||
			constraints["max_budget_usd_microunits"] != float64(40) || constraints["max_execution_time_seconds"].(float64) >= 60 {
			t.Error("incorrect AG Run constraints")
		}
		write(w, 201, record{"id": run, "agent_id": agent, "version_digest": versionDigest, "state": "ADMITTED",
			"envelope": record{"run_deadline": deadline.Add(-5 * time.Second)}})
	}))
	defer governanceServer.Close()

	runtimeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/v1/sessions":
			request := read(r)
			if request["source"].(map[string]any)["digest"] != initialDigest {
				t.Error("runtime received a different fixture digest")
			}
			write(w, 201, record{"id": session, "authority_mode": "thinkpixelag", "agent_runtime_spec_id": "spec", "runtime_profile_id": "profile"})
		case "/v1/sessions/" + session + "/events/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			eventFrame(w, 2, "session.state_changed", "agent-runtime", record{"state": "READY"}, "", "")
		case "/v1/sessions/" + session + "/executions":
			dispatches.Add(1)
			request := read(r)
			if supplied, _ := request["replay_recording_digest"].(string); supplied != replayDigest.Load().(string) {
				t.Error("execution did not bind the recording digest")
			}
			if r.Header.Get("If-Match") != `"2"` || request["run_reference"] != run ||
				!strings.Contains(request["input"].(string), "Resolve the ticket") {
				t.Error("execution did not bind the prepared session and granted Run")
			}
			write(w, 201, record{"id": execution, "session_id": session, "authority_mode": "thinkpixelag"})
		case "/v1/executions/" + execution + "/events/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			eventFrame(w, 3, "execution.started", "agent-runtime", record{"initial_workspace_artifact_digest": initialDigest, "tool_calls_limit": toolLimit.Load()}, execution, attempt)
			eventFrame(w, 4, "assistant.message.delta", "harness-adapter", record{"message_id": "1", "text": `{"resolved":true}`}, execution, attempt)
			eventFrame(w, 5, "assistant.message.completed", "harness-adapter", record{"message_id": "1"}, execution, attempt)
			payload := record{"state": "SUCCEEDED", "model_cost_nano_usd": 1234}
			if toolLimit.Load() == 1 && !omitToolProof.Load() {
				payload["tool_calls"], payload["final_workspace_artifact_digest"] = 1, finalDigest
			}
			if digest := replayDigest.Load().(string); digest != "" && !missingRecordingProof.Load() {
				payload["replay_recording_digest"] = digest
			}
			eventType := "execution.completed"
			if diverged.Load() {
				eventType = "execution.failed"
				payload["state"], payload["reason_code"] = "FAILED", "REPLAY_DIVERGED"
				delete(payload, "final_workspace_artifact_digest")
			}
			eventFrame(w, 6, eventType, "agent-runtime", payload, execution, attempt)
		case "/v1/executions/" + execution:
			if r.URL.Query().Get("include") != "compute_release" {
				t.Error("runtime must confirm compute release")
			}
			state := "SUCCEEDED"
			if diverged.Load() {
				state = "FAILED"
			}
			write(w, 200, record{"id": execution, "session_id": session, "run_reference": run, "state": state,
				"compute_release_confirmed": releaseChecks.Add(1) > 1})
		default:
			http.NotFound(w, r)
		}
	}))
	defer runtimeServer.Close()

	governance, err := NewService(governanceServer.URL, token, true)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewService(runtimeServer.URL, token, true)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := bolt.Open(filepath.Join(t.TempDir(), "trials.db"), 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	opts := Options{Scope: scope, Token: token, Governance: governance, Registry: manifest, DB: journal,
		PollInterval: time.Millisecond, CleanupTimeout: time.Second, Bindings: []Binding{{
			Pipeline: pipeline, ManifestDigest: objectstore.Digest(manifest), ArtifactDigest: artifactDigest, AgentID: agent, VersionDigest: versionDigest,
			RuntimeSpec: "spec", Profile: "profile", InitialDigest: initialDigest, SourceReference: "ticket-fixture", Runtime: runtime,
		}}}
	body := record{"schema_version": "1.1.0", "scope": scope, "trial_id": "trial-001", "execution_purpose": "offline",
		"pipeline": pipeline, "dataset": record{"digest": objectstore.Digest([]byte("dataset")), "media_type": "application/json"},
		"scenario_id": "resolve-ticket", "trial_index": 1, "input": record{"request": "Resolve the ticket"},
		"initial_state": record{"digest": initialDigest, "media_type": "application/json"}, "initial_state_bytes_base64": initial,
		"max_turns": 1, "max_tool_calls": 0, "max_cost": cost{Currency: "USD", Micros: 40}, "deadline": deadline.Format(time.RFC3339Nano)}
	call := func(handler *Adapter) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, "/v1/offline-trials", bytes.NewReader(data))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	adapter, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	got := call(adapter)
	var result struct {
		Execution string          `json:"execution_id"`
		Status    string          `json:"status"`
		Outcomes  map[string]bool `json:"outcomes"`
		Cost      cost            `json:"cost"`
		ToolCalls uint64          `json:"tool_calls"`
		Final     map[string]any  `json:"final_state"`
	}
	if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &result) != nil ||
		result.Execution != execution || result.Status != "completed" || !result.Outcomes["resolved"] ||
		result.Cost != (cost{Currency: "USD", Micros: 2}) || releaseChecks.Load() != 2 {
		t.Fatalf("unexpected terminal receipt %d %s", got.Code, got.Body.String())
	}
	restart, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	body["schema_version"], body["trial_index"] = "1.0.0", 0
	if duplicate := call(restart); duplicate.Code != http.StatusConflict || dispatches.Load() != 1 || admissions.Load() != 1 {
		t.Fatal("duplicate trial dispatched again using the legacy schema")
	}
	body["schema_version"], body["trial_index"], body["trial_id"] = "1.1.0", 1000, "invalid-index"
	if denied := call(restart); denied.Code != http.StatusBadRequest || dispatches.Load() != 1 || admissions.Load() != 1 {
		t.Fatal("out-of-range trial reached a runtime")
	}
	body["trial_id"], body["trial_index"], body["max_turns"] = "denied", 2, 0
	if denied := call(restart); denied.Code != http.StatusUnprocessableEntity || dispatches.Load() != 1 || admissions.Load() != 1 {
		t.Fatal("zero-turn trial reached a runtime")
	}

	opts.Bindings[0].ToolCalls = 1
	toolLimit.Store(1)
	withTool, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	body["trial_id"], body["max_turns"] = "bounded-tool", 1
	if denied := call(withTool); denied.Code != http.StatusUnprocessableEntity || admissions.Load() != 1 {
		t.Fatal("a tool-enabled binding with a zero-call scenario requested Run authority")
	}
	body["max_tool_calls"] = 1
	got = call(withTool)
	if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &result) != nil ||
		result.Status != "completed" || result.ToolCalls != 1 || result.Final["workspace_artifact_digest"] != finalDigest {
		t.Fatalf("unexpected tool-enabled terminal receipt %d %s", got.Code, got.Body.String())
	}
	body["trial_id"] = "missing-tool-proof"
	omitToolProof.Store(true)
	if denied := call(withTool); denied.Code != http.StatusServiceUnavailable {
		t.Fatal("tool-enabled trial completed without a confirmed tool receipt and Workspace observation")
	}
	omitToolProof.Store(false)
	recording, err := json.Marshal(record{"schema_version": "1.2.0", "scope": scope, "scenario_id": "resolve-ticket",
		"dataset_digest": body["dataset"].(record)["digest"], "interactions": []record{{
			"tool_id": "github.pull.get", "tool_version": "1.0.1",
			"arguments": record{"pull_number": 1}, "response": record{"title": "Synthetic pull"},
		}}})
	if err != nil {
		t.Fatal(err)
	}
	digest := objectstore.Digest(recording)
	opts.Bindings[0].ReplayRecordingDigest = digest
	withReplay, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	body["trial_id"] = "live-request-on-replay-binding"
	before := admissions.Load()
	if denied := call(withReplay); denied.Code != http.StatusUnprocessableEntity || admissions.Load() != before {
		t.Fatal("live request reached a replay-only binding")
	}
	body["schema_version"], body["execution_purpose"] = "1.2.0", "replay"
	body["recording"], body["recording_bytes_base64"] = xp.ArtifactReference{Digest: digest, MediaType: replay.MediaType}, recording
	body["trial_id"] = "replay-on-live-binding"
	if denied := call(withTool); denied.Code != http.StatusUnprocessableEntity || admissions.Load() != before {
		t.Fatal("recorded request reached a live binding")
	}
	body["trial_id"] = "wrong-recording"
	body["recording_bytes_base64"] = append(bytes.Clone(recording), '\n')
	if denied := call(withReplay); denied.Code != http.StatusUnprocessableEntity || admissions.Load() != before {
		t.Fatal("mismatched recording bytes reached admission")
	}
	body["recording_bytes_base64"] = recording
	replayDigest.Store(digest)
	for _, test := range []struct {
		trialID                string
		want                   string
		diverged, missingProof bool
	}{
		{trialID: "covered", want: "completed"},
		{trialID: "uncovered", want: "replay_diverged", diverged: true},
		{trialID: "missing-replay-proof", missingProof: true},
	} {
		t.Run(test.trialID, func(t *testing.T) {
			body["trial_id"] = test.trialID
			diverged.Store(test.diverged)
			missingRecordingProof.Store(test.missingProof)
			got := call(withReplay)
			if test.missingProof {
				if got.Code != http.StatusServiceUnavailable {
					t.Fatalf("unconfirmed replay returned %d", got.Code)
				}
				return
			}
			response, err := contracts.Validate(replay.Schema+"Terminal", got.Body.Bytes())
			if got.Code != http.StatusOK || err != nil || response["status"] != test.want || response["recording_digest"] != digest {
				t.Fatalf("unexpected replay receipt %d %s", got.Code, got.Body.String())
			}
		})
	}

}
