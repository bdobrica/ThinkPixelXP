// xp-offline runs one controlled scenario against two published pipelines.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/datasets"
	"thinkpixelxp/objectstore"
	"thinkpixelxp/objectstore/artifacts"
	"thinkpixelxp/offline"
	"thinkpixelxp/offline/transport"
	xp "thinkpixelxp/sdk/go/assignment"
)

func duration(name string, fallback time.Duration) (time.Duration, error) {
	if value := os.Getenv(name); value != "" {
		d, err := time.ParseDuration(value)
		if err != nil || d <= 0 {
			return 0, fmt.Errorf("%s must be a positive Go duration", name)
		}
		return d, nil
	}
	return fallback, nil
}

func readFile(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("regular input file unavailable or too large")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("input file unavailable")
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(body)) > limit {
		return nil, errors.New("input file unavailable or too large")
	}
	return body, nil
}

func endpointToken(name string) (string, error) {
	body, err := readFile(os.Getenv(name+"_TOKEN_FILE"), 4096)
	if err != nil {
		return "", fmt.Errorf("%s_TOKEN_FILE is required and must be readable", name)
	}
	return strings.TrimSpace(string(body)), nil
}

func endpoint(name string, timeout time.Duration) (*transport.Endpoint, error) {
	token, err := endpointToken(name)
	if err != nil {
		return nil, err
	}
	client, err := transport.New(os.Getenv(name+"_URL"), token, timeout, os.Getenv("XP_ALLOW_LOOPBACK_HTTP") == "1")
	if err != nil {
		return nil, fmt.Errorf("%s_URL or credential rejected: %w", name, err)
	}
	return client, nil
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func saveResult(dir, name string, body []byte) error {
	file, err := os.CreateTemp(dir, ".offline-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(body)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func trialFileStem(trial offline.Result) string {
	if trial.TrialIndex == 0 {
		return trial.Arm
	}
	return fmt.Sprintf("%s-%03d", trial.Arm, trial.TrialIndex)
}

func configuredScope() xp.Scope {
	return xp.Scope{OrganizationID: os.Getenv("XP_ORGANIZATION_ID"), ProjectID: os.Getenv("XP_PROJECT_ID"), EnvironmentID: os.Getenv("XP_ENVIRONMENT_ID")}
}

func run(ctx context.Context, args []string, output io.Writer) error {
	if len(args) > 0 && args[0] == "judge" {
		return judgeCommand(ctx, args[1:], output)
	}
	if len(args) == 3 && args[0] == "trace" {
		return findTrace(args[1], args[2], output)
	}
	if len(args) == 2 && args[0] == "compare" {
		return compareResults(args[1], output)
	}
	if len(args) == 2 && args[0] == "trajectory" {
		return readTrajectory(ctx, args[1], output)
	}
	if len(args) != 3 || args[0] != "run" {
		return errors.New("usage: xp-offline run REQUEST.json NEW_RESULTS_DIRECTORY\n       xp-offline compare RESULTS_DIRECTORY\n       xp-offline trace EVALUATION_ID RESULTS_DIRECTORY\n       xp-offline trajectory EVALUATION.json\n       xp-offline judge {submit|work|result} ...")
	}
	scope := configuredScope()
	producer := os.Getenv("XP_OFFLINE_PRODUCER_ID")
	if !cp.ValidScope(scope) || !cp.ValidID(producer) {
		return errors.New("configure the XP scope and XP_OFFLINE_PRODUCER_ID")
	}
	request, err := readFile(args[1], datasets.MaxBytes)
	if err != nil {
		return err
	}
	requestTimeout, err := duration("XP_OFFLINE_REQUEST_TIMEOUT", 30*time.Second)
	if err != nil {
		return err
	}
	trialTimeout, err := duration("XP_OFFLINE_TRIAL_TIMEOUT", 2*time.Minute)
	if err != nil {
		return err
	}
	registry, err := endpoint("XP_OFFLINE_CONTROL", requestTimeout)
	if err != nil {
		return err
	}
	runtime, err := endpoint("XP_OFFLINE_RUNTIME", requestTimeout)
	if err != nil {
		return err
	}
	events, err := endpoint("XP_OFFLINE_EVENTS", requestTimeout)
	if err != nil {
		return err
	}
	resolver, err := artifacts.FromEnvironment()
	if err != nil {
		return errors.New("configured offline artifact resolver unavailable")
	}
	var storeTrajectory func(context.Context, xp.ArtifactReference, []byte) error
	switch os.Getenv("XP_OFFLINE_RETAIN_TRAJECTORY") {
	case "", "0":
	case "1":
		s3Resolver, ok := resolver.(artifacts.Resolver)
		if !ok {
			return errors.New("trajectory retention requires XP_ARTIFACT_BACKEND=s3")
		}
		store, err := s3Resolver.Client.ForScope(scope)
		if err != nil {
			return err
		}
		storeTrajectory = func(ctx context.Context, ref xp.ArtifactReference, body []byte) error {
			ctx, cancel := context.WithTimeout(ctx, requestTimeout)
			defer cancel()
			return store.PutObject(ctx, objectstore.Key{Family: "artifacts", Digest: ref.Digest}, body)
		}
	default:
		return errors.New("XP_OFFLINE_RETAIN_TRAJECTORY must be 0 or 1")
	}
	resultsDir := args[2]
	if err := os.Mkdir(resultsDir, 0700); err != nil {
		return errors.New("could not create new private results directory")
	}
	if err := syncDirectory(filepath.Dir(resultsDir)); err != nil {
		return errors.New("could not sync new results directory")
	}
	read := func(ctx context.Context, ref xp.ArtifactReference) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, requestTimeout)
		defer cancel()
		ref.Locator = nil
		file, err := resolver.Open(ctx, scope, ref)
		if err != nil {
			return nil, errors.New("offline artifact unavailable")
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, datasets.MaxBytes+1))
		if err != nil || len(data) > datasets.MaxBytes || objectstore.Digest(data) != ref.Digest {
			return nil, errors.New("offline artifact verification failed")
		}
		return data, nil
	}
	runner := offline.Runner{
		Scope: scope, Producer: producer, Registry: registry, ReadArtifact: read, Runtime: runtime, TrialTimeout: trialTimeout,
		StoreTrajectory: storeTrajectory,
		Begin: func(trial offline.Result) error {
			body, err := json.Marshal(trial)
			if err != nil || saveResult(resultsDir, trialFileStem(trial)+".trial.json", body) != nil {
				return errors.New("could not persist trial identity before dispatch")
			}
			return nil
		},
		Record: func(ctx context.Context, trial offline.Result, envelope []byte) error {
			name := trialFileStem(trial) + ".json"
			if err := saveResult(resultsDir, name, envelope); err != nil {
				return errors.New("could not persist evaluation envelope")
			}
			if err := events.Publish(ctx, envelope); err != nil {
				return fmt.Errorf("evaluation saved as %s but ingress did not confirm custody: %w", name, err)
			}
			return nil
		},
	}
	results, runErr := runner.Run(ctx, request)
	encoder := json.NewEncoder(output)
	for _, result := range results {
		if err := encoder.Encode(result); err != nil {
			return errors.New("could not write summary; inspect the results directory")
		}
	}
	return runErr
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
