package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"thinkpixelxp/backbone"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/offline"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/telemetry"
)

//go:embed comparison.html
var comparisonHTML string

var comparisonPage = template.Must(template.New("comparison").Parse(comparisonHTML))

type comparisonEvaluator struct {
	ID      string `json:"evaluator_id"`
	Version int64  `json:"evaluator_version"`
}

type comparisonEvaluation struct {
	Scope   xp.Scope                    `json:"scope"`
	Type    string                      `json:"event_type"`
	Purpose string                      `json:"execution_purpose"`
	Trace   *telemetry.TraceCorrelation `json:"trace"`
	Payload struct {
		Evaluator comparisonEvaluator `json:"evaluator"`
		Status    string              `json:"status"`
		Score     *bool               `json:"score"`
		Target    struct {
			Purpose    string               `json:"execution_purpose"`
			Pipeline   xp.PipelineReference `json:"pipeline"`
			Dataset    xp.ArtifactReference `json:"dataset"`
			Scenario   string               `json:"scenario_id"`
			TrialIndex *int64               `json:"trial_index"`
		} `json:"target"`
	} `json:"payload"`
}

type comparisonTrial struct {
	Arm       string
	Pipeline  xp.PipelineReference
	Status    string
	Evaluator comparisonEvaluator
	Score     string
	Trace     *telemetry.TraceCorrelation
	TraceURL  string
}

type comparisonPair struct {
	Index              int64
	Control, Candidate comparisonTrial
}

func compareResults(dir string, output io.Writer) error {
	traceUI, err := comparisonTraceUI()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errors.New("results directory unavailable")
	}
	evaluated := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		base, jsonFile := strings.CutSuffix(name, ".json")
		stem := strings.TrimSuffix(base, ".trial")
		if !jsonFile || !evaluationFile.MatchString(stem+".json") {
			continue
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%s must be a regular results file", name)
		}
		evaluated[stem] = evaluated[stem] || name == stem+".json"
	}
	if len(evaluated) == 0 {
		return errors.New("no offline trials found in this results directory")
	}

	view := struct {
		Run, Scenario string
		Scope         xp.Scope
		Pairs         []*comparisonPair
	}{Run: filepath.Base(filepath.Clean(dir))}
	pairs := map[int64]*comparisonPair{}
	pipelines := map[string]xp.PipelineReference{}
	var dataset xp.ArtifactReference
	var evaluator comparisonEvaluator
	var purpose string
	for _, stem := range slices.Sorted(maps.Keys(evaluated)) {
		trial, err := readComparisonIntent(dir, stem)
		if err != nil {
			return fmt.Errorf("%s: %w", stem, err)
		}
		if view.Scenario == "" {
			view.Scenario, dataset = trial.ScenarioID, trial.Dataset
		}
		if trial.ScenarioID != view.Scenario || trial.Dataset.Digest != dataset.Digest || trial.Dataset.MediaType != dataset.MediaType {
			return errors.New("saved trials refer to different scenarios or snapshots")
		}
		if pipeline, seen := pipelines[trial.Arm]; seen && pipeline != trial.Pipeline {
			return errors.New("saved trials disagree on the pipeline pinned to an arm")
		}
		pipelines[trial.Arm] = trial.Pipeline

		row := comparisonTrial{Arm: trial.Arm, Pipeline: trial.Pipeline, Status: "Unconfirmed"}
		if evaluated[stem] {
			evaluation, err := readComparisonEvaluation(dir, stem, trial)
			if err != nil {
				return fmt.Errorf("%s: %w", stem, err)
			}
			payload := evaluation.Payload
			if evaluator.ID == "" {
				view.Scope, evaluator, purpose = evaluation.Scope, payload.Evaluator, payload.Target.Purpose
			}
			if evaluation.Scope != view.Scope || payload.Evaluator != evaluator || payload.Target.Purpose != purpose {
				return errors.New("saved evaluations refer to different scopes, evaluators, or execution purposes")
			}
			row.Status = map[string]string{
				"completed": "Completed", "failed": "Failed", "replay_diverged": "Replay diverged",
			}[payload.Status]
			row.Evaluator = payload.Evaluator
			row.Trace = evaluation.Trace
			row.TraceURL = comparisonTraceLink(traceUI, row.Trace)
			if payload.Score != nil {
				row.Score = strconv.FormatBool(*payload.Score)
			}
		}

		pair := pairs[trial.TrialIndex]
		if pair == nil {
			missing := comparisonTrial{Status: "Not recorded"}
			pair = &comparisonPair{Index: trial.TrialIndex, Control: missing, Candidate: missing}
			pairs[trial.TrialIndex] = pair
		}
		if trial.Arm == "control" {
			pair.Control = row
		} else {
			pair.Candidate = row
		}
	}
	if pipelines["control"] == pipelines["candidate"] {
		return errors.New("offline comparison requires distinct pipelines")
	}
	for _, index := range slices.Sorted(maps.Keys(pairs)) {
		view.Pairs = append(view.Pairs, pairs[index])
	}
	return comparisonPage.Execute(output, view)
}

