package contracts

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

func TestHistoricalDocuments(t *testing.T) {
	for file, kind := range map[string]string{"pipeline": "PipelineManifest", "pipeline-candidate": "PipelineManifest", "experiment": "Experiment", "iteration": "ExperimentVersion", "metric": "MetricDefinition", "evaluator": "EvaluatorDefinition", "model-evaluator": "EvaluatorDefinition", "workflow": "WorkflowInstance", "assignment": "EventEnvelope", "exposure": "EventEnvelope", "outcome": "EventEnvelope", "feedback": "EventEnvelope", "evaluation": "EventEnvelope", "traced-exposure": "EventEnvelope"} {
		t.Run(file, func(t *testing.T) {
			b, err := os.ReadFile("v1/examples/" + file + ".json")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = Validate(Semantic+kind, b); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPublicationEncodingAndFormats(t *testing.T) {
	b, err := os.ReadFile("v1/examples/metric.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range [][]byte{
		bytes.Replace(b, []byte(`"name": "Resolution"`), []byte(`"name": "bad\ud800"`), 1),
		bytes.Replace(b, []byte(`"metric_version": 1`), []byte(`"metric_version": 1, "metric_version": 2`), 1),
		bytes.Replace(b, []byte("2026-09-12T10:00:00Z"), []byte("2026-02-30T10:00:00Z"), 1),
	} {
		if bytes.Equal(b, invalid) {
			t.Fatal("fixture mutation did not apply")
		}
		if _, err = Validate(Semantic+"MetricDefinition", invalid); err == nil {
			t.Fatal("invalid document accepted")
		}
	}
	large := bytes.Replace(b, []byte(`"window_seconds": 86400`), []byte(`"window_seconds": 9007199254740993`), 1)
	doc, err := Validate(Semantic+"MetricDefinition", large)
	if err != nil {
		t.Fatal(err)
	}
	if doc["window_seconds"].(json.Number).String() != "9007199254740993" {
		t.Fatal("integer rounded")
	}
}
