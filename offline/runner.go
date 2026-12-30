// Package offline compares two published pipelines on one retained scenario.
package offline

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"thinkpixelxp/backbone"
	"thinkpixelxp/contracts"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/datasets"
	store "thinkpixelxp/objectstore"
	"thinkpixelxp/offline/replay"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/telemetry"
)

const Schema = "urn:thinkpixel:xp:offline:1.0.0#/$defs/"
const RepeatedSchema = "urn:thinkpixel:xp:offline:1.1.0#/$defs/"

const (
	EvaluatorImplementation = `{"algorithm":"thinkpixel-xp-exact-scenario-json","version":"1.0.0"}`
	EvaluatorConfiguration  = `{}`
	EvaluatorOutputSchema   = `{"type":"boolean"}`
)

// Registry reads immutable publications from an authenticated scope.
type Registry interface {
	Get(context.Context, xp.Scope, cp.Kind, string, int64) ([]byte, error)
}

// Runtime must independently authorize the caller and Run, isolate each trial,
// enforce limits before effects, and clean up before returning a terminal result.
// A transport error provides no execution identity and must not trigger a retry.
type Runtime interface {
	Execute(context.Context, []byte) ([]byte, error)
}

// RuntimeWithTrace can return diagnostic correlation from the same execution.
type RuntimeWithTrace interface {
	Runtime
	ExecuteWithTrace(context.Context, []byte) (RuntimeReceipt, error)
}

// RuntimeReceipt pairs the existing terminal body with optional runtime trace context.
type RuntimeReceipt struct {
	Body  []byte
	Trace *telemetry.TraceCorrelation
}

type Runner struct {
	Scope        xp.Scope
	Producer     string
	Registry     Registry
	ReadArtifact func(context.Context, xp.ArtifactReference) ([]byte, error)
	Runtime      Runtime
	TrialTimeout time.Duration
	// Begin durably records the trial correlation before any runtime call.
	Begin func(Result) error
	// Record retains the exact evaluation envelope and obtains durable ingress custody.
	Record func(ctx context.Context, trial Result, envelope []byte) error
}

type evaluatorReference struct {
	ID      string `json:"evaluator_id"`
	Version int64  `json:"evaluator_version"`
}

type selection struct {
	SchemaVersion  string               `json:"schema_version"`
	DatasetID      string               `json:"dataset_id"`
	DatasetVersion int64                `json:"dataset_version"`
	ScenarioID     string               `json:"scenario_id"`
	Control        xp.PipelineReference `json:"control"`
	Candidate      xp.PipelineReference `json:"candidate"`
	Evaluator      evaluatorReference   `json:"evaluator"`
	Recording      xp.ArtifactReference `json:"recording"`
}

type Result struct {
	Arm          string               `json:"arm"`
	Dataset      xp.ArtifactReference `json:"dataset"`
	ScenarioID   string               `json:"scenario_id"`
	Pipeline     xp.PipelineReference `json:"pipeline"`
	TrialID      string               `json:"trial_id"`
	TrialIndex   int64                `json:"trial_index"`
	ExecutionID  string               `json:"execution_id,omitempty"`
	EventID      string               `json:"event_id,omitempty"`
	EvaluationID string               `json:"evaluation_id,omitempty"`
	Status       string               `json:"status"`
	Score        *bool                `json:"score,omitempty"`
	FailureCode  string               `json:"failure_code,omitempty"`
	Accepted     bool                 `json:"accepted_by_ingress"`
}

type document = map[string]any

func wire(value any) []byte {
	body, _ := json.Marshal(value) // values come from validated JSON or supported scalar and struct types
	return body
}

func integer(value any) int64 {
	n, _ := value.(json.Number).Int64() // published integer fields are normalized by contracts.Validate
	return n
}

func (r Runner) published(ctx context.Context, kind cp.Kind, schema, idField, id string, version int64) ([]byte, document, error) {
	body, err := r.Registry.Get(ctx, r.Scope, kind, id, version)
	if err != nil {
		return nil, nil, fmt.Errorf("published %s unavailable", kind)
	}
	doc, err := contracts.Validate(schema, body)
	var scope xp.Scope
	if err != nil || json.Unmarshal(wire(doc["scope"]), &scope) != nil || scope != r.Scope ||
		doc[idField+"_id"] != id || integer(doc[idField+"_version"]) != version {
		return nil, nil, fmt.Errorf("published %s identity mismatch", kind)
	}
	return body, doc, nil
}

