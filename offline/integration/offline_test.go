package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"thinkpixelxp/backbone"
	"thinkpixelxp/contracts"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/controlplane/postgres"
	"thinkpixelxp/datasets"
	"thinkpixelxp/ledger"
	"thinkpixelxp/ledger/controladapter"
	"thinkpixelxp/objectstore"
	"thinkpixelxp/objectstore/s3"
	"thinkpixelxp/offline"
	xp "thinkpixelxp/sdk/go/assignment"
)

// Directory blobs are only fixture provisioning. The CLI uses the ordinary
// production directory resolver and reads a published snapshot via scoped HTTP.
type fixtureBlobs string

func (f fixtureBlobs) GetObject(_ context.Context, key objectstore.Key) ([]byte, error) {
	return os.ReadFile(filepath.Join(string(f), strings.TrimPrefix(key.Digest, "sha256:")))
}

func (f fixtureBlobs) PutObject(_ context.Context, key objectstore.Key, body []byte) error {
	return os.WriteFile(filepath.Join(string(f), strings.TrimPrefix(key.Digest, "sha256:")), body, 0600)
}

func wire(t *testing.T, value any) []byte {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func example(t *testing.T, name string) map[string]any {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("../..", "contracts", name))
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(body, &data); err != nil {
		t.Fatal(err)
	}
	return data
}

func quickStart(t *testing.T, marker string) string {
	t.Helper()
	return documentedExample(t, marker, "sh")
}

func documentedExample(t *testing.T, marker, language string) string {
	t.Helper()
	return documentedBlock(t, "offline.md", marker, language)
}

func documentedBlock(t *testing.T, name, marker, language string) string {
	t.Helper()
	doc, err := os.ReadFile(filepath.Join("../../docs", name))
	if err != nil {
		t.Fatal(err)
	}
	// Execute the operator's example directly so the test cannot drift from it.
	fence := "<!-- " + marker + " -->\n```" + language + "\n"
	_, after, found := strings.Cut(strings.ReplaceAll(string(doc), "\r\n", "\n"), fence)
	script, _, closed := strings.Cut(after, "\n```")
	if !found || !closed || strings.TrimSpace(script) == "" {
		t.Fatalf("docs/%s is missing the %s example", name, marker)
	}
	return script
}

