// Test-only JSON adapter for cross-language conformance, not a shipped service.
package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	xp "thinkpixelxp/sdk/go/assignment"
)

type Action struct {
	Op           string          `json:"op"`
	Snapshot     json.RawMessage `json:"snapshot"`
	ExperimentID string          `json:"experiment_id"`
	Subject      xp.Subject      `json:"subject"`
	Purpose      *string         `json:"purpose"`
	WorkflowID   string          `json:"workflow_instance_id"`
	Scope        xp.Scope        `json:"scope"`
	Experiment   xp.Experiment   `json:"experiment"`
	Mode         string          `json:"mode"`
	Digest       string          `json:"digest"`
	Variants     []xp.Variant    `json:"variants"`
	Bucket       int64           `json:"bucket"`
}

func main() {
	var input struct {
		Scope   xp.Scope `json:"scope"`
		Actions []Action `json:"actions"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil {
		panic(err)
	}
	store := xp.NewMemoryStore()
	mode := "true"
	counter := 0
	var client *xp.Client
	var last xp.Result
	reset := func() {
		client, _ = xp.NewClient(input.Scope, func(xp.ArtifactReference, xp.Subject) (bool, error) {
			if mode == "error" || mode == "nonboolean" {
				return false, errors.New("fixture")
			}
			return mode == "true", nil
		}, xp.Options{Store: store, Clock: func() string { return "2026-09-12T10:00:00Z" }, IDFactory: func() string { counter++; return fmt.Sprintf("assignment-%d", counter) }})
	}
	reset()
	results := []any{}
	for _, a := range input.Actions {
		var out any
		var err error
		switch a.Op {
		case "refresh":
			out = client.RefreshJSON(a.Snapshot)
		case "outage":
			out = client.RefreshFrom(func() ([]byte, error) { return nil, errors.New("offline") })
		case "restart":
			reset()
			out = true
		case "eligibility":
			mode = a.Mode
			out = true
		case "mutate":
			if last.Assignment != nil {
				last.Assignment.VariantID = "tampered"
			}
			out = true
		case "decide":
			purpose := "production"
			if a.Purpose != nil {
				purpose = *a.Purpose
			}
			last, err = client.Decide(a.ExperimentID, a.Subject, purpose, a.WorkflowID)
			// Detach the result before the mutation probe changes last.
			data, _ := json.Marshal(last)
			var detached any
			_ = json.Unmarshal(data, &detached)
			out = detached
		case "hash":
			out, err = xp.HashDetails(a.Scope, a.Experiment, a.Subject)
		case "bucket":
			var digest [32]byte
			var b []byte
			b, err = hex.DecodeString(a.Digest)
			copy(digest[:], b)
			out = xp.Bucket(digest)
		case "variant":
			var v xp.Variant
			v, err = xp.VariantForBucket(a.Variants, a.Bucket)
			out = v.VariantID
		default:
			err = errors.New("unknown operation")
		}
		if err != nil {
			out = map[string]string{"error": "invalid_input"}
		}
		results = append(results, out)
	}
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		panic(err)
	}
}