func (r Runner) checkEvaluator(ctx context.Context, ref evaluatorReference) error {
	_, doc, err := r.published(ctx, cp.Evaluators, contracts.Semantic+"EvaluatorDefinition", "evaluator", ref.ID, ref.Version)
	if err != nil {
		return err
	}
	if doc["kind"] != "deterministic" {
		return errors.New("offline runner requires the deterministic scenario evaluator")
	}
	for _, binding := range []struct{ field, expected string }{
		{"implementation", EvaluatorImplementation},
		{"configuration", EvaluatorConfiguration},
		{"output_schema", EvaluatorOutputSchema},
	} {
		var artifact xp.ArtifactReference
		_ = json.Unmarshal(wire(doc[binding.field]), &artifact)
		body, err := r.ReadArtifact(ctx, artifact)
		if err != nil || store.Digest(body) != artifact.Digest || string(body) != binding.expected {
			return fmt.Errorf("offline evaluator %s is unavailable or unsupported", binding.field)
		}
	}
	return nil
}

func (r Runner) prepare(ctx context.Context, run selection) (document, xp.ArtifactReference, error) {
	var dataset xp.ArtifactReference
	metadata, definition, err := r.published(ctx, cp.Datasets, contracts.Control+"DatasetMetadata", "dataset", run.DatasetID, run.DatasetVersion)
	if err != nil {
		return nil, dataset, err
	}
	_ = json.Unmarshal(wire(definition["snapshot"]), &dataset)
	dataset.Locator = nil
	snapshot, err := datasets.Load(ctx, r.Scope, metadata, func(ctx context.Context, ref xp.ArtifactReference) ([]byte, error) {
		body, err := r.ReadArtifact(ctx, ref)
		if err != nil || len(body) > datasets.MaxBytes || !contracts.BoundedNumbers(body) {
			return nil, datasets.ErrInvalid
		}
		return body, nil
	})
	if err != nil {
		return nil, dataset, err
	}
	var scenario document
	for _, item := range snapshot["scenarios"].([]any) {
		if candidate := item.(document); candidate["scenario_id"] == run.ScenarioID {
			scenario = candidate
			break
		}
	}
	if scenario == nil {
		return nil, dataset, errors.New("scenario not found in published snapshot")
	}
	if len(scenario["expected_state"].(document)) == 0 && len(scenario["expected_outcomes"].(document)) == 0 {
		return nil, dataset, errors.New("selected scenario supplies no expected state or outcomes")
	}
	for _, pipeline := range []xp.PipelineReference{run.Control, run.Candidate} {
		if _, _, err := r.published(ctx, cp.Pipelines, contracts.Semantic+"PipelineManifest", "pipeline", pipeline.PipelineID, pipeline.PipelineVersion); err != nil {
			return nil, dataset, err
		}
	}
	if err := r.checkEvaluator(ctx, run.Evaluator); err != nil {
		return nil, dataset, err
	}
	// Load verified that the snapshot contains exactly one matching fixture.
	initial := scenario["initial_state"].(document)
	for _, item := range snapshot["fixtures"].([]any) {
		if fixture := item.(document); fixture["digest"] == initial["digest"] {
			scenario["initial_state_bytes_base64"] = fixture["bytes_base64"]
			return scenario, dataset, nil
		}
	}
	return nil, dataset, datasets.ErrInvalid
}