func TestOfflineComparison(t *testing.T) {
	dsn := os.Getenv("XP_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("run make verify-offline for an isolated PostgreSQL registry")
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Hostname() != "127.0.0.1" || u.Path != "/xp_control_test" {
		t.Fatal("dedicated loopback test database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	script := quickStart(t, "offline-acceptance")
	root := t.TempDir()
	bin := filepath.Join(root, "xp-offline")
	build := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/xp-offline")
	build.Dir = "../.."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build operator CLI: %v\n%s", err, output)
	}

	repo, err := postgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.DB.Close()
	if err := repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	scope := xp.Scope{OrganizationID: "offline-" + rand.Text(), ProjectID: "support", EnvironmentID: "test"}
	artifactDir := filepath.Join(root, scope.OrganizationID, scope.ProjectID, scope.EnvironmentID)
	if err := os.MkdirAll(artifactDir, 0700); err != nil {
		t.Fatal(err)
	}
	blobs := fixtureBlobs(artifactDir)
	artifact := func(body []byte) xp.ArtifactReference {
		ref := xp.ArtifactReference{Digest: objectstore.Digest(body), MediaType: "application/json"}
		if err := blobs.PutObject(ctx, objectstore.Key{Family: "artifacts", Digest: ref.Digest}, body); err != nil {
			t.Fatal(err)
		}
		return ref
	}

	operatorToken, registryToken := rand.Text()+rand.Text(), rand.Text()+rand.Text()
	producerToken, runtimeToken := rand.Text()+rand.Text(), rand.Text()+rand.Text()
	const producer = "offline-runner"
	resolver := cp.DirectoryArtifacts{Root: root}
	service := &cp.Service{Repository: repo, Artifacts: resolver}
	registry := httptest.NewServer(cp.Handler{Service: service, Auth: cp.Tokens{
		sha256.Sum256([]byte(operatorToken)): {ActorID: "operator", Scope: scope, Write: true},
		sha256.Sum256([]byte(registryToken)): {ActorID: "offline-reader", Scope: scope},
	}})
	defer registry.Close()
	scopeURL := registry.URL + "/v1/organizations/" + scope.OrganizationID + "/projects/" + scope.ProjectID + "/environments/" + scope.EnvironmentID
	publish := func(method, name string, body []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, scopeURL+name, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+operatorToken)
		req.Header.Set("Content-Type", "application/json")
		response, err := registry.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusNoContent {
			t.Fatalf("publication %s failed with HTTP %d", name, response.StatusCode)
		}
	}
	publish(http.MethodPut, "", nil)
	for _, name := range []string{"pipeline", "pipeline-candidate"} {
		pipeline := example(t, "v1/examples/"+name+".json")
		pipeline["scope"] = scope
		pipelineArtifact := artifact(wire(t, map[string]any{"provider": "fixture-runtime", "revision": pipeline["pipeline_version"]}))
		for _, value := range pipeline["components"].([]any) {
			component := value.(map[string]any)
			component["artifact"] = pipelineArtifact
			if _, ok := component["configuration"]; ok {
				component["configuration"] = pipelineArtifact
			}
		}
		publish(http.MethodPost, "/pipelines", wire(t, pipeline))
	}
	evaluator := example(t, "v1/examples/evaluator.json")
	evaluator["scope"] = scope
	evaluator["implementation"] = artifact([]byte(offline.EvaluatorImplementation))
	evaluator["configuration"] = artifact([]byte(offline.EvaluatorConfiguration))
	evaluator["output_schema"] = artifact([]byte(offline.EvaluatorOutputSchema))
	publish(http.MethodPost, "/evaluators", wire(t, evaluator))
	fieldEvaluator := maps.Clone(evaluator)
	fieldEvaluator["evaluator_version"] = 2
	fieldEvaluator["implementation"] = artifact([]byte(`{"algorithm":"thinkpixel-xp-final-state-field","version":"1.0.0"}`))
	fieldEvaluator["configuration"] = artifact([]byte("{\"field\": \"ticket_status\"}\n"))
	publish(http.MethodPost, "/evaluators", wire(t, fieldEvaluator))
	schemaEvaluator := maps.Clone(evaluator)
	schemaEvaluator["evaluator_version"] = 3
	schemaEvaluator["implementation"] = artifact([]byte(`{"algorithm":"thinkpixel-xp-final-state-schema","version":"1.0.0"}`))
	schemaEvaluator["configuration"] = artifact([]byte(documentedExample(t, "offline-final-state-schema", "json")))
	publish(http.MethodPost, "/evaluators", wire(t, schemaEvaluator))
	toolCountEvaluator := maps.Clone(evaluator)
	toolCountEvaluator["evaluator_version"] = 4
	toolCountEvaluator["implementation"] = artifact([]byte(`{"algorithm":"thinkpixel-xp-tool-call-count","version":"1.0.0"}`))
	toolCountEvaluator["configuration"] = artifact([]byte(documentedExample(t, "offline-tool-call-count-config", "json")))
	publish(http.MethodPost, "/evaluators", wire(t, toolCountEvaluator))
	costEvaluator := maps.Clone(evaluator)
	costEvaluator["evaluator_version"] = 5
	costEvaluator["implementation"] = artifact([]byte(`{"algorithm":"thinkpixel-xp-trial-cost","version":"1.0.0"}`))
	costEvaluator["configuration"] = artifact([]byte(documentedExample(t, "offline-trial-cost-config", "json")))
	publish(http.MethodPost, "/evaluators", wire(t, costEvaluator))
	latencyEvaluator := maps.Clone(evaluator)
	latencyEvaluator["evaluator_version"] = 6
	latencyEvaluator["implementation"] = artifact([]byte(`{"algorithm":"thinkpixel-xp-trial-latency","version":"1.0.0"}`))
	latencyEvaluator["configuration"] = artifact([]byte(documentedExample(t, "offline-trial-latency-config", "json")))
	publish(http.MethodPost, "/evaluators", wire(t, latencyEvaluator))
	// A schema that exists on disk still cannot be loaded by reference.
	externalSchemaPath := filepath.Join(root, "external-schema.json")
	if err := os.WriteFile(externalSchemaPath, []byte(`{"type":"object"}`), 0600); err != nil {
		t.Fatal(err)
	}
	externalSchema := maps.Clone(schemaEvaluator)
	externalSchema["evaluator_version"] = 7
	externalSchema["configuration"] = artifact(wire(t, map[string]string{
		"$ref": (&url.URL{Scheme: "file", Path: externalSchemaPath}).String(),
	}))
	publish(http.MethodPost, "/evaluators", wire(t, externalSchema))
	initial := []byte(`{"ticket_status":"open"}`)
	fixture := artifact(initial)
	draft := example(t, "datasets/v1/draft.example.json")
	draft["scope"] = scope
	scenario := draft["scenarios"].([]any)[0].(map[string]any)
	const trialCount = 3
	scenario["scope"], scenario["initial_state"] = scope, fixture
	scenario["trial_count"] = trialCount
	scenario["max_turns"], scenario["max_tool_calls"], scenario["max_cost"] = 1, 0, map[string]any{"currency": "USD", "micros": 40}
	fieldScenario := maps.Clone(scenario)
	const fieldScenarioID = "check-ticket-status"
	fieldScenario["scenario_id"], fieldScenario["trial_count"] = fieldScenarioID, 1
	fieldScenario["expected_outcomes"] = map[string]any{}
	schemaScenario := maps.Clone(fieldScenario)
	const schemaScenarioID = "validate-ticket-state"
	schemaScenario["scenario_id"] = schemaScenarioID
	schemaScenario["expected_state"] = map[string]any{}
	costScenario := maps.Clone(schemaScenario)
	const costScenarioID = "check-ticket-cost"
	costScenario["scenario_id"] = costScenarioID
	latencyScenario := maps.Clone(schemaScenario)
	const latencyScenarioID = "check-ticket-latency"
	const privateState = "synthetic-private-state-value"
	const privateOutcome = "synthetic-private-outcome-value"
	latencyScenario["scenario_id"] = latencyScenarioID
	toolScenario := maps.Clone(scenario)
	const toolScenarioID = "resolve-ticket-with-tool"
	toolScenario["scenario_id"] = toolScenarioID
	toolScenario["input"] = map[string]any{"request": "Resolve synthetic ticket T-001 using the ticket status tool"}
	toolScenario["trial_count"], toolScenario["max_tool_calls"] = 1, 1
	toolScenario["expected_state"] = map[string]any{
		"workspace_artifact_digest": objectstore.Digest([]byte(`{"ticket_status":"resolved"}`)),
	}
	toolScenario["expected_outcomes"] = map[string]any{}
	toolCountScenario := maps.Clone(toolScenario)
	const toolCountScenarioID = "check-ticket-tool-count"
	toolCountScenario["scenario_id"] = toolCountScenarioID
	toolCountScenario["input"] = map[string]any{"request": "Check synthetic ticket T-001"}
	toolCountScenario["expected_state"] = map[string]any{}
	replayScenario := maps.Clone(scenario)
	const replayScenarioID = "check-ticket-by-replay"
	replayScenario["scenario_id"] = replayScenarioID
	replayScenario["input"] = map[string]any{"request": "Check the synthetic ticket using recorded lookups"}
	replayScenario["trial_count"], replayScenario["max_tool_calls"] = 1, 2
	replayScenario["expected_state"] = map[string]any{}
	replayScenario["expected_outcomes"] = map[string]any{"ticket_status": "resolved"}
	draft["scenarios"] = []any{scenario, fieldScenario, schemaScenario, toolScenario, toolCountScenario, costScenario, latencyScenario, replayScenario}
	metadata, err := (datasets.Service{Scope: scope, Blobs: blobs}).Create(ctx, wire(t, draft))
	if err != nil {
		t.Fatal(err)
	}
	publish(http.MethodPost, "/datasets", metadata)
	var published struct {
		Snapshot xp.ArtifactReference `json:"snapshot"`
	}
	if err := json.Unmarshal(metadata, &published); err != nil {
		t.Fatal(err)
	}
	// Verify the runner uses the retained fixture inside the published snapshot.
	if err := os.Remove(filepath.Join(artifactDir, strings.TrimPrefix(fixture.Digest, "sha256:"))); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	var excessiveUsage, duplicateExecution, legacyRuntime, omitDuration atomic.Bool
	type receipt struct {
		index              int64
		version, execution string
		deadline           time.Time
	}
	var dispatched sync.Map
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/offline-trials" || r.Header.Get("Authorization") != "Bearer "+runtimeToken {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
		schema := offline.RepeatedSchema + "SupportedTrial"
		if legacyRuntime.Load() {
			schema = offline.Schema + "Trial"
		}
		trial, schemaErr := contracts.Validate(schema, body)
		if schemaErr != nil && !legacyRuntime.Load() {
			trial, schemaErr = contracts.Validate(offline.TimedSchema+"Trial", body)
		}
		if err != nil || schemaErr != nil {
			if !legacyRuntime.Load() {
				t.Error("runtime received invalid wire request")
			}
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var scopeOnWire xp.Scope
		_ = json.Unmarshal(wire(t, trial["scope"]), &scopeOnWire)
		pipeline := trial["pipeline"].(map[string]any)
		version := pipeline["pipeline_version"].(json.Number).String()
		seed, err := base64.StdEncoding.Strict().DecodeString(trial["initial_state_bytes_base64"].(string))
		deadline, deadlineErr := time.Parse(time.RFC3339Nano, trial["deadline"].(string))
		index, indexErr := trial["trial_index"].(json.Number).Int64()
		cap := trial["max_cost"].(map[string]any)
		expectedScenario := scenario
		switch trial["scenario_id"] {
		case fieldScenarioID:
			expectedScenario = fieldScenario
		case schemaScenarioID:
			expectedScenario = schemaScenario
		case costScenarioID:
			expectedScenario = costScenario
		case latencyScenarioID:
			expectedScenario = latencyScenario
		}
		if err != nil || !bytes.Equal(seed, initial) || scopeOnWire != scope || deadlineErr != nil || !deadline.After(time.Now()) ||
			pipeline["pipeline_id"] != "support" || version != "1" && version != "2" ||
			trial["dataset"].(map[string]any)["digest"] != published.Snapshot.Digest ||
			trial["initial_state"].(map[string]any)["digest"] != fixture.Digest ||
			trial["scenario_id"] != expectedScenario["scenario_id"] || indexErr != nil || index < 0 || index >= int64(expectedScenario["trial_count"].(int)) ||
			!contracts.EqualValue(trial["input"], expectedScenario["input"]) ||
			trial["max_turns"] != json.Number("1") || trial["max_tool_calls"] != json.Number("0") ||
			cap["currency"] != "USD" || cap["micros"] != json.Number("40") {
			t.Error("runtime received mismatched trial inputs, identity, deadline or caps")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		calls.Add(1)
		// Each request gets fresh state. This external fixture simulates two
		// immutable runtime treatments without adding a mode to the XP binary.
		var state map[string]any
		_ = json.Unmarshal(seed, &state)
		outcomes := map[string]any{"resolved": version == "1"}
		cost := maps.Clone(cap)
		if version == "1" {
			state["ticket_status"] = "resolved"
		}
		switch trial["scenario_id"] {
		case fieldScenarioID:
			state["attempts"] = 1
			if version == "2" {
				state["ticket_status"] = "pending"
			}
		case schemaScenarioID:
			if version == "2" {
				state["ticket_status"] = 7
			}
		case costScenarioID:
			state, outcomes = map[string]any{}, map[string]any{}
			cost["micros"] = map[string]int{"1": 10, "2": 25}[version]
		case latencyScenarioID:
			state = map[string]any{"ticket_details": privateState}
			outcomes = map[string]any{"receipt_notes": privateOutcome}
		}
		toolCalls := 0
		if excessiveUsage.Load() && index == 1 {
			toolCalls = 1
		}
		execution := rand.Text()
		if duplicateExecution.Load() && version == "1" {
			execution = "reused-execution"
		}
		if _, loaded := dispatched.LoadOrStore(trial["trial_id"], receipt{index, version, execution, deadline}); loaded {
			t.Error("a trial ID was dispatched twice")
		}
		w.Header().Set("Content-Type", "application/json")
		terminal := map[string]any{
			"schema_version": "1.0.0", "scope": scope, "trial_id": trial["trial_id"], "execution_id": execution,
			"pipeline": pipeline, "initial_state_digest": fixture.Digest, "turns": 1, "tool_calls": toolCalls,
			"cost": cost, "status": "completed", "final_state": state, "outcomes": outcomes,
		}
		if trial["schema_version"] == "1.3.0" {
			terminal["schema_version"] = "1.3.0"
			if !omitDuration.Load() {
				terminal["duration_ms"] = map[string]int{"1": 400, "2": 650}[version]
			}
		}
		_ = json.NewEncoder(w).Encode(terminal)
	}))
	defer runtime.Close()

	outbox, err := backbone.Open(filepath.Join(root, "outbox.db"), scope, "outbox", backbone.SpoolLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer outbox.Close()
	var rejectIngress atomic.Bool
	handler := backbone.Handler{Scope: scope, Auth: cp.Tokens{
		sha256.Sum256([]byte(producerToken)): {ActorID: producer, Scope: scope, Write: true},
	}, Outbox: outbox}
	events := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rejectIngress.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer events.Close()

	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XP_ORGANIZATION_ID", scope.OrganizationID)
	t.Setenv("XP_PROJECT_ID", scope.ProjectID)
	t.Setenv("XP_ENVIRONMENT_ID", scope.EnvironmentID)
	t.Setenv("XP_ARTIFACT_BACKEND", "directory")
	t.Setenv("XP_ARTIFACT_ROOT", root)
	t.Setenv("XP_ALLOW_LOOPBACK_HTTP", "1")
	t.Setenv("XP_OFFLINE_PRODUCER_ID", producer)
	t.Setenv("XP_OFFLINE_REQUEST_TIMEOUT", "")
	t.Setenv("XP_OFFLINE_TRIAL_TIMEOUT", "")
	t.Setenv("XP_OFFLINE_RETAIN_TRAJECTORY", "")
	for _, endpoint := range []struct{ name, url, token string }{
		{"CONTROL", registry.URL, registryToken}, {"RUNTIME", runtime.URL, runtimeToken}, {"EVENTS", events.URL, producerToken},
	} {
		file := filepath.Join(root, endpoint.name+".token")
		if err := os.WriteFile(file, []byte(endpoint.token), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("XP_OFFLINE_"+endpoint.name+"_URL", endpoint.url)
		t.Setenv("XP_OFFLINE_"+endpoint.name+"_TOKEN_FILE", file)
	}

	workDir := t.TempDir()
	request := filepath.Join(workDir, "run.json")
	if !t.Run("operator quick start", func(t *testing.T) {
		dir := filepath.Join(workDir, "compare-001")
		command := exec.CommandContext(ctx, "sh", "-eu", "-c", script)
		command.Dir = workDir
		output, err := command.Output()
		if err != nil {
			if exit, ok := err.(*exec.ExitError); ok {
				t.Fatalf("quick start exited unsuccessfully: %s\n%s", exit.Stderr, output)
			}
			t.Fatal(err)
		}
		inbox, err := backbone.Open(filepath.Join(root, "inbox.db"), scope, "inbox", backbone.InboxLimits())
		if err != nil {
			t.Fatal(err)
		}
		defer inbox.Close()
		decoder := json.NewDecoder(bytes.NewReader(output))
		var savedEvents [][]byte
		executions := make(map[string]bool)
		var deadline time.Time
		for i := range 2 * trialCount {
			index := int64(i / 2)
			arm := []string{"control", "candidate"}[i%2]
			stem := arm
			if index != 0 {
				stem = fmt.Sprintf("%s-%03d", arm, index)
			}
			var result offline.Result
			pipeline := xp.PipelineReference{PipelineID: "support", PipelineVersion: int64(i%2 + 1)}
			if err := decoder.Decode(&result); err != nil || result.Arm != arm || !result.Accepted || result.Status != "completed" ||
				result.TrialIndex != index || result.Pipeline != pipeline || result.Dataset.Digest != published.Snapshot.Digest ||
				result.ScenarioID != scenario["scenario_id"] || result.ExecutionID == "" || executions[result.ExecutionID] ||
				result.Score == nil || *result.Score != (arm == "control") {
				t.Fatalf("unexpected summary for %s: %s (%v)", stem, output, err)
			}
			dispatchedTrial, found := dispatched.Load(result.TrialID)
			if !found {
				t.Fatalf("missing runtime dispatch for %s", stem)
			}
			attempt := dispatchedTrial.(receipt)
			if attempt.index != index || attempt.version != fmt.Sprint(pipeline.PipelineVersion) ||
				attempt.execution != result.ExecutionID || !attempt.deadline.After(deadline) {
				t.Fatalf("runtime dispatch did not match %s or use a fresh deadline", stem)
			}
			deadline = attempt.deadline
			executions[result.ExecutionID] = true
			event, err := os.ReadFile(filepath.Join(dir, stem+".json"))
			if err != nil {
				t.Fatal(err)
			}
			savedEvents = append(savedEvents, bytes.TrimSpace(event))
			intent, err := os.ReadFile(filepath.Join(dir, stem+".trial.json"))
			var trial offline.Result
			if err != nil || json.Unmarshal(intent, &trial) != nil || trial.TrialID != result.TrialID ||
				trial.TrialIndex != index || trial.Pipeline != pipeline || trial.ExecutionID != "" {
				t.Fatal("saved dispatch identity did not match the trial")
			}
			retained, found, err := outbox.Get(result.EventID)
			if err != nil || !found || !bytes.Equal(event, retained.Body) || bytes.Contains(event, initial) {
				t.Fatal("saved evidence did not match durable ingress or retained fixture bytes")
			}
			parsed, err := backbone.Parse(event)
			if err != nil {
				t.Fatal(err)
			}
			var evaluation struct {
				Payload struct {
					Status string `json:"status"`
					Score  *bool  `json:"score"`
					Target struct {
						ExecutionID string               `json:"execution_id"`
						TrialIndex  *int64               `json:"trial_index"`
						Pipeline    xp.PipelineReference `json:"pipeline"`
						Dataset     xp.ArtifactReference `json:"dataset"`
						ScenarioID  string               `json:"scenario_id"`
					} `json:"target"`
				} `json:"payload"`
			}
			if err := json.Unmarshal(event, &evaluation); err != nil || parsed.ID() != result.EventID ||
				evaluation.Payload.Status != result.Status || evaluation.Payload.Score == nil ||
				*evaluation.Payload.Score != *result.Score {
				t.Fatalf("%s evaluation did not match the summary: %v", stem, err)
			}
			target := evaluation.Payload.Target
			if target.TrialIndex == nil || *target.TrialIndex != index || target.Pipeline != pipeline ||
				target.Dataset.Digest != result.Dataset.Digest || target.ScenarioID != result.ScenarioID || target.ExecutionID != result.ExecutionID {
				t.Fatalf("%s evidence target did not match the dispatched trial", stem)
			}
			if err := inbox.Accept(ctx, parsed.Subject(), event); err != nil {
				t.Fatal(err)
			}
			t.Logf("%s completed with score %t and durable ingress custody", stem, *result.Score)
		}
		for range savedEvents {
			var inspected json.RawMessage
			if err := decoder.Decode(&inspected); err != nil {
				t.Fatal("quick start did not display all saved evaluation envelopes")
			}
			position := slices.IndexFunc(savedEvents, func(event []byte) bool { return bytes.Equal(inspected, event) })
			if position == -1 {
				t.Fatal("quick start did not display a distinct saved evaluation envelope")
			}
			savedEvents[position] = nil
		}
		if err := decoder.Decode(new(any)); err != io.EOF || calls.Load() != 2*trialCount {
			t.Fatal("expected the published number of trials per arm")
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 4*trialCount {
			t.Fatalf("expected one intent and one event per trial: %v", err)
		}
		projection, err := ledger.Open(filepath.Join(root, "projection.db"), scope, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		defer projection.Close()
		engine := ledger.Engine{Source: inbox, Repository: projection, Registry: controladapter.Registry{Service: service}, Artifacts: controladapter.ArtifactReader{Resolver: resolver}}
		if err := engine.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		view, err := projection.Load()
		if err != nil || len(view.Facts) != 2*trialCount || len(view.Units) != 0 {
			t.Fatalf("offline results should reconcile without online analysis units: %v", err)
		}
		for _, fact := range view.Facts {
			if fact.State != "valid" {
				t.Fatalf("evaluation fact did not reconcile: %+v", fact)
			}
		}
	}) {
		return
	}
	t.Run("model judge quick start", func(t *testing.T) {
		qualifyJudge(t, ctx, scope, filepath.Join(workDir, "compare-001"), outbox, artifact, publish, &rejectIngress)
	})
	t.Run("decision tree judge quick start", func(t *testing.T) {
		qualifyDecisionTree(t, ctx, filepath.Join(workDir, "compare-001", "control.json"), outbox, artifact, operatorToken)
	})
	checkEvaluatorExample := func(t *testing.T, marker, scenarioID, resultsDir string, version int64) string {
		t.Helper()
		dir := t.TempDir()
		command := exec.CommandContext(ctx, "sh", "-eu", "-c", quickStart(t, marker))
		command.Dir = dir
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("quick start failed: %s (%v)", output, err)
		}
		decoder := json.NewDecoder(bytes.NewReader(output))
		arms := []string{"control", "candidate"}
		var events [2][]byte
		for i, arm := range arms {
			var result offline.Result
			if err := decoder.Decode(&result); err != nil || result.Arm != arm || result.TrialIndex != 0 || result.ScenarioID != scenarioID ||
				result.Status != "completed" || !result.Accepted || result.Score == nil || *result.Score != (i == 0) {
				t.Fatalf("unexpected %s result: %s (%v)", arm, output, err)
			}
			saved, err := os.ReadFile(filepath.Join(dir, resultsDir, arm+".json"))
			if err != nil {
				t.Fatal(err)
			}
			retained, found, err := outbox.Get(result.EventID)
			if err != nil || !found || !bytes.Equal(saved, retained.Body) {
				t.Fatalf("%s evaluation did not match durable ingress custody: %v", arm, err)
			}
			var envelope struct {
				Payload struct {
					EvaluationID string `json:"evaluation_id"`
					Status       string `json:"status"`
					Score        *bool  `json:"score"`
					Evaluator    struct {
						ID      string `json:"evaluator_id"`
						Version int64  `json:"evaluator_version"`
					} `json:"evaluator"`
				} `json:"payload"`
			}
			if err := json.Unmarshal(saved, &envelope); err != nil || envelope.Payload.EvaluationID == "" ||
				envelope.Payload.EvaluationID != result.EvaluationID || envelope.Payload.Status != "completed" ||
				envelope.Payload.Score == nil || *envelope.Payload.Score != (i == 0) ||
				envelope.Payload.Evaluator.ID != "state-check" || envelope.Payload.Evaluator.Version != version {
				t.Fatalf("%s evidence did not identify state-check version %d and its score: %v", arm, version, err)
			}
			events[i] = bytes.TrimSpace(saved)
		}
		for i, arm := range arms {
			var displayed json.RawMessage
			if err := decoder.Decode(&displayed); err != nil || !bytes.Equal(displayed, events[i]) {
				t.Fatalf("quick start did not display %s evidence: %v", arm, err)
			}
		}
		if decoder.Decode(new(any)) != io.EOF {
			t.Fatal("expected one evaluation per arm")
		}
		return dir
	}
	t.Run("final-state field quick start", func(t *testing.T) {
		before := calls.Load()
		dir := checkEvaluatorExample(t, "offline-field-acceptance", fieldScenarioID, "field-compare-001", 2)
		if calls.Load() != before+2 {
			t.Fatal("expected one field evaluation per arm")
		}

		// Run the same scenario and pipelines with the immutable exact evaluator.
		original, err := os.ReadFile(filepath.Join(dir, "field-run.json"))
		if err != nil {
			t.Fatal(err)
		}
		exactRun := filepath.Join(dir, "exact-run.json")
		if err := os.WriteFile(exactRun, bytes.Replace(original, []byte(`"evaluator_version": 2`), []byte(`"evaluator_version": 1`), 1), 0600); err != nil {
			t.Fatal(err)
		}
		output, err := exec.CommandContext(ctx, bin, "run", exactRun, filepath.Join(dir, "exact-results")).CombinedOutput()
		if err != nil {
			t.Fatalf("exact comparison failed: %s (%v)", output, err)
		}
		decoder := json.NewDecoder(bytes.NewReader(output))
		for _, arm := range []string{"control", "candidate"} {
			var result offline.Result
			if err := decoder.Decode(&result); err != nil || result.Arm != arm || result.Status != "completed" ||
				!result.Accepted || result.Score == nil || *result.Score {
				t.Fatalf("exact comparison should score %s false with extra fields: %s (%v)", arm, output, err)
			}
		}
		if decoder.Decode(new(any)) != io.EOF || calls.Load() != before+4 {
			t.Fatal("expected one exact evaluation per arm")
		}
	})
	t.Run("final-state schema quick start", func(t *testing.T) {
		before := calls.Load()
		dir := checkEvaluatorExample(t, "offline-schema-acceptance", schemaScenarioID, "schema-compare-001", 3)
		if calls.Load() != before+2 {
			t.Fatal("expected one schema evaluation per arm")
		}
		original, err := os.ReadFile(filepath.Join(dir, "schema-run.json"))
		if err != nil {
			t.Fatal(err)
		}
		externalRun := filepath.Join(dir, "external-schema-run.json")
		if err := os.WriteFile(externalRun, bytes.Replace(original, []byte(`"evaluator_version": 3`), []byte(`"evaluator_version": 7`), 1), 0600); err != nil {
			t.Fatal(err)
		}
		output, err := exec.CommandContext(ctx, bin, "run", externalRun, filepath.Join(dir, "external-schema-results")).CombinedOutput()
		if err == nil || !bytes.Contains(output, []byte("requires a valid self-contained JSON Schema")) || calls.Load() != before+2 {
			t.Fatalf("schema with an external reference should fail before dispatch: %s (%v)", output, err)
		}
	})
	t.Run("tool-call count quick start", func(t *testing.T) {
		server, trials, _ := startToolComparison(t, ctx, t.TempDir(), scope, registry.URL, registryToken, runtimeToken, initial, [2]string{"resolved", ""})
		t.Setenv("XP_OFFLINE_RUNTIME_URL", server.URL)
		checkEvaluatorExample(t, "offline-tool-call-count-acceptance", toolCountScenarioID, "tool-count-compare-001", 4)
		for i, trial := range trials {
			workspace := trial.workspace.Load()
			if workspace == nil {
				t.Fatalf("pipeline version %d did not initialize a Workspace", i+1)
			}
			state, err := os.ReadFile(filepath.Join(*workspace, "ticket.json"))
			want := []string{`{"ticket_status":"resolved"}`, string(initial)}[i]
			if err != nil || string(state) != want {
				t.Fatalf("pipeline version %d did not leave the expected Workspace state: %v", i+1, err)
			}
		}
	})
	t.Run("trial cost quick start", func(t *testing.T) {
		before := calls.Load()
		dir := checkEvaluatorExample(t, "offline-trial-cost-acceptance", costScenarioID, "cost-compare-001", 5)
		if browser := os.Getenv("XP_OFFLINE_BROWSER"); browser != "" {
			report := exec.CommandContext(ctx, "sh", "-eu", "-c", quickStart(t, "offline-comparison-browser"))
			report.Dir = dir
			if output, err := report.CombinedOutput(); err != nil {
				t.Fatalf("comparison view quick start failed: %s (%v)", output, err)
			}
			command := exec.CommandContext(ctx, "node", "comparison_browser.mjs", browser, filepath.Join(dir, "cost-compare-001"))
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("comparison browser failed: %s (%v)", output, err)
			}
		}
		if calls.Load() != before+2 {
			t.Fatal("expected one cost evaluation per arm")
		}
	})
	t.Run("trial latency quick start", func(t *testing.T) {
		before := calls.Load()
		dir := checkEvaluatorExample(t, "offline-trial-latency-acceptance", latencyScenarioID, "latency-compare-001", 6)
		if calls.Load() != before+2 {
			t.Fatal("expected one latency evaluation per arm")
		}
		run := filepath.Join(dir, "latency-run.json")
		body, err := os.ReadFile(run)
		if err != nil {
			t.Fatal(err)
		}
		legacy := filepath.Join(dir, "legacy-run.json")
		if err := os.WriteFile(legacy, bytes.Replace(body, []byte(`"1.3.0"`), []byte(`"1.1.0"`), 1), 0600); err != nil {
			t.Fatal(err)
		}
		output, err := exec.CommandContext(ctx, bin, "run", legacy, filepath.Join(dir, "legacy-results")).CombinedOutput()
		if err == nil || !bytes.Contains(output, []byte("latency evaluator requires an offline 1.3.0 run")) || calls.Load() != before+2 {
			t.Fatalf("latency evaluation with a legacy run must fail before dispatch: %s (%v)", output, err)
		}
		omitDuration.Store(true)
		defer omitDuration.Store(false)
		results := filepath.Join(dir, "invalid-receipt")
		output, err = exec.CommandContext(ctx, bin, "run", run, results).Output()
		var result offline.Result
		if err == nil || json.Unmarshal(output, &result) != nil || result.Status != "unconfirmed" ||
			result.FailureCode != "runtime_terminal_rejected" || result.Score != nil || calls.Load() != before+3 {
			t.Fatalf("missing receipt duration must stop dispatch without a score: %s (%v)", output, err)
		}
		if entries, err := os.ReadDir(results); err != nil || len(entries) != 1 || entries[0].Name() != "control.trial.json" {
			t.Fatal("missing receipt duration left evaluation evidence")
		}
	})
	t.Run("retained trajectory quick start", func(t *testing.T) {
		if os.Getenv("XP_TEST_S3") != "1" {
			t.Skip("run make verify-offline for a disposable RustFS bucket")
		}
		endpoint, err := url.Parse(os.Getenv("XP_S3_ENDPOINT"))
		if err != nil || endpoint.Hostname() != "127.0.0.1" || os.Getenv("XP_S3_BUCKET") != "xp-storage-compatibility" {
			t.Fatal("dedicated loopback RustFS bucket required")
		}
		client, err := s3.FromEnvironment()
		if err != nil {
			t.Fatal(err)
		}
		objects, err := client.ForScope(scope)
		if err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(artifactDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			body, err := os.ReadFile(filepath.Join(artifactDir, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			key := objectstore.Key{Family: "artifacts", Digest: "sha256:" + entry.Name()}
			if err := objects.PutObject(ctx, key, body); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("XP_ARTIFACT_BACKEND", "s3")
		dir := t.TempDir()
		before := calls.Load()
		command := exec.CommandContext(ctx, "sh", "-eu", "-c", quickStart(t, "offline-trajectory-acceptance"))
		command.Dir = dir
		output, err := command.CombinedOutput()
		if err != nil || calls.Load() != before+2 {
			t.Fatalf("trajectory quick start: %s (%v)", output, err)
		}
		decoder := json.NewDecoder(bytes.NewReader(output))
		var results [2]offline.Result
		for i, arm := range []string{"control", "candidate"} {
			result := &results[i]
			if err := decoder.Decode(result); err != nil || result.Arm != arm || !result.Accepted || result.Status != "completed" ||
				result.EvaluationID == "" || result.Score == nil || *result.Score != (i == 0) {
				t.Fatalf("invalid %s trial summary: %s (%v)", arm, output, err)
			}
		}
		var evaluations [2][]byte
		var digests [2]string
		for i, result := range results {
			saved, err := os.ReadFile(filepath.Join(dir, "trajectory-compare-001", result.Arm+".json"))
			retained, found, readErr := outbox.Get(result.EventID)
			if err != nil || readErr != nil || !found || !bytes.Equal(saved, retained.Body) {
				t.Fatal("saved trajectory evaluation did not match durable ingress")
			}
			evaluations[i] = saved
			var envelope struct {
				Payload struct {
					EvaluationID string                 `json:"evaluation_id"`
					Artifacts    []xp.ArtifactReference `json:"artifacts"`
				} `json:"payload"`
			}
			if json.Unmarshal(saved, &envelope) != nil || envelope.Payload.EvaluationID != result.EvaluationID || len(envelope.Payload.Artifacts) != 1 {
				t.Fatal("expected exactly one trajectory reference on each evaluation")
			}
			ref := envelope.Payload.Artifacts[0]
			if ref.MediaType != "application/vnd.thinkpixel.xp.trajectory-summary+json" || ref.Locator != nil {
				t.Fatal("trajectory references must carry only media type and digest")
			}
			digests[i] = ref.Digest
			stored, err := objects.GetObject(ctx, objectstore.Key{Family: "artifacts", Digest: ref.Digest})
			var downloaded json.RawMessage
			if err != nil || decoder.Decode(&downloaded) != nil || !bytes.Equal(downloaded, stored) || objectstore.Digest(stored) != ref.Digest {
				t.Fatalf("retrieved %s bytes did not match the retained digest: %v", result.Arm, err)
			}
			want := map[string]any{
				"schema_version": "1.0.0", "evaluation_id": result.EvaluationID, "arm": result.Arm,
				"status": "completed", "turns": json.Number("1"), "tool_calls": json.Number("0"),
				"cost": map[string]any{"currency": "USD", "micros": json.Number("40")}, "duration_ms": [...]json.Number{"400", "650"}[i],
			}
			summary, err := contracts.Validate("urn:thinkpixel:xp:offline:trajectory-summary:1.0.0", stored)
			if err != nil || !contracts.EqualValue(summary, want) {
				t.Fatalf("%s summary must contain only the expected redacted trajectory fields", result.Arm)
			}
		}
		if decoder.Decode(new(any)) != io.EOF || digests[0] == digests[1] {
			t.Fatal("expected exactly two distinct trajectory summaries")
		}
		// A hash-valid summary from the other arm must not resolve for this evaluation.
		swapped := filepath.Join(dir, "swapped.json")
		if err := os.WriteFile(swapped, bytes.Replace(evaluations[0], []byte(digests[0]), []byte(digests[1]), 1), 0600); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.CommandContext(ctx, bin, "trajectory", swapped).Output(); err == nil || len(output) != 0 {
			t.Fatal("an unrelated trajectory was exposed")
		}
		t.Run("different scope", func(t *testing.T) {
			t.Setenv("XP_PROJECT_ID", "different-project")
			if output, err := exec.CommandContext(ctx, bin, "trajectory", filepath.Join(dir, "trajectory-compare-001", "control.json")).Output(); err == nil || len(output) != 0 {
				t.Fatal("trajectory lookup allowed an evaluation from another scope")
			}
		})
		t.Run("storage refuses retention", func(t *testing.T) {
			proxy := httputil.NewSingleHostReverseProxy(endpoint)
			readOnly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				proxy.ServeHTTP(w, r)
			}))
			defer readOnly.Close()
			t.Setenv("XP_S3_ENDPOINT", readOnly.URL)
			t.Setenv("XP_OFFLINE_RETAIN_TRAJECTORY", "1")
			resultsDir := filepath.Join(dir, "storage-refused")
			before := calls.Load()
			command := exec.CommandContext(ctx, bin, "run", filepath.Join(dir, "trajectory-run.json"), resultsDir)
			output, err := command.Output()
			exit, failed := err.(*exec.ExitError)
			var result offline.Result
			if !failed || !bytes.Contains(exit.Stderr, []byte("could not retain trajectory summary")) || calls.Load() != before+1 ||
				json.Unmarshal(output, &result) != nil || result.Status != "completed" || result.Accepted {
				t.Fatalf("storage refusal must stop dispatch after the first confirmed trial: %s (%v)", output, err)
			}
			entries, err := os.ReadDir(resultsDir)
			if err != nil || len(entries) != 1 || entries[0].Name() != "control.trial.json" {
				t.Fatal("storage refusal must leave only the durable trial intent")
			}
			if _, found, err := outbox.Get(result.EventID); err != nil || found {
				t.Fatal("an evaluation reached ingress without its trajectory artifact")
			}
		})
	})
	t.Run("tool-enabled quick start", func(t *testing.T) {
		dir := t.TempDir()
		server, trials, traces := startToolComparison(t, ctx, dir, scope, registry.URL, registryToken, runtimeToken, initial, [2]string{"resolved", "pending"})
		t.Setenv("XP_OFFLINE_RUNTIME_URL", server.URL)
		cmd := exec.CommandContext(ctx, "sh", "-eu", "-c", quickStart(t, "offline-tool-acceptance"))
		cmd.Dir = dir
		output, err := cmd.Output()
		if err != nil {
			t.Fatalf("tool-enabled quick start failed: %s (%v)", output, err)
		}
		decoder := json.NewDecoder(bytes.NewReader(output))
		spans := traces.GetSpans()
		if len(spans) != 2 || spans[0].SpanContext.TraceID() == spans[1].SpanContext.TraceID() {
			t.Fatal("expected an independent exported runtime trace per arm")
		}
		for i, arm := range []string{"control", "candidate"} {
			var result offline.Result
			pipeline := xp.PipelineReference{PipelineID: "support", PipelineVersion: int64(i + 1)}
			if err := decoder.Decode(&result); err != nil || result.Arm != arm || result.Pipeline != pipeline ||
				result.ScenarioID != toolScenarioID || result.Dataset.Digest != published.Snapshot.Digest || result.TrialIndex != 0 ||
				!result.Accepted || result.Status != "completed" || result.Score == nil || *result.Score != (i == 0) {
				t.Fatalf("unexpected %s tool trial summary: %s", arm, output)
			}
			trial := trials[i]
			workspace := trial.workspace.Load()
			if workspace == nil || result.ExecutionID != trial.execution {
				t.Fatal("tool trial did not have an isolated Workspace and matching execution")
			}
			state, err := os.ReadFile(filepath.Join(*workspace, "ticket.json"))
			want := []string{`{"ticket_status":"resolved"}`, `{"ticket_status":"pending"}`}[i]
			if err != nil || string(state) != want {
				t.Fatalf("%s Workspace was not changed exactly once: %v", arm, err)
			}
			saved, err := os.ReadFile(filepath.Join(dir, "tool-compare-001", arm+".json"))
			retained, ok, readErr := outbox.Get(result.EventID)
			if err != nil || readErr != nil || !ok || !bytes.Equal(retained.Body, saved) || bytes.Contains(saved, []byte("ticket_status")) {
				t.Fatalf("%s evaluation envelope did not match durable ingress custody", arm)
			}
			var envelope struct {
				Payload struct {
					EvaluationID string `json:"evaluation_id"`
				} `json:"payload"`
				Trace struct {
					TraceID string `json:"trace_id"`
					SpanID  string `json:"span_id"`
				} `json:"trace"`
			}
			if json.Unmarshal(saved, &envelope) != nil || envelope.Payload.EvaluationID == "" {
				t.Fatal("missing evaluation identity")
			}
			lookup := exec.CommandContext(ctx, "sh", "-eu", "-c", quickStart(t, "offline-trace-acceptance"))
			lookup.Dir = dir
			lookup.Env = append(os.Environ(), "EVALUATION_ID="+envelope.Payload.EvaluationID)
			body, err := lookup.CombinedOutput()
			var link struct {
				EvaluationID string `json:"evaluation_id"`
				ExecutionID  string `json:"execution_id"`
				TraceID      string `json:"trace_id"`
				SpanID       string `json:"span_id"`
			}
			span := spans[i].SpanContext
			if err != nil || json.Unmarshal(body, &link) != nil || link.EvaluationID != envelope.Payload.EvaluationID ||
				link.ExecutionID != trial.execution || link.TraceID != span.TraceID().String() || link.SpanID != span.SpanID().String() ||
				link.TraceID != envelope.Trace.TraceID || link.SpanID != envelope.Trace.SpanID {
				t.Fatalf("%s evaluation did not resolve to its exported runtime span: %s (%v)", arm, body, err)
			}
		}
		for _, arm := range []string{"control", "candidate"} {
			var inspected json.RawMessage
			saved, err := os.ReadFile(filepath.Join(dir, "tool-compare-001", arm+".json"))
			if err != nil || decoder.Decode(&inspected) != nil || !bytes.Equal(inspected, bytes.TrimSpace(saved)) {
				t.Fatalf("quick start did not display %s evidence", arm)
			}
		}
		if decoder.Decode(new(any)) != io.EOF {
			t.Fatal("unexpected output after the tool evaluation envelopes")
		}
	})
	t.Run("recorded tool replay quick start", func(t *testing.T) {
		verifyReplay(t, ctx, scope, published.Snapshot, fixture, replayScenarioID, runtimeToken, initial, artifact, outbox)
	})
	t.Run("ingress failure preserves the event and stops dispatch", func(t *testing.T) {
		rejectIngress.Store(true)
		defer rejectIngress.Store(false)
		before := calls.Load()
		dir := filepath.Join(root, "ingress-unavailable")
		output, err := exec.CommandContext(ctx, bin, "run", request, dir).Output()
		var result offline.Result
		if err == nil || json.Unmarshal(output, &result) != nil || result.Accepted || result.EventID == "" || calls.Load() != before+1 {
			t.Fatalf("expected one retained unacknowledged result: %s (%v)", output, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "control.json")); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("later receipt violations preserve earlier evidence and stop dispatch", func(t *testing.T) {
		for _, test := range []struct {
			name, code, status string
			switchOn           *atomic.Bool
			accepted           bool
		}{
			{"over cap", "trial_limit_mismatch", "failed", &excessiveUsage, true},
			{"reused execution ID", "runtime_terminal_rejected", "unconfirmed", &duplicateExecution, false},
		} {
			t.Run(test.name, func(t *testing.T) {
				test.switchOn.Store(true)
				defer test.switchOn.Store(false)
				before := calls.Load()
				dir := filepath.Join(t.TempDir(), "comparison")
				output, err := exec.CommandContext(ctx, bin, "run", request, dir).Output()
				decoder := json.NewDecoder(bytes.NewReader(output))
				for _, arm := range []string{"control", "candidate"} {
					var result offline.Result
					if err := decoder.Decode(&result); err != nil || result.Arm != arm ||
						result.TrialIndex != 0 || !result.Accepted || result.Status != "completed" {
						t.Fatalf("index zero evidence should be preserved: %s (%v)", output, err)
					}
				}
				var result offline.Result
				if err == nil || decoder.Decode(&result) != nil || result.TrialIndex != 1 || result.Arm != "control" ||
					result.Accepted != test.accepted || result.Status != test.status || result.Score != nil ||
					result.FailureCode != test.code || decoder.Decode(new(any)) != io.EOF || calls.Load() != before+3 {
					t.Fatalf("expected dispatch to stop after the invalid receipt: %s (%v)", output, err)
				}
				entries, err := os.ReadDir(dir)
				want := 5
				if test.accepted {
					want++
				}
				if err != nil || len(entries) != want {
					t.Fatalf("unexpected retained evidence after invalid receipt: %v", err)
				}
			})
		}
	})
	t.Run("legacy run works against a legacy adapter", func(t *testing.T) {
		legacyRuntime.Store(true)
		defer legacyRuntime.Store(false)
		modern, err := os.ReadFile(request)
		if err != nil {
			t.Fatal(err)
		}
		legacy := filepath.Join(workDir, "legacy.json")
		if err := os.WriteFile(legacy, bytes.Replace(modern, []byte(`"1.1.0"`), []byte(`"1.0.0"`), 1), 0600); err != nil {
			t.Fatal(err)
		}
		before := calls.Load()
		dir := filepath.Join(root, "legacy")
		output, err := exec.CommandContext(ctx, bin, "run", legacy, dir).Output()
		if err != nil || calls.Load() != before+2 {
			t.Fatalf("expected only one trial per arm with a legacy request: %s (%v)", output, err)
		}
		for _, arm := range []string{"control", "candidate"} {
			if _, err := os.Stat(filepath.Join(dir, arm+".json")); err != nil {
				t.Fatal(err)
			}
		}
		dir = filepath.Join(root, "unsupported-repeat")
		output, err = exec.CommandContext(ctx, bin, "run", request, dir).Output()
		var result offline.Result
		if err == nil || json.Unmarshal(output, &result) != nil || result.Status != "unconfirmed" ||
			result.ExecutionID != "" || result.EventID != "" || calls.Load() != before+2 {
			t.Fatalf("a legacy adapter must reject a repeated comparison before execution: %s (%v)", output, err)
		}
	})
	t.Run("runtime denial creates no execution evidence", func(t *testing.T) {
		file := filepath.Join(root, "wrong-runtime.token")
		if err := os.WriteFile(file, []byte(rand.Text()), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("XP_OFFLINE_RUNTIME_TOKEN_FILE", file)
		before := calls.Load()
		dir := filepath.Join(root, "denied")
		output, err := exec.CommandContext(ctx, bin, "run", request, dir).Output()
		var result offline.Result
		if err == nil || json.Unmarshal(output, &result) != nil || result.Status != "unconfirmed" ||
			result.ExecutionID != "" || result.EventID != "" || result.FailureCode != "runtime_unconfirmed" || calls.Load() != before {
			t.Fatalf("expected an unconfirmed trial without an execution claim: %s (%v)", output, err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "control.trial.json" {
			t.Fatal("runtime denial left evaluation evidence")
		}
	})
}
