// Package telemetry provides opt-in diagnostic correlation, never assignment or
// execution authority. It does not configure global providers or emit evidence.
package telemetry

import (
	"context"
	"encoding/json"
	"errors"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
)

const (
	Schema                          = "urn:thinkpixel:xp:telemetry-context:1.0.0"
	ExperimentID      attribute.Key = "experiment.id"
	ExperimentVersion attribute.Key = "experiment.version"
	Variant           attribute.Key = "experiment.variant"
	AssignmentID      attribute.Key = "experiment.assignment_id"
	PipelineID        attribute.Key = "pipeline.id"
	PipelineVersion   attribute.Key = "pipeline.version"
	Purpose           attribute.Key = "execution.purpose"
	WorkflowID        attribute.Key = "workflow_instance.id"
)

var ErrContext = errors.New("invalid or mismatched XP telemetry context")

// ExperimentContext contains only opaque diagnostic identities. Pipeline is the
// originally assigned pipeline, not a claim about realized fallback execution.
type ExperimentContext struct {
	SchemaVersion      string               `json:"schema_version"`
	Scope              xp.Scope             `json:"scope"`
	ExperimentID       string               `json:"experiment_id"`
	ExperimentVersion  int64                `json:"experiment_version"`
	VariantID          string               `json:"variant_id"`
	AssignmentID       string               `json:"assignment_id"`
	Pipeline           xp.PipelineReference `json:"pipeline"`
	ExecutionPurpose   string               `json:"execution_purpose"`
	WorkflowInstanceID string               `json:"workflow_instance_id,omitempty"`
}

type contextKey struct{}

func validate(c ExperimentContext) error {
	b, err := json.Marshal(c)
	if err != nil {
		return ErrContext
	}
	if _, err = contracts.Validate(Schema, b); err != nil {
		return ErrContext
	}
	return nil
}

// FromAssignment copies a retained assignment; it neither decides nor publishes.
// Workflow identity is supplied unchanged by the execution owner.
func FromAssignment(scope xp.Scope, a xp.Assignment, purpose, workflow string) (ExperimentContext, error) {
	b, err := json.Marshal(a)
	if err != nil {
		return ExperimentContext{}, ErrContext
	}
	if _, err = contracts.Validate(contracts.Semantic+"Assignment", b); err != nil {
		return ExperimentContext{}, ErrContext
	}
	if a.Subject.Unit == "workflow_instance" && workflow != a.Subject.SubjectID {
		return ExperimentContext{}, ErrContext
	}
	c := ExperimentContext{"1.0.0", scope, a.ExperimentID, a.ExperimentVersion, a.VariantID, a.AssignmentID, a.Pipeline, purpose, workflow}
	return c, validate(c)
}

// WithContext installs validated diagnostic metadata. The caller owns scope
// authorization and must not use this value as a decision or workflow pin.
func WithContext(ctx context.Context, c ExperimentContext) (context.Context, error) {
	if err := validate(c); err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, contextKey{}, c), nil
}

func FromContext(ctx context.Context) (ExperimentContext, bool) {
	c, ok := ctx.Value(contextKey{}).(ExperimentContext)
	return c, ok && c.SchemaVersion != ""
}

// Annotate decorates the current span, including tenant dimensions for scoped
// queries. No subject ID, payload, credentials, or automatic exposure is emitted.
// Start a fresh execution span before changing assignment or purpose.
func Annotate(ctx context.Context) {
	c, ok := FromContext(ctx)
	if !ok {
		return
	}
	attrs := []attribute.KeyValue{
		attribute.String("xp.schema_version", c.SchemaVersion),
		attribute.String("xp.organization_id", c.Scope.OrganizationID),
		attribute.String("xp.project_id", c.Scope.ProjectID),
		attribute.String("xp.environment_id", c.Scope.EnvironmentID),
		ExperimentID.String(c.ExperimentID), ExperimentVersion.Int64(c.ExperimentVersion),
		Variant.String(c.VariantID), AssignmentID.String(c.AssignmentID),
		PipelineID.String(c.Pipeline.PipelineID), PipelineVersion.Int64(c.Pipeline.PipelineVersion),
		Purpose.String(c.ExecutionPurpose),
	}
	if c.WorkflowInstanceID != "" {
		attrs = append(attrs, WorkflowID.String(c.WorkflowInstanceID))
	}
	trace.SpanFromContext(ctx).SetAttributes(attrs...)
}

type TraceCorrelation struct {
	TraceID string `json:"trace_id"`
	SpanID  string `json:"span_id,omitempty"`
}

// Correlation returns nil when tracing is absent. Unsampled valid contexts still
// correlate; evidence must never depend on sampling, recording, or export success.
func Correlation(ctx context.Context) *TraceCorrelation {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return nil
	}
	return &TraceCorrelation{sc.TraceID().String(), sc.SpanID().String()}
}