// Run attempts a control and candidate trial for each selected index.
// A confirmed runtime failure is recorded and the comparison continues.
// An unknown execution or evidence delivery failure stops dispatch for reconciliation.
func (r Runner) Run(ctx context.Context, request []byte) ([]Result, error) {
	if !cp.ValidScope(r.Scope) || !cp.ValidID(r.Producer) || r.Registry == nil || r.ReadArtifact == nil ||
		r.Runtime == nil || r.Begin == nil || r.Record == nil || r.TrialTimeout <= 0 {
		return nil, errors.New("invalid offline runner configuration")
	}
	if len(request) > datasets.MaxBytes || !contracts.BoundedNumbers(request) {
		return nil, errors.New("offline request is invalid or too large")
	}
	doc, err := contracts.Validate(replay.Schema+"SupportedRun", request)
	var run selection
	if err != nil || json.Unmarshal(wire(doc), &run) != nil || run.Control == run.Candidate {
		return nil, errors.New("offline request requires a scenario and two distinct published pipeline versions")
	}
	scenario, dataset, err := r.prepare(ctx, run)
	if err != nil {
		return nil, err
	}
	trialCount := int64(1)
	if run.SchemaVersion != "1.0.0" {
		trialCount = integer(scenario["trial_count"])
	}
	var recording []byte
	if run.SchemaVersion == "1.2.0" {
		recording, err = r.ReadArtifact(ctx, run.Recording)
		if err != nil {
			return nil, errors.New("scoped tool recording unavailable")
		}
		source := replay.Scenario{Scope: r.Scope, DatasetDigest: dataset.Digest, ID: run.ScenarioID}
		if _, err := replay.Load(source, run.Recording, recording, integer(scenario["max_tool_calls"])); err != nil {
			return nil, err
		}
	}
	arms := []struct {
		name     string
		pipeline xp.PipelineReference
	}{{"control", run.Control}, {"candidate", run.Candidate}}
	results := make([]Result, 0, 2*trialCount)
	executions := make(map[string]struct{}, 2*trialCount)
	for index := range trialCount {
		for _, arm := range arms {
			if err := ctx.Err(); err != nil {
				return results, err
			}
			result := Result{Arm: arm.name, Pipeline: arm.pipeline, Dataset: dataset, ScenarioID: run.ScenarioID,
				TrialID: rand.Text(), TrialIndex: index, Status: "unconfirmed"}
			if err := r.Begin(result); err != nil {
				result.Status, result.FailureCode = "not_started", "trial_intent_unavailable"
				return append(results, result), err
			}
			result, err = r.execute(ctx, scenario, run, result, executions, recording)
			results = append(results, result)
			if err != nil {
				return results, fmt.Errorf("%s trial %d (%s): %w", arm.name, index, result.TrialID, err)
			}
			executions[result.ExecutionID] = struct{}{}
		}
	}
	var failed bool
	for _, outcome := range results {
		switch outcome.Status {
		case "replay_diverged":
			return results, replay.ErrDiverged
		case "failed":
			failed = true
		}
	}
	if failed {
		return results, errors.New("one or more offline trials failed")
	}
	return results, nil
}

func runtimeReceipt(ctx context.Context, runtime Runtime, request []byte) (RuntimeReceipt, error) {
	if traced, ok := runtime.(RuntimeWithTrace); ok {
		return traced.ExecuteWithTrace(ctx, request)
	}
	body, err := runtime.Execute(ctx, request)
	return RuntimeReceipt{Body: body}, err
}

