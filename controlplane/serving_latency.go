package controlplane

import (
	"context"
	"encoding/json"

	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/telemetry"
)

const (
	ServingLatencyVersion     = "1.0.0"
	ServingLatencyCostVersion = "1.1.0"
	ServingOutcomeVersion     = "1.2.0"
	ServingTraceVersion       = "1.3.0"
	ServingLatencySchema      = "urn:thinkpixel:xp:serving-latency:1.0.0#/$defs/"
	servingLatencyCostSchema  = "urn:thinkpixel:xp:serving-latency:1.1.0#/$defs/"
	servingOutcomeSchema      = "urn:thinkpixel:xp:serving-latency:1.2.0#/$defs/"
	servingTraceSchema        = "urn:thinkpixel:xp:serving-latency:1.3.0#/$defs/"
)

// ServingLatencyReceipt joins validated runtime telemetry to the retained
// assignment. It carries no subject, input, reply, or runtime credentials.
type ServingLatencyReceipt struct {
	Version           string                      `json:"schema_version"`
	Scope             xp.Scope                    `json:"scope"`
	ExecutionID       string                      `json:"execution_id"`
	Purpose           string                      `json:"execution_purpose"`
	AssignmentID      string                      `json:"assignment_id"`
	SnapshotID        string                      `json:"config_snapshot_id"`
	ExperimentID      string                      `json:"experiment_id"`
	ExperimentVersion int64                       `json:"experiment_version"`
	VariantID         string                      `json:"variant_id"`
	Pipeline          xp.PipelineReference        `json:"pipeline"`
	DurationMillis    uint64                      `json:"duration_ms"`
	CostUSDMicros     *uint64                     `json:"cost_usd_micros,omitempty"`
	Outcome           string                      `json:"outcome,omitempty"`
	Trace             *telemetry.TraceCorrelation `json:"trace,omitempty"`
}

type ServingLatencyArm struct {
	VariantID          string             `json:"variant_id"`
	MeasuredExecutions int64              `json:"measured_executions"`
	MeanDurationMillis float64            `json:"mean_duration_ms"`
	Cost               *ServingCost       `json:"cost,omitempty"`
	Outcome            *ServingOutcomeArm `json:"-"`
}

type ServingCost struct {
	MeasuredExecutions int64  `json:"measured_executions"`
	TotalUSDMicros     string `json:"total_usd_micros"`
}

type ServingOutcomeArm struct {
	VariantID string `json:"variant_id"`
	Completed int64  `json:"completed"`
	Failed    int64  `json:"failed"`
}

type ServingFailure struct {
	ExecutionID string                      `json:"execution_id"`
	Trace       *telemetry.TraceCorrelation `json:"trace,omitempty"`
}

func (s *Service) recordServingLatency(ctx context.Context, scope xp.Scope, body []byte) error {
	if !contracts.BoundedNumbers(body) {
		return ErrInvalid
	}
	var envelope struct {
		Version string `json:"schema_version"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return ErrInvalid
	}
	var schema string
	switch envelope.Version {
	case ServingLatencyVersion:
		schema = ServingLatencySchema
	case ServingLatencyCostVersion:
		schema = servingLatencyCostSchema
	case ServingOutcomeVersion:
		schema = servingOutcomeSchema
	case ServingTraceVersion:
		schema = servingTraceSchema
	default:
		return ErrInvalid
	}
	doc, err := contracts.Validate(schema+"Receipt", body)
	if err != nil {
		return ErrInvalid
	}
	normalized, err := json.Marshal(doc)
	var receipt ServingLatencyReceipt
	if err != nil || json.Unmarshal(normalized, &receipt) != nil || receipt.Scope != scope {
		return ErrInvalid
	}
	return s.Repository.WithScope(ctx, scope, true, func(tx Tx) error {
		if _, err := tx.Get(Iterations, receipt.ExperimentID, receipt.ExperimentVersion); err != nil {
			return err
		}
		raw, err := tx.Snapshot(receipt.SnapshotID)
		if err != nil {
			return err
		}
		snapshot, err := xp.ParseSnapshot(raw)
		if err != nil || snapshot.Scope != scope || snapshot.SnapshotID != receipt.SnapshotID {
			return ErrConflict
		}
		for _, experiment := range snapshot.Experiments {
			if experiment.ExperimentID != receipt.ExperimentID || experiment.ExperimentVersion != receipt.ExperimentVersion {
				continue
			}
			for _, variant := range experiment.Variants {
				if variant.VariantID == receipt.VariantID && variant.Pipeline == receipt.Pipeline {
					return tx.InsertServingLatency(receipt, normalized)
				}
			}
		}
		return ErrConflict
	})
}

func (s *Service) servingFailures(ctx context.Context, scope xp.Scope, id string, version int64, variant, after string) ([]byte, error) {
	if !ValidID(variant) || after != "" && !ValidID(after) {
		return nil, ErrInvalid
	}
	const pageSize = 50
	page := struct {
		Version   string           `json:"schema_version"`
		Failures  []ServingFailure `json:"failures"`
		NextAfter string           `json:"next_after,omitempty"`
	}{Version: ServingTraceVersion, Failures: []ServingFailure{}}
	err := s.Repository.WithScope(ctx, scope, false, func(tx Tx) error {
		if _, err := tx.Get(Iterations, id, version); err != nil {
			return err
		}
		failures, err := tx.ServingFailures(id, version, variant, after, pageSize+1)
		if err != nil {
			return err
		}
		if len(failures) > pageSize {
			page.NextAfter = failures[pageSize-1].ExecutionID
			failures = failures[:pageSize]
		}
		page.Failures = append(page.Failures, failures...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(page)
}

func (s *Service) servingLatency(ctx context.Context, scope xp.Scope, id string, version int64, schemaVersion string) ([]byte, error) {
	switch schemaVersion {
	case "":
		schemaVersion = ServingLatencyVersion
	case ServingLatencyVersion, ServingLatencyCostVersion, ServingOutcomeVersion:
	default:
		return nil, ErrInvalid
	}
	summary := struct {
		Version  string              `json:"schema_version"`
		Arms     []ServingLatencyArm `json:"arms"`
		Outcomes []ServingOutcomeArm `json:"outcomes,omitempty"`
	}{Version: schemaVersion, Arms: []ServingLatencyArm{}}
	err := s.Repository.WithScope(ctx, scope, false, func(tx Tx) error {
		if _, err := tx.Get(Iterations, id, version); err != nil {
			return err
		}
		arms, err := tx.ServingLatency(id, version)
		if err != nil {
			return err
		}
		for _, arm := range arms {
			if schemaVersion == ServingOutcomeVersion && arm.Outcome != nil {
				summary.Outcomes = append(summary.Outcomes, *arm.Outcome)
			}
			if arm.MeasuredExecutions == 0 {
				continue
			}
			if schemaVersion == ServingLatencyVersion {
				arm.Cost = nil
			}
			summary.Arms = append(summary.Arms, arm)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(summary)
}
