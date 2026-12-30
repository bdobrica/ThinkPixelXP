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
)

// scoreTrial binds an evaluator to the published scenario before any dispatch.
type scoreTrial func(terminal document) bool

func (r Runner) resolveEvaluator(ctx context.Context, ref evaluatorReference, scenario document) (scoreTrial, error) {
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
	default:
		return nil, errors.New("offline evaluator implementation is unavailable or unsupported")
	}
}

func matches(expected document, actual any) bool {
	return len(expected) == 0 || contracts.EqualValue(expected, actual)
}
