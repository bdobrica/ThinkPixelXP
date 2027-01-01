package controlplane

import (
	"context"
	"encoding/json"

	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
)

const ServingLatencySchema = "urn:thinkpixel:xp:serving-latency:1.0.0#/$defs/"

// ServingLatencyReceipt joins a validated runtime duration to the retained
// assignment. It carries no subject, input, reply, or runtime credentials.
type ServingLatencyReceipt struct {
	Version           string               `json:"schema_version"`
	Scope             xp.Scope             `json:"scope"`
	ExecutionID       string               `json:"execution_id"`
	Purpose           string               `json:"execution_purpose"`
	AssignmentID      string               `json:"assignment_id"`
	SnapshotID        string               `json:"config_snapshot_id"`
	ExperimentID      string               `json:"experiment_id"`
	ExperimentVersion int64                `json:"experiment_version"`
	VariantID         string               `json:"variant_id"`
	Pipeline          xp.PipelineReference `json:"pipeline"`
	DurationMillis    uint64               `json:"duration_ms"`
}

type ServingLatencyArm struct {
	VariantID          string  `json:"variant_id"`
	MeasuredExecutions int64   `json:"measured_executions"`
	MeanDurationMillis float64 `json:"mean_duration_ms"`
}

func (s *Service) recordServingLatency(ctx context.Context, scope xp.Scope, body []byte) error {
	if !contracts.BoundedNumbers(body) {
		return ErrInvalid
	}
	doc, err := contracts.Validate(ServingLatencySchema+"Receipt", body)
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

func (s *Service) servingLatency(ctx context.Context, scope xp.Scope, id string, version int64) ([]byte, error) {
	summary := struct {
		Version string              `json:"schema_version"`
		Arms    []ServingLatencyArm `json:"arms"`
	}{"1.0.0", []ServingLatencyArm{}}
	err := s.Repository.WithScope(ctx, scope, false, func(tx Tx) error {
		if _, err := tx.Get(Iterations, id, version); err != nil {
			return err
		}
		arms, err := tx.ServingLatency(id, version)
		summary.Arms = append(summary.Arms, arms...)
		return err
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(summary)
}
