package shadow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/sdk/go/telemetry"
)

type latencyPublisher struct {
	client  *http.Client
	url     string
	token   string
	version string
	timeout time.Duration
	slots   chan struct{}
}

func newLatencyPublisher(cfg config, client *http.Client, token string, timeout time.Duration) (*latencyPublisher, error) {
	u, err := serviceURL(cfg.Registry.URL, cfg.AllowLoopbackHTTP, false)
	if err != nil {
		return nil, err
	}
	u.Path = "/v1/organizations/" + cfg.Scope.OrganizationID + "/projects/" + cfg.Scope.ProjectID +
		"/environments/" + cfg.Scope.EnvironmentID + "/serving-latency"
	version := cfg.ServingLatencyVersion
	switch version {
	case "":
		version = cp.ServingLatencyVersion
	case cp.ServingLatencyVersion, cp.ServingLatencyCostVersion, cp.ServingOutcomeVersion, cp.ServingTraceVersion:
	default:
		return nil, errors.New("unsupported serving latency schema version")
	}
	return &latencyPublisher{client, u.String(), token, version, timeout, make(chan struct{}, cfg.MaxInFlight)}, nil
}

func (s *server) scheduleLatency(protected *protectedExecution, result terminal, trace *telemetry.TraceCorrelation) {
	if s.latency == nil || protected == nil || result.Millis == nil {
		return
	}
	version := s.latency.version
	publishesOutcome := version == cp.ServingOutcomeVersion || version == cp.ServingTraceVersion
	if result.Outcome == "failed" && !publishesOutcome {
		return
	}
	assignment := protected.assignment
	s.admission.Lock()
	defer s.admission.Unlock()
	if s.stopped {
		return
	}
	select {
	case s.latency.slots <- struct{}{}:
	default:
		log.Print("serving latency publication capacity reached")
		return
	}
	receipt := cp.ServingLatencyReceipt{
		Version: version, Scope: result.Scope, ExecutionID: result.Execution, Purpose: result.Purpose,
		AssignmentID: assignment.AssignmentID, SnapshotID: assignment.ConfigSnapshotID,
		ExperimentID: assignment.ExperimentID, ExperimentVersion: assignment.ExperimentVersion,
		VariantID: assignment.VariantID, Pipeline: assignment.Pipeline, DurationMillis: *result.Millis,
	}
	if receipt.Version != cp.ServingLatencyVersion {
		receipt.CostUSDMicros = &result.Cost.Micros
	}
	if publishesOutcome {
		receipt.Outcome = result.Outcome
	}
	if version == cp.ServingTraceVersion {
		receipt.Trace = trace
	}
	s.workers.Go(func() {
		defer func() { <-s.latency.slots }()
		if err := s.latency.publish(receipt); err != nil {
			log.Print("serving latency receipt could not be saved")
		}
	})
}

func (p *latencyPublisher) publish(receipt cp.ServingLatencyReceipt) error {
	ctx, cancel := context.WithTimeout(context.Background(), p.timeout)
	defer cancel()
	body, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return errors.New("serving latency publication rejected")
	}
	return nil
}
