package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/statistics"
)

// AnalysisPreview holds one startup snapshot computed by the same analyzer as
// the CLI. Subject-level inputs stay outside the HTTP response.
type AnalysisPreview struct {
	scope        xp.Scope
	experimentID string
	version      int64
	iteration    map[string]any
	result       []byte
}

func LoadAnalysisPreview(ctx context.Context, planFile, projectionFile string) (*AnalysisPreview, error) {
	plan, projection, err := statistics.ReadPreviewInputs(planFile, projectionFile)
	if err != nil {
		return nil, err
	}
	result, err := statistics.Analyze(ctx, plan.Scope, plan, projection, time.Now().UTC().Format(time.RFC3339Nano), nil)
	if err != nil {
		return nil, errors.New("analysis preview inputs cannot be analyzed")
	}
	body, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	for _, ref := range projection.References {
		if ref.Kind == "iterations" && ref.ID == plan.ExperimentID && ref.Version == plan.ExperimentVersion {
			iteration, err := contracts.Validate(contracts.Semantic+"ExperimentVersion", ref.Body)
			if err != nil {
				return nil, err
			}
			return &AnalysisPreview{plan.Scope, plan.ExperimentID, plan.ExperimentVersion, iteration, body}, nil
		}
	}
	return nil, statistics.ErrInput
}

func (p *AnalysisPreview) get(ctx context.Context, service *Service, scope xp.Scope, id string, version int64) ([]byte, error) {
	if p == nil || p.scope != scope || p.experimentID != id || p.version != version {
		return nil, ErrNotFound
	}
	body, err := service.Get(ctx, scope, Iterations, id, version)
	if err != nil {
		return nil, err
	}
	published, err := contracts.Validate(contracts.Semantic+"ExperimentVersion", body)
	if err != nil {
		return nil, err
	}
	if !contracts.EqualValue(published, p.iteration) {
		return nil, ErrConflict
	}
	return p.result, nil
}