func comparisonTraceUI() (*url.URL, error) {
	raw := os.Getenv("XP_OFFLINE_TRACE_UI_URL")
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.RawPath != "" || u.Scheme != "https" && !(u.Scheme == "http" &&
		os.Getenv("XP_ALLOW_LOOPBACK_HTTP") == "1" && net.ParseIP(u.Hostname()).IsLoopback()) {
		return nil, errors.New("XP_OFFLINE_TRACE_UI_URL requires a Jaeger HTTPS base URL or explicitly allowed literal loopback HTTP")
	}
	return u, nil
}

func comparisonTraceLink(base *url.URL, correlation *telemetry.TraceCorrelation) string {
	if base == nil || correlation == nil {
		return ""
	}
	link := base.JoinPath("trace", correlation.TraceID)
	if correlation.SpanID != "" {
		link.RawQuery = url.Values{"uiFind": {correlation.SpanID}}.Encode()
	}
	return link.String()
}

func readComparisonIntent(dir, stem string) (offline.Result, error) {
	var trial offline.Result
	body, err := readFile(filepath.Join(dir, stem+".trial.json"), backbone.MaxEventBytes)
	if err != nil {
		return trial, errors.New("saved trial intent unavailable")
	}
	if json.Unmarshal(body, &trial) != nil || (trial.Arm != "control" && trial.Arm != "candidate") ||
		trial.TrialIndex < 0 || trial.TrialIndex > 999 || trialFileStem(trial) != stem || trial.Status != "unconfirmed" ||
		!cp.ValidID(trial.TrialID) || !cp.ValidID(trial.ScenarioID) || !cp.ValidID(trial.Pipeline.PipelineID) ||
		trial.Pipeline.PipelineVersion <= 0 || trial.Dataset.Digest == "" || trial.Dataset.MediaType == "" {
		return trial, errors.New("invalid saved trial intent")
	}
	return trial, nil
}

func readComparisonEvaluation(dir, stem string, trial offline.Result) (comparisonEvaluation, error) {
	var evaluation comparisonEvaluation
	body, err := readFile(filepath.Join(dir, stem+".json"), backbone.MaxEventBytes)
	if err != nil {
		return evaluation, errors.New("saved evaluation envelope unavailable")
	}
	event, err := backbone.Parse(body)
	if err != nil || json.Unmarshal(body, &evaluation) != nil || evaluation.Type != "evaluation" ||
		evaluation.Purpose != "evaluation" || event.ID() != "offline-"+trial.TrialID {
		return evaluation, errors.New("invalid saved offline evaluation envelope")
	}
	target := evaluation.Payload.Target
	if (target.Purpose != "offline" && target.Purpose != "replay") ||
		target.TrialIndex == nil || *target.TrialIndex != trial.TrialIndex || target.Pipeline != trial.Pipeline ||
		target.Dataset.Digest != trial.Dataset.Digest || target.Dataset.MediaType != trial.Dataset.MediaType || target.Scenario != trial.ScenarioID {
		return evaluation, errors.New("saved evaluation does not match the trial intent")
	}
	return evaluation, nil
}
