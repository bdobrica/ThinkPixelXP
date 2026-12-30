package offline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"thinkpixelxp/contracts"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/datasets"
	"thinkpixelxp/objectstore"
	xp "thinkpixelxp/sdk/go/assignment"
)

const (
	EvaluatorImplementation = `{"algorithm":"thinkpixel-xp-exact-scenario-json","version":"1.0.0"}`
	EvaluatorConfiguration  = `{}`
	EvaluatorOutputSchema   = `{"type":"boolean"}`

	finalStateFieldImplementation  = `{"algorithm":"thinkpixel-xp-final-state-field","version":"1.0.0"}`
	finalStateFieldConfiguration   = "urn:thinkpixel:xp:evaluators:final-state-field:1.0.0"
	finalStateSchemaImplementation = `{"algorithm":"thinkpixel-xp-final-state-schema","version":"1.0.0"}`
	toolCallCountImplementation    = `{"algorithm":"thinkpixel-xp-tool-call-count","version":"1.0.0"}`
	toolCallCountConfiguration     = "urn:thinkpixel:xp:evaluators:tool-call-count:1.0.0"
	trialCostImplementation        = `{"algorithm":"thinkpixel-xp-trial-cost","version":"1.0.0"}`
	trialCostConfiguration         = "urn:thinkpixel:xp:evaluators:trial-cost:1.0.0"
	trialLatencyImplementation     = `{"algorithm":"thinkpixel-xp-trial-latency","version":"1.0.0"}`
	trialLatencyConfiguration      = "urn:thinkpixel:xp:evaluators:trial-latency:1.0.0"
)

// scoreTrial scores a confirmed completed trial using the selected published evaluator.
type scoreTrial func(terminal document) bool

func (r Runner) resolveEvaluator(ctx context.Context, run selection, scenario document) (scoreTrial, error) {
	ref := run.Evaluator
	_, definition, err := r.published(ctx, cp.Evaluators, contracts.Semantic+"EvaluatorDefinition", "evaluator", ref.ID, ref.Version)
	if err != nil {
		return nil, err
	}
	if definition["kind"] != "deterministic" {
		return nil, errors.New("offline runner requires a deterministic evaluator")
	}
	artifacts := make(map[string]string, 3)
	for _, field := range []string{"implementation", "configuration", "output_schema"} {
		var artifact xp.ArtifactReference
		_ = json.Unmarshal(wire(definition[field]), &artifact)
		artifact.Locator = nil
		body, err := r.ReadArtifact(ctx, artifact)
		if err != nil || len(body) > datasets.MaxBytes || objectstore.Digest(body) != artifact.Digest {
			return nil, fmt.Errorf("offline evaluator %s is unavailable or unsupported", field)
		}
		artifacts[field] = string(body)
	}
	if artifacts["output_schema"] != EvaluatorOutputSchema {
		return nil, errors.New("offline evaluator output_schema is unavailable or unsupported")
	}

	expectedState := scenario["expected_state"].(document)
	switch artifacts["implementation"] {
	case EvaluatorImplementation:
		if artifacts["configuration"] != EvaluatorConfiguration {
			return nil, errors.New("offline evaluator configuration is unavailable or unsupported")
		}
		expectedOutcomes := scenario["expected_outcomes"].(document)
		if len(expectedState) == 0 && len(expectedOutcomes) == 0 {
			return nil, errors.New("selected scenario supplies no expected state or outcomes")
		}
		return func(terminal document) bool {
			return matches(expectedState, terminal["final_state"]) && matches(expectedOutcomes, terminal["outcomes"])
		}, nil
	case finalStateFieldImplementation:
		configuration, err := contracts.Validate(finalStateFieldConfiguration, []byte(artifacts["configuration"]))
		if err != nil {
			return nil, errors.New("offline final-state field evaluator requires a configuration with one nonempty field name")
		}
		field := configuration["field"].(string)
		want, ok := expectedState[field]
		if !ok {
			return nil, errors.New("offline evaluator field is missing from the selected scenario's expected_state")
		}
		return func(terminal document) bool {
			actual, exists := terminal["final_state"].(document)[field]
			return exists && contracts.EqualValue(want, actual)
		}, nil
	case finalStateSchemaImplementation:
		schema, err := contracts.CompileStandaloneSchema([]byte(artifacts["configuration"]))
		if err != nil {
			return nil, errors.New("offline final-state schema evaluator requires a valid self-contained JSON Schema")
		}
		return func(terminal document) bool {
			return schema.Validate(terminal["final_state"]) == nil
		}, nil
	case toolCallCountImplementation:
		body := []byte(artifacts["configuration"])
		invalidCount := errors.New("offline tool-call count evaluator requires a configuration with one nonnegative integer tool_calls within receipt bounds")
		if !contracts.BoundedNumbers(body) {
			return nil, invalidCount
		}
		configuration, err := contracts.Validate(toolCallCountConfiguration, body)
		if err != nil {
			return nil, invalidCount
		}
		want := integer(configuration["tool_calls"])
		return func(terminal document) bool {
			return integer(terminal["tool_calls"]) == want
		}, nil
	case trialCostImplementation:
		body := []byte(artifacts["configuration"])
		invalidCost := errors.New("offline trial cost evaluator requires a max_cost with currency and whole micros within receipt bounds")
		if !contracts.BoundedNumbers(body) {
			return nil, invalidCost
		}
		configuration, err := contracts.Validate(trialCostConfiguration, body)
		if err != nil {
			return nil, invalidCost
		}
		limit := configuration["max_cost"].(document)
		if limit["currency"] != scenario["max_cost"].(document)["currency"] {
			return nil, errors.New("offline trial cost evaluator currency must match the selected scenario's cost currency")
		}
		maxMicros := integer(limit["micros"])
		return func(terminal document) bool {
			// Receipt validation has already required the scenario's currency.
			return integer(terminal["cost"].(document)["micros"]) <= maxMicros
		}, nil
	case trialLatencyImplementation:
		if run.SchemaVersion != timedVersion {
			return nil, errors.New("offline latency evaluator requires an offline 1.3.0 run")
		}
		body := []byte(artifacts["configuration"])
		invalidDuration := errors.New("offline latency evaluator requires a nonnegative integer max_duration_ms within receipt bounds")
		if !contracts.BoundedNumbers(body) {
			return nil, invalidDuration
		}
		configuration, err := contracts.Validate(trialLatencyConfiguration, body)
		if err != nil {
			return nil, invalidDuration
		}
		maxDuration := integer(configuration["max_duration_ms"])
		return func(terminal document) bool {
			return integer(terminal["duration_ms"]) <= maxDuration
		}, nil
	default:
		return nil, errors.New("offline evaluator implementation is unavailable or unsupported")
	}
}

func matches(expected document, actual any) bool {
	return len(expected) == 0 || contracts.EqualValue(expected, actual)
}
