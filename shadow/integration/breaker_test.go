package integration

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"thinkpixelxp/breakers"
	"thinkpixelxp/contracts"
	"thinkpixelxp/objectstore"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/localstore"
)

func TestServingBreakerQuickStart(t *testing.T) {
	dir := t.TempDir()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	blocks := quickStart(t, filepath.Join(root, "docs/breakers.md"), "breaker-acceptance")
	scope := xp.Scope{OrganizationID: "org-demo", ProjectID: "project-demo", EnvironmentID: "test"}
	subject := xp.Subject{Unit: "user", SubjectID: "user-001"}
	pipeline := xp.PipelineReference{PipelineID: "support", PipelineVersion: 1}
	policy := breakers.Policy{
		SchemaVersion: "1.0.0", Scope: scope, PolicyID: "serving-cost", ExperimentID: "support-ab",
		ExperimentVersion: 1, VariantID: "A", Currency: "USD", MaxCostPerExecution: 20,
		MaxTokensPerExecution: 64, MaxAgentTurns: 2, MaxToolCalls: 0, MaxVariantSpendPerHour: 100,
	}
	write := func(name string, value any) (string, []byte) {
		t.Helper()
		body, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		return path, body
	}
	policyFile, policyBody := write("policy.json", policy)
	subjectFile, subjectBody := write("subject.json", subject)
	snapshot, err := xp.ParseSnapshot(read(t, filepath.Join(root, "contracts/assignment/v1/snapshot.example.json")))
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Experiments[0].Eligibility.Digest = objectstore.Digest(subjectBody)
	snapshotFile, _ := write("snapshot.json", snapshot)

	var manifest map[string]any
	if err := json.Unmarshal(read(t, filepath.Join(root, "contracts/v1/examples/pipeline.json")), &manifest); err != nil {
		t.Fatal(err)
	}
	manifest["components"] = append(manifest["components"].([]any), map[string]any{
		"role": "guardrail", "component_id": "serving-cost",
		"artifact": xp.ArtifactReference{MediaType: "application/json", Digest: objectstore.Digest(policyBody)},
	})
	_, manifestBody := write("manifest.json", manifest)
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fixture-registry" ||
			r.URL.Path != "/v1/organizations/org-demo/projects/project-demo/environments/test/pipelines/support/1" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(manifestBody)
	}))
	defer registry.Close()

	listen := localListen(t)
	xpURL := "http://" + listen
	var providerCalls, runtimeCalls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls.Add(1)
		var call struct {
			MaxOutputTokens int `json:"max_output_tokens"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/model" || r.Header.Get("Authorization") != "" ||
			json.NewDecoder(r.Body).Decode(&call) != nil || call.MaxOutputTokens != 10 {
			t.Error("unexpected provider request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, "The sample ticket is open.")
	}))
	defer provider.Close()
	type stopReceipt struct {
		id        string
		attempts  int
		cancelled bool
	}
	stopped := make(chan stopReceipt, 2)
	const runtimeCredential = "Bearer fixture-runtime"
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		runtimeCalls.Add(1)
		const turnSchema = "urn:thinkpixel:xp:breakers-serving:1.0.0#/$defs/Turn"
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || r.URL.Path != "/v1/pipeline-turns" ||
			r.Header.Get("Authorization") != runtimeCredential {
			t.Error("runtime admission rejected the caller")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		doc, err := contracts.Validate(turnSchema, body)
		if err != nil {
			t.Error("runtime requires the protected turn envelope")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		turn := doc["turn"].(map[string]any)
		var pin struct {
			Scope    xp.Scope             `json:"scope"`
			Pipeline xp.PipelineReference `json:"pipeline"`
			MaxCost  uint64               `json:"max_cost_micros"`
		}
		payload, _ := json.Marshal(turn)
		if json.Unmarshal(payload, &pin) != nil || pin.Scope != scope || pin.Pipeline != pipeline || pin.MaxCost != 40 ||
			turn["manifest_digest"] != objectstore.Digest(manifestBody) || turn["input"] != "Summarize the sample ticket." {
			t.Error("runtime rejected the independent lane binding")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		run := stopReceipt{id: turn["execution_id"].(string)}
		defer func() { stopped <- run }()

		// The fixture provider charges one micro per output token. Bind each
		// reservation to the output ceiling sent to the provider.
		var reserved int64
		for _, step := range []struct {
			id          string
			outputLimit int64
		}{{"first-model", 10}, {"second-model", 15}} {
			run.attempts++
			reserved += step.outputLimit
			if uint64(reserved) > pin.MaxCost {
				t.Error("turn exceeded the independent runtime budget")
				return
			}
			reservation, _ := json.Marshal(map[string]any{
				"schema_version": "1.0.0", "execution_id": run.id, "step_id": step.id,
				"usage": breakers.Usage{Cost: step.outputLimit, Tokens: 32, AgentTurns: 1},
			})
			req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, xpURL+"/v1/breakers/reservations", bytes.NewReader(reservation))
			req.Header.Set("Authorization", runtimeCredential)
			req.Header.Set("Content-Type", "application/json")
			res, err := http.DefaultClient.Do(req)
			admitted := err == nil && res.StatusCode == http.StatusNoContent
			if res != nil {
				res.Body.Close()
			}
			if !admitted {
				select {
				case <-r.Context().Done():
					run.cancelled = true
				case <-time.After(5 * time.Second):
					t.Error("XP did not cancel the runtime turn")
				}
				return
			}
			call, _ := json.Marshal(map[string]int64{"max_output_tokens": step.outputLimit})
			req, _ = http.NewRequestWithContext(r.Context(), http.MethodPost, provider.URL+"/model", bytes.NewReader(call))
			req.Header.Set("Content-Type", "application/json")
			res, err = http.DefaultClient.Do(req)
			if err != nil {
				t.Error("provider call failed after admission")
				return
			}
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if res.StatusCode != http.StatusOK {
				t.Error("fixture provider rejected the admitted call")
				return
			}
		}
		t.Error("both model calls reached the provider")
	}))
	defer runtime.Close()

	credential := fixtureCredentials(t, dir)
	serveFile, inspectFile := credential("serve"), credential("inspect")
	assignmentPath := filepath.Join(dir, "assignments.db")
	config, _ := write("serving.json", map[string]any{
		"scope": scope, "listen": listen, "allow_loopback_http": true,
		"serve_token_file": serveFile, "inspect_token_file": inspectFile,
		"registry": map[string]string{"url": registry.URL, "token_file": credential("registry")},
		"control": map[string]any{
			"url": runtime.URL, "token_file": credential("runtime"), "pipeline": pipeline, "max_cost_micros": 40,
		},
		"breaker": map[string]any{
			"policy_file": policyFile, "snapshot_file": snapshotFile, "eligibility_file": subjectFile,
			"assignment_path": assignmentPath, "store_path": filepath.Join(dir, "breaker.db"),
			"runtime_actor_id": "serving-runtime", "operator_actor_id": "xp-operator",
		},
	})
	build := exec.CommandContext(t.Context(), "go", "build", "-o", dir, "./cmd/xp-shadow")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build serving binary: %v\n%s", err, out)
	}
	binary, env := filepath.Join(dir, "xp-shadow"), "XP_SHADOW_CONFIG="+config
	provision := exec.CommandContext(t.Context(), binary, "provision-breaker")
	provision.Env = append(os.Environ(), env)
	if out, err := provision.CombinedOutput(); err != nil {
		t.Fatalf("provision breaker: %v\n%s", err, out)
	}

	var events []breakers.Event
	t.Run("ServeAndInspect", func(t *testing.T) {
		startService(t, binary, xpURL, env)
		run := quickStartRunner(t, dir, xpURL, serveFile, inspectFile)
		run(blocks[0])
		if reason := strings.TrimSpace(run(blocks[1])); reason != "max_cost_per_execution" {
			t.Fatalf("unexpected operator trip reason: %q", reason)
		}
		id := strings.TrimSpace(string(read(t, filepath.Join(dir, "execution-id.txt"))))
		select {
		case receipt := <-stopped:
			if receipt.id != id || receipt.attempts != 2 || !receipt.cancelled {
				t.Fatalf("runtime did not stop on the second attempt: %+v", receipt)
			}
		case <-time.After(6 * time.Second):
			t.Fatal("runtime did not stop")
		}
		body := read(t, filepath.Join(dir, "breaker-audit.json"))
		if json.Unmarshal(body, &events) != nil || len(events) != 2 {
			t.Fatalf("missing ordered trip and pause: %s", body)
		}
		for _, event := range events {
			encoded, _ := json.Marshal(event)
			if _, err := contracts.Validate(breakers.Schema+"Event", encoded); err != nil {
				t.Fatal(err)
			}
		}
		if trip, pause := events[0], events[1]; trip.Action != "trip" || pause.Action != "pause" ||
			trip.ExecutionID != id || trip.VariantID != policy.VariantID || trip.Scope != scope ||
			trip.ActorID != "serving-runtime" || pause.Reason != trip.Reason || providerCalls.Load() != 1 {
			t.Fatalf("unexpected trip, pause or provider count: %+v, %d", events, providerCalls.Load())
		}
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, xpURL+"/v1/breakers/audit", nil)
		req.Header.Set("Authorization", "Bearer "+string(read(t, serveFile)))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatal("serving credential could read operator audit")
		}
	})
	if t.Failed() {
		return
	}

	assignments, err := localstore.Open(assignmentPath)
	if err != nil {
		t.Fatal(err)
	}
	retained, err := assignments.Resolve(scope, snapshot.Experiments[0], subject, "", func() (xp.Result, error) {
		t.Error("original production assignment was not retained")
		return xp.Result{}, breakers.ErrDenied
	})
	assignments.Close()
	if err != nil || retained.Assignment == nil || retained.Assignment.AssignmentID != events[0].AssignmentID ||
		retained.Assignment.Pipeline != pipeline || retained.Assignment.ConfigSnapshotID != snapshot.SnapshotID {
		t.Fatalf("trip does not bind the retained production assignment: %+v, %v", retained, err)
	}

	t.Run("RestartKeepsPause", func(t *testing.T) {
		originalAudit := read(t, filepath.Join(dir, "breaker-audit.json"))
		startService(t, binary, xpURL, env)
		run := quickStartRunner(t, dir, xpURL, serveFile, inspectFile)
		run(blocks[1])
		if audit := read(t, filepath.Join(dir, "breaker-audit.json")); !bytes.Equal(audit, originalAudit) {
			t.Fatal("restart changed the saved audit")
		}
		run(blocks[0])
		if runtimeCalls.Load() != 1 || providerCalls.Load() != 1 {
			t.Fatal("the paused variant accepted new work")
		}
	})
}
