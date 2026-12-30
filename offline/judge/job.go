// Package judge evaluates completed offline executions through a model adapter.
package judge

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.opentelemetry.io/otel/trace"

	"thinkpixelxp/backbone"
	"thinkpixelxp/contracts"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/objectstore"
	"thinkpixelxp/offline"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/telemetry"
)

const Schema = "urn:thinkpixel:xp:judge:1.0.0#/$defs/"
const MaxArtifactBytes = 64 * 1024

type Evaluator struct {
	ID      string `json:"evaluator_id"`
	Version int64  `json:"evaluator_version"`
}

type Job struct {
	ID        string               `json:"id"`
	Evaluator Evaluator            `json:"evaluator"`
	Target    json.RawMessage      `json:"target"`
	Input     xp.ArtifactReference `json:"input"`
}

func NewJob(scope xp.Scope, source []byte, evaluator Evaluator, inputDigest string) (Job, error) {
	if !cp.ValidID(evaluator.ID) || evaluator.Version < 1 || evaluator.Version > 2147483647 {
		return Job{}, errors.New("invalid evaluator reference")
	}
	job, err := TrialInput(scope, source, inputDigest)
	job.ID, job.Evaluator = "judge-"+rand.Text(), evaluator
	return job, err
}

func TrialInput(scope xp.Scope, source []byte, inputDigest string) (Job, error) {
	if !objectstore.ValidKey(objectstore.Key{Family: "artifacts", Digest: inputDigest}) {
		return Job{}, errors.New("invalid judge input digest")
	}
	if len(source) > backbone.MaxEventBytes || !contracts.BoundedNumbers(source) {
		return Job{}, errors.New("invalid source offline evaluation")
	}
	doc, err := contracts.Validate(contracts.Semantic+"EventEnvelope", source)
	if err != nil {
		return Job{}, errors.New("invalid source offline evaluation")
	}
	var sourceScope xp.Scope
	_ = json.Unmarshal(wire(doc["scope"]), &sourceScope)
	payload, _ := doc["payload"].(map[string]any)
	target, _ := payload["target"].(map[string]any)
	if sourceScope != scope || doc["event_type"] != "evaluation" || doc["workflow_instance_id"] != nil ||
		payload["status"] != "completed" || target["execution_purpose"] != "offline" ||
		target["assignment_id"] != nil || target["scenario_id"] == nil {
		return Job{}, errors.New("source must be a completed standalone offline scenario evaluation in the configured scope")
	}
	return Job{
		Target: wire(target),
		Input:  xp.ArtifactReference{Digest: inputDigest, MediaType: "application/vnd.thinkpixel.xp.judge-input+json"},
	}, nil
}

type Binding struct {
	Adapter, Version, Model string
}

// Request contains only the model and the data needed to answer one rubric.
type Request struct {
	Model, Question, Pass, Fail, Evidence, Answer string
}

type Adapter interface {
	ValidateBinding(Binding) error
	Judge(context.Context, Request) (bool, error)
}

type Worker struct {
	Scope            xp.Scope
	Producer         string
	Registry         offline.Registry
	ReadArtifact     func(context.Context, xp.ArtifactReference) ([]byte, error)
	WriteArtifact    func(context.Context, xp.ArtifactReference, []byte) error
	Adapter          Adapter
	Tracer           trace.Tracer
	MaxChecks        int
	InferenceTimeout time.Duration
}

type Prepared struct {
	request Request
	schema  *jsonschema.Schema
	tree    *Definition
}

