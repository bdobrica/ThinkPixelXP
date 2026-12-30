package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"thinkpixelxp/backbone"
	"thinkpixelxp/contracts"
	"thinkpixelxp/offline"
	"thinkpixelxp/offline/replay"
	xp "thinkpixelxp/sdk/go/assignment"
)

func verifyReplay(t *testing.T, ctx context.Context, scope xp.Scope, dataset, fixture xp.ArtifactReference,
	scenarioID, token string, seed []byte, store func([]byte) xp.ArtifactReference, outbox *backbone.Store) {
	t.Helper()
	recording := map[string]any{
		"schema_version": "1.2.0", "scope": scope, "dataset_digest": dataset.Digest, "scenario_id": scenarioID,
		"interactions": []map[string]any{
			{"tool_id": "ticket-lookup", "tool_version": "1", "arguments": map[string]any{"ticket": "T-001"},
				"response": map[string]any{"row": "R-001"}},
			{"tool_id": "ticket-status", "tool_version": "3", "arguments": map[string]any{"row": "R-001"},
				"response": map[string]any{"ticket_status": "resolved"}},
		},
	}
	ref := store(wire(t, recording))
	ref.MediaType = replay.MediaType
	var calls atomic.Int32
	var wrongReceipt atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/offline-trials" || r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		calls.Add(1)
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
		doc, schemaErr := contracts.Validate(replay.Schema+"Trial", body)
		var request struct {
			Scope     xp.Scope             `json:"scope"`
			Pipeline  xp.PipelineReference `json:"pipeline"`
			Dataset   xp.ArtifactReference `json:"dataset"`
			Initial   xp.ArtifactReference `json:"initial_state"`
			Fixture   []byte               `json:"initial_state_bytes_base64"`
			Recording xp.ArtifactReference `json:"recording"`
			Bytes     []byte               `json:"recording_bytes_base64"`
			ToolLimit int64                `json:"max_tool_calls"`
		}
		if err != nil || schemaErr != nil || json.Unmarshal(body, &request) != nil ||
			request.Scope != scope || request.Dataset.Digest != dataset.Digest || doc["scenario_id"] != scenarioID ||
			request.Initial.Digest != fixture.Digest || !bytes.Equal(request.Fixture, seed) ||
			request.ToolLimit != 2 || doc["max_turns"] != json.Number("1") || doc["trial_index"] != json.Number("0") ||
			request.Pipeline.PipelineID != "support" || (request.Pipeline.PipelineVersion != 1 && request.Pipeline.PipelineVersion != 2) ||
			request.Recording.Digest != ref.Digest {
			t.Error("runtime received invalid replay trial")
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		playback, err := replay.Load(replay.Scenario{Scope: request.Scope, DatasetDigest: request.Dataset.Digest, ID: scenarioID},
			request.Recording, request.Bytes, request.ToolLimit)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		first, err := playback.Call("ticket-lookup", "1", []byte(`{"ticket":"T-001"}`))
		var lookup struct {
			Row string `json:"row"`
		}
		if err != nil || json.Unmarshal(first, &lookup) != nil || lookup.Row != "R-001" {
			t.Error("first replay interaction was not available independently in each trial")
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if request.Pipeline.PipelineVersion == 2 {
			lookup.Row = "R-002"
		}
		response, callErr := playback.Call("ticket-status", "3", wire(t, lookup))
		receipt := map[string]any{"schema_version": "1.2.0", "scope": scope, "trial_id": doc["trial_id"],
			"execution_id": rand.Text(), "pipeline": request.Pipeline, "initial_state_digest": fixture.Digest,
			"turns": 1, "tool_calls": 2, "cost": map[string]any{"currency": "USD", "micros": 0}, "recording_digest": ref.Digest}
		if wrongReceipt.Load() {
			receipt["recording_digest"] = fixture.Digest
		}
		switch {
		case request.Pipeline.PipelineVersion == 1 && callErr == nil && playback.Complete() == nil:
			receipt["status"], receipt["final_state"], receipt["outcomes"] = "completed", json.RawMessage(request.Fixture), response
		case request.Pipeline.PipelineVersion == 2 && errors.Is(callErr, replay.ErrDiverged) && response == nil:
			receipt["status"] = "replay_diverged"
		default:
			t.Error("covered and uncovered calls were not distinguished")
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(receipt)
	}))
	defer server.Close()
	t.Setenv("XP_OFFLINE_RUNTIME_URL", server.URL)
	t.Setenv("RECORDING_DIGEST", ref.Digest)
	dir := t.TempDir()
	script := quickStart(t, "offline-replay-acceptance")
	cmd := exec.CommandContext(ctx, "sh", "-eu", "-c", script)
	cmd.Dir = dir
	output, err := cmd.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || string(bytes.TrimSpace(exit.Stderr)) != "REPLAY_DIVERGED" {
		t.Fatalf("replay quick start should report REPLAY_DIVERGED: %s (%v)", output, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(output))
	for i, arm := range []string{"control", "candidate"} {
		var result offline.Result
		if err := decoder.Decode(&result); err != nil || result.Arm != arm || !result.Accepted || result.EvaluationID == "" {
			t.Fatalf("unexpected %s replay summary: %s", arm, output)
		}
		if i == 0 && (result.Status != "completed" || result.Score == nil || !*result.Score) ||
			i == 1 && (result.Status != "replay_diverged" || result.Score != nil || result.FailureCode != "REPLAY_DIVERGED") {
			t.Fatalf("unexpected %s replay result: %+v", arm, result)
		}
		saved, err := os.ReadFile(filepath.Join(dir, "replay-001", arm+".json"))
		retained, ok, readErr := outbox.Get(result.EventID)
		doc, schemaErr := contracts.Validate(contracts.Semantic+"EventEnvelope", saved)
		if err != nil || readErr != nil || schemaErr != nil || !ok || !bytes.Equal(retained.Body, saved) ||
			bytes.Contains(saved, []byte("R-001")) {
			t.Fatalf("%s replay evidence was not safely retained", arm)
		}
		payload := doc["payload"].(map[string]any)
		target := payload["target"].(map[string]any)
		artifacts := payload["artifacts"].([]any)
		if target["execution_purpose"] != "replay" || target["execution_id"] != result.ExecutionID || payload["status"] != result.Status ||
			len(artifacts) != 1 || artifacts[0].(map[string]any)["digest"] != ref.Digest {
			t.Fatalf("%s evidence did not identify the replay and its recording", arm)
		}
	}
	if decoder.Decode(new(any)) != io.EOF || calls.Load() != 2 {
		t.Fatal("expected exactly one replay trial per arm")
	}
	recording["scenario_id"] = "another-scenario"
	t.Setenv("RECORDING_DIGEST", store(wire(t, recording)).Digest)
	cmd = exec.CommandContext(ctx, "sh", "-eu", "-c", script)
	cmd.Dir = t.TempDir()
	if output, err := cmd.CombinedOutput(); err == nil || !bytes.Contains(output, []byte("tool recording does not match")) || calls.Load() != 2 {
		t.Fatalf("wrong-scenario recording reached the runtime: %s (%v)", output, err)
	}
	t.Setenv("RECORDING_DIGEST", ref.Digest)
	wrongReceipt.Store(true)
	cmd = exec.CommandContext(ctx, "sh", "-eu", "-c", script)
	cmd.Dir = t.TempDir()
	output, err = cmd.Output()
	var unconfirmed offline.Result
	if err == nil || json.Unmarshal(output, &unconfirmed) != nil || unconfirmed.Status != "unconfirmed" ||
		unconfirmed.FailureCode != "runtime_terminal_rejected" || unconfirmed.EventID != "" || calls.Load() != 3 {
		t.Fatalf("wrong recording in terminal receipt produced evaluation evidence: %s (%v)", output, err)
	}
}
