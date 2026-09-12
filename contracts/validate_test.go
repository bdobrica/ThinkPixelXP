package contracts

import (
	"bytes"
	"encoding/json"
	"github.com/dlclark/regexp2"
	"os"
	"strings"
	"testing"
	"time"
)

func TestASCIIPositivePathCompatibility(t *testing.T) {
	patterns := []string{`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`, `Z$`, `^sha256:[0-9a-f]{64}$`, `^(0|-?[1-9][0-9]*)$`, `^[1-9][0-9]*$`, `^(?!0{32}$)[0-9a-f]{32}$`}
	values := []string{"", "seed-27", "-1", "0", "01", "123456789", "Z", "2026-09-12T00:00:00Z", "sha256:" + strings.Repeat("a", 64), strings.Repeat("0", 32), strings.Repeat("a", 32), strings.Repeat("a", 128), strings.Repeat("a", 129), strings.Repeat("9", 4096), "a\x00", "é", "１２", "a\r", "a\n", "Z\r\n", "123\n", "a\u2028"}
	for _, p := range patterns {
		fast, err := regexEngine(p)
		if err != nil {
			t.Fatal(err)
		}
		original, err := regexp2.Compile(p, regexp2.ECMAScript)
		if err != nil {
			t.Fatal(err)
		}
		original.MatchTimeout = time.Second
		for _, v := range values {
			want, err := original.MatchString(v)
			if err != nil {
				t.Fatal(err)
			}
			if fast.MatchString(v) != want {
				t.Fatalf("acceptance drift for pattern %q", p)
			}
		}
	}
	// Every positive ASCII identifier bypasses the clock-dependent engine.
	r, err := regexEngine(patterns[0])
	if err != nil {
		t.Fatal(err)
	}
	s := r.(schemaRegexp)
	if s.positive == nil || !s.positive.MatchString("seed-27") || !s.MatchString("seed-27") || s.MatchTimeout != 100*time.Millisecond {
		t.Fatal("missing fast path or changed fallback budget")
	}
}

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
