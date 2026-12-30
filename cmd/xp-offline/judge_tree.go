package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"thinkpixelxp/backbone"
	"thinkpixelxp/contracts"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/objectstore"
	"thinkpixelxp/objectstore/artifacts"
	"thinkpixelxp/offline/judge"
	xp "thinkpixelxp/sdk/go/assignment"
)

func judgeMaxChecks() (int, error) {
	value := os.Getenv("XP_JUDGE_MAX_CHECKS")
	if value == "" {
		return 8, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 {
		return 0, errors.New("XP_JUDGE_MAX_CHECKS must be a positive integer")
	}
	return n, nil
}

func tryJudge(ctx context.Context, scope xp.Scope, sourcePath, definitionPath, inputDigest string, output io.Writer) error {
	source, err := readFile(sourcePath, backbone.MaxEventBytes)
	if err != nil {
		return err
	}
	trial, err := judge.TrialInput(scope, source, inputDigest)
	if err != nil {
		return err
	}
	body, err := readFile(definitionPath, judge.MaxArtifactBytes)
	if err != nil {
		return err
	}
	timeout, err := duration("XP_OFFLINE_REQUEST_TIMEOUT", 30*time.Second)
	if err != nil {
		return err
	}
	worker, closeWorker, err := configureJudgeWorker(ctx, scope, timeout)
	if err != nil {
		return err
	}
	defer closeWorker()
	definition, err := judge.ParseDefinition(body, worker.MaxChecks)
	if err != nil {
		return err
	}
	report, err := worker.Try(ctx, trial, definition)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		return err
	}
	if report.FailureCode != "" {
		return errors.New(report.FailureCode)
	}
	return nil
}

func publishJudge(ctx context.Context, scope xp.Scope, path string, evaluator judge.Evaluator, output io.Writer) error {
	body, err := readFile(path, judge.MaxArtifactBytes)
	if err != nil {
		return err
	}
	limit, err := judgeMaxChecks()
	if err != nil {
		return err
	}
	definition, err := judge.ParseDefinition(body, limit)
	if err != nil {
		return err
	}
	timeout, err := duration("XP_OFFLINE_REQUEST_TIMEOUT", 30*time.Second)
	if err != nil {
		return err
	}
	registry, err := endpoint("XP_OFFLINE_CONTROL", timeout)
	if err != nil {
		return err
	}
	resolver, err := artifacts.FromEnvironment()
	if err != nil {
		return errors.New("configured judge artifact store unavailable")
	}
	model, _ := json.Marshal(map[string]string{"model": definition.Model})
	binding, _ := json.Marshal(map[string]string{"adapter": judge.TreeAdapter, "version": judge.TreeVersion})
	record := map[string]any{
		"schema_version": "1.0.0", "scope": scope, "kind": "model", "name": evaluator.ID,
		"evaluator_id": evaluator.ID, "evaluator_version": evaluator.Version,
		"published_at": time.Now().UTC().Format(time.RFC3339Nano),
	}
	for _, artifact := range []struct {
		field, mediaType string
		body             []byte
	}{
		{"configuration", judge.TreeMediaType, body},
		{"implementation", "application/json", binding},
		{"judge_model", "application/json", model},
		{"output_schema", "application/schema+json", []byte(`{"type":"boolean"}`)},
	} {
		ref := xp.ArtifactReference{Digest: objectstore.Digest(artifact.body), MediaType: artifact.mediaType}
		err := func() error {
			ctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			return artifacts.Put(ctx, resolver, scope, ref, artifact.body)
		}()
		if err != nil {
			return fmt.Errorf("could not store judge %s artifact in the configured scope", artifact.field)
		}
		record[artifact.field] = ref
	}
	record["judge_prompt"], record["rubric"] = record["configuration"], record["configuration"]
	wire, _ := json.Marshal(record)
	if err := registry.PublishEvaluator(ctx, scope, wire); err != nil {
		// A repeated invocation has a new publication time. Check whether
		// the same definition is already published at the requested version.
		existing, getErr := registry.Get(ctx, scope, cp.Evaluators, evaluator.ID, evaluator.Version)
		doc, parseErr := contracts.Validate(contracts.Semantic+"EvaluatorDefinition", existing)
		if getErr != nil || parseErr != nil {
			return fmt.Errorf("judge publication not confirmed: %w", err)
		}
		record["published_at"] = doc["published_at"]
		retry, _ := json.Marshal(record)
		expected, parseErr := contracts.Validate(contracts.Semantic+"EvaluatorDefinition", retry)
		if parseErr != nil || !contracts.EqualValue(doc, expected) {
			return fmt.Errorf("judge publication not confirmed: %w", err)
		}
	}
	_, err = fmt.Fprintf(output, "Published %s version %d\n", evaluator.ID, evaluator.Version)
	return err
}

func explainJudge(ctx context.Context, scope xp.Scope, event []byte, output io.Writer) error {
	var saved struct {
		Payload struct {
			Artifacts []xp.ArtifactReference `json:"artifacts"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(event, &saved); err != nil {
		return errors.New("invalid saved judgment")
	}
	for _, ref := range saved.Payload.Artifacts {
		if ref.MediaType != judge.PathMediaType {
			continue
		}
		timeout, err := duration("XP_OFFLINE_REQUEST_TIMEOUT", 30*time.Second)
		if err != nil {
			return err
		}
		resolver, err := artifacts.FromEnvironment()
		if err != nil {
			return errors.New("configured judge artifact resolver unavailable")
		}
		body, err := readJudgeArtifact(ctx, resolver, scope, ref, timeout)
		if err != nil || len(body) > judge.MaxArtifactBytes || objectstore.Digest(body) != ref.Digest {
			return errors.New("scoped decision path unavailable or digest mismatch")
		}
		if _, err := contracts.Validate(judge.TreeSchema+"Path", body); err != nil {
			return errors.New("invalid retained decision path")
		}
		var display bytes.Buffer
		if err := json.Indent(&display, body, "", "  "); err != nil {
			return err
		}
		_, err = fmt.Fprintln(output, display.String())
		return err
	}
	return errors.New("saved judgment has no decision path")
}

func readJudgeArtifact(ctx context.Context, resolver cp.ArtifactResolver, scope xp.Scope, ref xp.ArtifactReference, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ref.Locator = nil
	file, err := resolver.Open(ctx, scope, ref)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, judge.MaxArtifactBytes+1))
}