func (w Worker) Prepare(ctx context.Context, job Job) (Prepared, error) {
	body, err := w.Registry.Get(ctx, w.Scope, cp.Evaluators, job.Evaluator.ID, job.Evaluator.Version)
	if err != nil {
		return Prepared{}, errors.New("published judge evaluator unavailable")
	}
	doc, err := contracts.Validate(contracts.Semantic+"EvaluatorDefinition", body)
	if err != nil {
		return Prepared{}, errors.New("invalid published judge evaluator")
	}
	var identity struct {
		Scope xp.Scope `json:"scope"`
		Evaluator
	}
	_ = json.Unmarshal(wire(doc), &identity)
	if identity.Scope != w.Scope || identity.Evaluator != job.Evaluator || doc["kind"] != "model" {
		return Prepared{}, errors.New("published model evaluator identity mismatch")
	}
	ref := func(field string) xp.ArtifactReference {
		var ref xp.ArtifactReference
		_ = json.Unmarshal(wire(doc[field]), &ref)
		return ref
	}
	load := func(field, definition string) (map[string]any, error) {
		body, err := w.read(ctx, ref(field))
		if err != nil {
			return nil, err
		}
		value, err := contracts.Validate(Schema+definition, body)
		if err != nil {
			return nil, errors.New("unsupported or invalid published " + field)
		}
		return value, nil
	}
	implementation, err := load("implementation", "Implementation")
	if err != nil {
		return Prepared{}, err
	}
	model, err := load("judge_model", "Model")
	if err != nil {
		return Prepared{}, err
	}
	binding := Binding{
		Adapter: implementation["adapter"].(string), Version: implementation["version"].(string),
		Model: model["model"].(string),
	}
	if err := w.Adapter.ValidateBinding(binding); err != nil {
		return Prepared{}, err
	}
	body, err = w.read(ctx, ref("output_schema"))
	if err != nil {
		return Prepared{}, err
	}
	schema, err := contracts.CompileStandaloneSchema(body)
	if err != nil || schema.Validate(true) != nil && schema.Validate(false) != nil {
		return Prepared{}, errors.New("published output schema must accept a boolean judgment")
	}
	request, err := w.input(ctx, job)
	if err != nil {
		return Prepared{}, err
	}
	request.Model = binding.Model
	prepared := Prepared{schema: schema, request: request}
	if binding.Adapter == TreeAdapter {
		config := ref("configuration")
		if config.Digest != ref("judge_prompt").Digest || config.Digest != ref("rubric").Digest {
			return Prepared{}, errors.New("judge configuration, prompt and rubric must pin the same judge file")
		}
		body, err := w.read(ctx, config)
		if err != nil {
			return Prepared{}, err
		}
		tree, err := ParseDefinition(body, w.MaxChecks)
		if err != nil {
			return Prepared{}, err
		}
		if tree.Model != binding.Model {
			return Prepared{}, errors.New("judge file model differs from published model")
		}
		prepared.tree = &tree
		return prepared, nil
	}
	if _, err := load("configuration", "Configuration"); err != nil {
		return Prepared{}, err
	}
	prompt, err := load("judge_prompt", "Prompt")
	if err != nil {
		return Prepared{}, err
	}
	rubric, err := load("rubric", "Rubric")
	if err != nil {
		return Prepared{}, err
	}
	prepared.request.Question = prompt["question"].(string)
	prepared.request.Pass, prepared.request.Fail = rubric["pass"].(string), rubric["fail"].(string)
	return prepared, nil
}

func (w Worker) input(ctx context.Context, job Job) (Request, error) {
	body, err := w.read(ctx, job.Input)
	if err != nil {
		return Request{}, err
	}
	input, err := contracts.Validate(Schema+"Input", body)
	var target struct {
		ExecutionID string `json:"execution_id"`
	}
	if err != nil || json.Unmarshal(job.Target, &target) != nil || input["execution_id"] != target.ExecutionID {
		return Request{}, errors.New("judge input must identify the target offline execution")
	}
	return Request{Evidence: input["evidence"].(string), Answer: input["answer"].(string)}, nil
}

func (w Worker) read(ctx context.Context, ref xp.ArtifactReference) ([]byte, error) {
	ref.Locator = nil
	body, err := w.ReadArtifact(ctx, ref)
	if err != nil || len(body) > MaxArtifactBytes || objectstore.Digest(body) != ref.Digest {
		return nil, errors.New("scoped judge artifact unavailable or digest mismatch")
	}
	return body, nil
}

func (w Worker) start(ctx context.Context) (context.Context, trace.Span) {
	return w.Tracer.Start(ctx, "xp.judge", trace.WithNewRoot(), trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(telemetry.Purpose.String("evaluation")))
}

func (w Worker) Execute(ctx context.Context, job Job, prepared Prepared) ([]byte, error) {
	ctx, span := w.start(ctx)
	defer span.End()
	payload := map[string]any{
		"evaluation_id": job.ID, "evaluator": job.Evaluator, "target": job.Target,
		"artifacts": []xp.ArtifactReference{job.Input},
	}
	if prepared.tree != nil {
		path := w.walk(ctx, job, prepared)
		body := wire(path)
		ref := xp.ArtifactReference{Digest: objectstore.Digest(body), MediaType: PathMediaType}
		switch {
		case len(body) > MaxArtifactBytes || w.WriteArtifact(ctx, ref, body) != nil:
			payload["status"], payload["failure_code"] = "failed", "judge_path_storage_failed"
		default:
			payload["artifacts"] = []xp.ArtifactReference{job.Input, ref}
			payload["status"] = path.Status
			if path.Score != nil {
				payload["score"] = *path.Score
			} else {
				payload["failure_code"] = path.FailureCode
			}
		}
	} else {
		score, err := w.Adapter.Judge(ctx, prepared.request)
		switch {
		case err != nil:
			payload["status"], payload["failure_code"] = "failed", "judge_call_failed"
		case prepared.schema.Validate(score) != nil:
			payload["status"], payload["failure_code"] = "failed", "judge_score_schema_mismatch"
		default:
			payload["status"], payload["score"] = "completed", score
		}
	}
	event := map[string]any{
		"schema_version": "1.0.0", "event_type": "evaluation", "event_id": "event-" + job.ID,
		"execution_purpose": "evaluation", "producer_id": w.Producer, "scope": w.Scope,
		"occurred_at": time.Now().UTC().Format(time.RFC3339Nano), "payload": payload,
	}
	if correlation := telemetry.Correlation(ctx); correlation != nil {
		event["trace"] = correlation
	}
	body := wire(event)
	if _, err := backbone.Parse(body); err != nil {
		return nil, errors.New("could not create judge evaluation evidence")
	}
	return body, nil
}

func wire(value any) []byte {
	body, _ := json.Marshal(value) // values are validated JSON or supported scalar and struct types
	return body
}
