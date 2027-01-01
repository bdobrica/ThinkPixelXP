package integration

import (
	"bytes"
	"context"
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

	"github.com/nats-io/nats.go/jetstream"

	connection "thinkpixelxp/backbone/natsjs"
	"thinkpixelxp/breakers"
	breakernats "thinkpixelxp/breakers/natsjs"
	"thinkpixelxp/contracts"
	"thinkpixelxp/objectstore"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/localstore"
)

func TestServingBreakerQuickStart(t *testing.T) {
	testServingBreaker(t, "")
}

func TestSharedServingBreakerQuickStart(t *testing.T) {
	url := os.Getenv("XP_TEST_NATS_URL")
	if url == "" {
		t.Skip("make verify-nats supplies a disposable broker")
	}
	testServingBreaker(t, url)
}

func testServingBreaker(t *testing.T, natsURL string) {
	t.Helper()
	dir := t.TempDir()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	guide := filepath.Join(root, "docs/breakers.md")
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
		checkOnly := turn["input"] == "Check the sample ticket." && natsURL != ""
		if json.Unmarshal(payload, &pin) != nil || pin.Scope != scope || pin.Pipeline != pipeline || pin.MaxCost != 40 ||
			turn["manifest_digest"] != objectstore.Digest(manifestBody) ||
			!checkOnly && turn["input"] != "Summarize the sample ticket." {
			t.Error("runtime rejected the independent lane binding")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		run := stopReceipt{id: turn["execution_id"].(string)}
		defer func() { stopped <- run }()

		// The fixture provider charges one micro per output token. Bind each
		// reservation to the output ceiling sent to the provider.
		var reserved int64
		steps := []struct {
			id          string
			outputLimit int64
		}{{"first-model", 10}, {"second-model", 15}}
		if checkOnly {
			steps = steps[:1]
		}
		var reply []byte
		for _, step := range steps {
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
			reply, err = io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != http.StatusOK {
				t.Error("fixture provider rejected the admitted call")
				return
			}
		}
		if !checkOnly {
			t.Error("both model calls reached the provider")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schema_version": turn["schema_version"], "execution_purpose": turn["execution_purpose"],
			"execution_id": run.id, "scope": scope, "pipeline": pipeline, "manifest_digest": turn["manifest_digest"],
			"outcome": "completed", "reply": string(reply), "cost": map[string]any{"currency": "USD", "micros": reserved},
			"duration_ms": 1,
		})
	}))
	defer runtime.Close()

	credential := fixtureCredentials(t, dir)
	serveFile, inspectFile := credential("serve"), credential("inspect")
	assignmentPath := filepath.Join(dir, "assignments.db")
	storePath := filepath.Join(dir, "breaker.db")
	breakerConfig := map[string]any{
		"policy_file": policyFile, "snapshot_file": snapshotFile, "eligibility_file": subjectFile,
		"assignment_path": assignmentPath, "store_path": storePath,
		"runtime_actor_id": "serving-runtime", "operator_actor_id": "xp-operator",
	}
	var resumeFile string
	if natsURL != "" {
		resumeFile = credential("resume")
		breakerConfig["resume_token_file"] = resumeFile
		breakerConfig["jetstream"] = map[string]any{"url": natsURL, "allow_loopback": true}
	}
	config, _ := write("serving.json", map[string]any{
		"scope": scope, "listen": listen, "allow_loopback_http": true,
		"serve_token_file": serveFile, "inspect_token_file": inspectFile,
		"registry": map[string]string{"url": registry.URL, "token_file": credential("registry")},
		"control": map[string]any{
			"url": runtime.URL, "token_file": credential("runtime"), "pipeline": pipeline, "max_cost_micros": 40,
		},
		"breaker": breakerConfig,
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

	if natsURL != "" {
		blocks := quickStart(t, guide, "shared-breaker-acceptance")
		owner := breakerWorker{url: xpURL, tokenFile: serveFile, env: env}
		worker := func(name string) breakerWorker {
			listen := localListen(t)
			tokenFile := credential(name)
			configFile, _ := write(name+".json", map[string]any{
				"scope": scope, "listen": listen, "allow_loopback_http": true, "serve_token_file": tokenFile,
				"protected_owner": map[string]string{"url": xpURL, "token_file": serveFile},
			})
			return breakerWorker{url: "http://" + listen, tokenFile: tokenFile, env: "XP_SHADOW_CONFIG=" + configFile}
		}
		a, b := worker("worker-a"), worker("worker-b")
		var abortedID, newID string
		t.Run("TripAndResume", func(t *testing.T) {
			startService(t, binary, owner.url, owner.env)
			startService(t, binary, a.url, a.env)
			startService(t, binary, b.url, b.env)
			abortedID, newID = runSharedBreaker(t, blocks, dir, natsURL, scope, owner, a, b, inspectFile, resumeFile, &runtimeCalls, &providerCalls)
			select {
			case receipt := <-stopped:
				if receipt.id != abortedID || receipt.attempts != 2 || !receipt.cancelled {
					t.Fatalf("owner did not cancel the original turn: %+v", receipt)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("runtime did not stop")
			}
		})
		if t.Failed() {
			return
		}
		store, err := breakers.Open(storePath, policy, 10000)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		if err := store.Update(t.Context(), func(state *breakers.State) error {
			old, next := state.Executions[abortedID], state.Executions[newID]
			if !old.Aborted || old.Total.Cost != 10 || next.Aborted || next.Total.Cost != 10 ||
				old.AssignmentID == "" || next.AssignmentID != old.AssignmentID || state.Paused {
				t.Error("resume did not preserve the aborted execution, spend and assignment")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return
	}

	blocks := quickStart(t, guide, "breaker-acceptance")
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

type breakerWorker struct {
	url, tokenFile, env string
}

func runSharedBreaker(t *testing.T, blocks [2]string, dir, natsURL string, scope xp.Scope,
	owner, a, b breakerWorker, inspectFile, resumeFile string, runtimeCalls, providerCalls *atomic.Int32,
) (string, string) {
	t.Helper()
	run := quickStartRunner(t, dir, owner.url, owner.tokenFile, inspectFile,
		"OWNER_URL="+owner.url, "WORKER_A_URL="+a.url, "WORKER_B_URL="+b.url,
		"WORKER_A_TOKEN_FILE="+a.tokenFile, "WORKER_B_TOKEN_FILE="+b.tokenFile, "RESUME_TOKEN_FILE="+resumeFile)
	request := func(method, url, credential string, body []byte, want int) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+credential)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		got, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want {
			t.Fatalf("%s %s: got %d, want %d: %s (%v)", method, req.URL.Path, res.StatusCode, want, got, err)
		}
		if req.URL.Path == "/v1/breakers/status" && res.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("breaker status responses must be excluded from caches")
		}
		return got
	}
	auditURL := owner.url + "/v1/breakers/audit"
	resumeURL := owner.url + "/v1/breakers/resume"
	statusURL := owner.url + "/v1/breakers/status"
	inspectToken, resumeToken := string(read(t, inspectFile)), string(read(t, resumeFile))
	readStatus := func() []byte {
		t.Helper()
		body := request(http.MethodGet, statusURL, inspectToken, nil, 200)
		if _, err := contracts.Validate("urn:thinkpixel:xp:breakers-serving:1.0.0#/$defs/Status", body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	var initial struct {
		Paused     bool            `json:"paused"`
		LatestTrip *breakers.Event `json:"latest_trip"`
	}
	if err := json.Unmarshal(readStatus(), &initial); err != nil || initial.Paused || initial.LatestTrip != nil {
		t.Fatalf("expected an active breaker with no recorded trip: %+v (%v)", initial, err)
	}
	run(blocks[0])
	if runtimeCalls.Load() != 1 || providerCalls.Load() != 1 {
		t.Fatal("paused work reached the runtime or provider through worker B")
	}
	aborted := strings.TrimSpace(string(read(t, filepath.Join(dir, "tripped-execution.txt"))))
	var audit []breakers.Event
	if err := json.Unmarshal(request(http.MethodGet, auditURL, inspectToken, nil, 200), &audit); err != nil ||
		len(audit) != 2 || audit[0].Action != "trip" || audit[0].ExecutionID != aborted || audit[1].Action != "pause" {
		t.Fatalf("expected the tripped execution and pause: %+v (%v)", audit, err)
	}
	checkStatus := func(paused bool, label string) {
		t.Helper()
		checkBrowserBreakerStatus(t, owner.url, inspectFile, label, audit[0])
		body := readStatus()
		var status struct {
			Scope             xp.Scope       `json:"scope"`
			ExperimentID      string         `json:"experiment_id"`
			ExperimentVersion int64          `json:"experiment_version"`
			VariantID         string         `json:"variant_id"`
			Paused            bool           `json:"paused"`
			LatestTrip        breakers.Event `json:"latest_trip"`
		}
		trip := audit[0]
		if err := json.Unmarshal(body, &status); err != nil || status.Paused != paused || status.LatestTrip != trip ||
			status.Scope != scope || status.ExperimentID != trip.ExperimentID ||
			status.ExperimentVersion != trip.ExperimentVersion || status.VariantID != trip.VariantID {
			t.Fatalf("status does not match the owner audit: %s (%v)", body, err)
		}
	}
	checkStatus(true, "Paused")
	resume, _ := json.Marshal(map[string]string{"schema_version": "1.0.0", "trip_id": audit[0].EventID})
	for _, token := range []string{string(read(t, owner.tokenFile)), inspectToken, "fixture-runtime"} {
		request(http.MethodPost, resumeURL, token, resume, 401)
	}
	for _, token := range []string{"", string(read(t, owner.tokenFile)), resumeToken, "fixture-runtime"} {
		request(http.MethodGet, statusURL, token, nil, 401)
	}
	request(http.MethodGet, a.url+"/breakers", inspectToken, nil, 404)
	request(http.MethodGet, b.url+"/v1/breakers/status", inspectToken, nil, 404)
	request(http.MethodGet, auditURL, resumeToken, nil, 401)
	request(http.MethodPost, a.url+"/v1/breakers/resume", resumeToken, resume, 404)
	request(http.MethodPost, resumeURL, resumeToken, []byte(`{"schema_version":"2.0.0","trip_id":"invalid"}`), 400)
	request(http.MethodPost, resumeURL, resumeToken, resume, 409)

	// An absent stream leaves the outbox pending and prevents even the authorized
	// operator from resuming. Provision it externally to let the owner retry.
	nc, err := connection.Connect(connection.ConnectionOptions{URL: natsURL, AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	streamConfig := connection.StreamConfig(scope, 1, 1<<20)
	streamConfig.Name = breakernats.Stream(scope)
	streamConfig.Subjects = []string{breakernats.Subject(scope)}
	stream, err := js.CreateStream(ctx, streamConfig)
	if err != nil {
		t.Fatal(err)
	}
	until(t, func() bool {
		info, err := stream.Info(ctx)
		return err == nil && info.State.Msgs == 2
	})
	request(http.MethodPost, resumeURL, resumeToken, []byte(`{"schema_version":"1.0.0","trip_id":"stale"}`), 409)
	run(blocks[1])
	checkStatus(false, "Resumed")
	if runtimeCalls.Load() != 2 || providerCalls.Load() != 2 {
		t.Fatal("expected exactly one new provider call after resume")
	}
	request(http.MethodPost, resumeURL, resumeToken, resume, 409)
	oldReservation, _ := json.Marshal(map[string]any{
		"schema_version": "1.0.0", "execution_id": aborted, "step_id": "first-model",
		"usage": breakers.Usage{Cost: 10, Tokens: 32, AgentTurns: 1},
	})
	request(http.MethodPost, owner.url+"/v1/breakers/reservations", "fixture-runtime", oldReservation, 403)
	if err := json.Unmarshal(request(http.MethodGet, auditURL, inspectToken, nil, 200), &audit); err != nil || len(audit) != 3 ||
		audit[2].Action != "resume" || audit[2].ActorID != "xp-operator" {
		t.Fatalf("expected an operator resume after the trip and pause: %+v (%v)", audit, err)
	}
	until(t, func() bool {
		info, err := stream.Info(ctx)
		return err == nil && info.State.Msgs == 3
	})
	for index, event := range audit {
		msg, err := stream.GetMsg(ctx, uint64(index+1))
		if err != nil {
			t.Fatal(err)
		}
		var delivered breakers.Event
		if err := json.Unmarshal(msg.Data, &delivered); err != nil || delivered != event || msg.Subject != breakernats.Subject(scope) {
			t.Fatalf("stream message %d differs from owner audit: %+v (%v)", index+1, delivered, err)
		}
	}
	for line := range strings.SplitSeq(string(read(t, filepath.Join(dir, "resumed.headers"))), "\n") {
		name, value, found := strings.Cut(line, ":")
		if found && strings.EqualFold(name, "X-XP-Execution-ID") {
			id := strings.TrimSpace(value)
			if id != "" && id != aborted {
				return aborted, id
			}
		}
	}
	t.Fatal("the resumed turn needs its own execution ID")
	return "", ""
}