func (r Runner) execute(ctx context.Context, scenario document, run selection, result Result, executions map[string]struct{}, recording []byte) (Result, error) {
	trial, cancel := context.WithTimeout(ctx, r.TrialTimeout)
	defer cancel()
	deadline, _ := trial.Deadline()
	request := document{
		"schema_version": run.SchemaVersion, "scope": r.Scope, "trial_id": result.TrialID, "execution_purpose": "offline",
		"pipeline": result.Pipeline, "dataset": result.Dataset, "scenario_id": result.ScenarioID, "trial_index": result.TrialIndex,
		"input": scenario["input"], "initial_state": scenario["initial_state"], "initial_state_bytes_base64": scenario["initial_state_bytes_base64"],
		"max_turns": scenario["max_turns"], "max_tool_calls": scenario["max_tool_calls"], "max_cost": scenario["max_cost"],
		"deadline": deadline.UTC().Format(time.RFC3339Nano),
	}
	purpose, terminalSchema := "offline", Schema+"Terminal"
	artifacts := []xp.ArtifactReference{}
	if recording != nil {
		purpose, terminalSchema = "replay", replay.Schema+"Terminal"
		request["execution_purpose"] = purpose
		request["recording"], request["recording_bytes_base64"] = run.Recording, recording
		artifacts = append(artifacts, run.Recording)
	}
	receipt, err := runtimeReceipt(trial, r.Runtime, wire(request))
	if err != nil || trial.Err() != nil {
		result.FailureCode = "runtime_unconfirmed"
		return result, errors.New("runtime did not confirm a terminal trial")
	}
	body := receipt.Body
	if len(body) > datasets.MaxBytes || !contracts.BoundedNumbers(body) {
		result.FailureCode = "runtime_terminal_rejected"
		return result, errors.New("runtime terminal response rejected")
	}
	terminal, err := contracts.Validate(terminalSchema, body)
	var scope xp.Scope
	var pipeline xp.PipelineReference
	execution, _ := terminal["execution_id"].(string)
	_, seen := executions[execution]
	if err != nil || json.Unmarshal(wire(terminal["scope"]), &scope) != nil || scope != r.Scope ||
		json.Unmarshal(wire(terminal["pipeline"]), &pipeline) != nil || pipeline != result.Pipeline ||
		terminal["trial_id"] != result.TrialID || seen || (recording != nil && terminal["recording_digest"] != run.Recording.Digest) {
		result.FailureCode = "runtime_terminal_rejected"
		return result, errors.New("runtime terminal response rejected")
	}
	result.ExecutionID = execution
	result.EventID = "offline-" + result.TrialID
	result.EvaluationID = "scenario-" + result.TrialID
	result.Status = "failed"
	var stop bool
	initial := scenario["initial_state"].(document)
	cost, cap := terminal["cost"].(document), scenario["max_cost"].(document)
	switch {
	case terminal["initial_state_digest"] != initial["digest"]:
		result.FailureCode, stop = "initial_state_mismatch", true
	case integer(terminal["turns"]) > integer(scenario["max_turns"]) || integer(terminal["tool_calls"]) > integer(scenario["max_tool_calls"]) ||
		cost["currency"] != cap["currency"] || integer(cost["micros"]) > integer(cap["micros"]):
		result.FailureCode, stop = "trial_limit_mismatch", true
	case terminal["status"] == "failed":
		result.FailureCode = "runtime_trial_failed"
	case terminal["status"] == "replay_diverged":
		result.Status, result.FailureCode = "replay_diverged", replay.ErrDiverged.Error()
	default:
		result.Status = "completed"
		score := matches(scenario["expected_state"].(document), terminal["final_state"]) &&
			matches(scenario["expected_outcomes"].(document), terminal["outcomes"])
		result.Score = &score
	}
	payload := document{
		"evaluation_id": result.EvaluationID, "evaluator": run.Evaluator, "status": result.Status, "artifacts": artifacts,
		"target": document{"execution_id": result.ExecutionID, "execution_purpose": purpose, "pipeline": result.Pipeline,
			"dataset": result.Dataset, "scenario_id": result.ScenarioID, "trial_index": result.TrialIndex},
	}
	if result.Score == nil {
		payload["failure_code"] = result.FailureCode
	} else {
		payload["score"] = *result.Score
	}
	envelope := document{
		"schema_version": "1.0.0", "event_id": result.EventID, "scope": r.Scope, "event_type": "evaluation",
		"execution_purpose": "evaluation", "producer_id": r.Producer, "occurred_at": time.Now().UTC().Format(time.RFC3339Nano), "payload": payload,
	}
	if receipt.Trace != nil {
		if _, err := contracts.Validate(contracts.Semantic+"TraceCorrelation", wire(receipt.Trace)); err == nil {
			envelope["trace"] = receipt.Trace
		}
	}
	event := wire(envelope)
	if _, err := backbone.Parse(event); err != nil {
		return result, errors.New("could not create valid evaluation evidence")
	}
	if err := r.Record(ctx, result, event); err != nil {
		return result, err
	}
	result.Accepted = true
	if stop {
		return result, errors.New(result.FailureCode)
	}
	return result, nil
}

func matches(expected document, actual any) bool {
	return len(expected) == 0 || contracts.EqualValue(expected, actual)
}
