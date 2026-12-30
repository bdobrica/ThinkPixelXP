package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"thinkpixelxp/backbone"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/sdk/go/telemetry"
)

var evaluationFile = regexp.MustCompile(`^(control|candidate)(-[0-9]{3})?\.json$`)

func findTrace(id, dir string, output io.Writer) error {
	if !cp.ValidID(id) {
		return errors.New("invalid evaluation ID")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errors.New("results directory unavailable")
	}
	type evaluation = struct {
		Payload struct {
			EvaluationID string `json:"evaluation_id"`
			Target       struct {
				ExecutionID string `json:"execution_id"`
			} `json:"target"`
		} `json:"payload"`
		Trace *telemetry.TraceCorrelation `json:"trace"`
	}
	var match *evaluation
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !evaluationFile.MatchString(entry.Name()) {
			continue
		}
		body, err := readFile(filepath.Join(dir, entry.Name()), backbone.MaxEventBytes)
		var event evaluation
		if err != nil || json.Unmarshal(body, &event) != nil {
			return errors.New("saved evaluation envelope unreadable")
		}
		if event.Payload.EvaluationID != id {
			continue
		}
		if _, err := backbone.Parse(body); err != nil || event.Payload.Target.ExecutionID == "" {
			return errors.New("invalid saved evaluation envelope")
		}
		if match != nil {
			return errors.New("evaluation ID is ambiguous in this results directory")
		}
		match = &event
	}
	if match == nil {
		return errors.New("evaluation ID not found in this results directory")
	}
	if match.Trace == nil {
		return errors.New("evaluation has no recorded runtime trace")
	}
	return json.NewEncoder(output).Encode(struct {
		EvaluationID string `json:"evaluation_id"`
		ExecutionID  string `json:"execution_id"`
		telemetry.TraceCorrelation
	}{id, match.Payload.Target.ExecutionID, *match.Trace})
}
