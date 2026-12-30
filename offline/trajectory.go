package offline

import (
	"context"
	"errors"

	"thinkpixelxp/contracts"
	"thinkpixelxp/objectstore"
	xp "thinkpixelxp/sdk/go/assignment"
)

const TrajectoryMediaType = "application/vnd.thinkpixel.xp.trajectory-summary+json"
const trajectorySchema = "urn:thinkpixel:xp:offline:trajectory-summary:1.0.0"
const maxTrajectoryBytes = 1024

// ValidateTrajectory checks the closed format and its binding to an evaluation.
func ValidateTrajectory(body []byte, evaluationID, status string) error {
	if len(body) > maxTrajectoryBytes || !contracts.BoundedNumbers(body) {
		return errors.New("trajectory summary is invalid or too large")
	}
	summary, err := contracts.Validate(trajectorySchema, body)
	if err != nil || summary["evaluation_id"] != evaluationID || summary["status"] != status {
		return errors.New("trajectory summary does not match the saved evaluation")
	}
	return nil
}

func (r Runner) retainTrajectory(ctx context.Context, result Result, terminal document) (xp.ArtifactReference, error) {
	// Project only named, validated metadata. Never serialize the raw receipt
	// or include arbitrary keys or values from state, outcomes, or traces.
	summary := document{
		"schema_version": "1.0.0", "evaluation_id": result.EvaluationID, "arm": result.Arm, "status": result.Status,
		"turns": terminal["turns"], "tool_calls": terminal["tool_calls"], "cost": terminal["cost"],
	}
	if duration, ok := terminal["duration_ms"]; ok {
		summary["duration_ms"] = duration
	}
	body := wire(summary)
	if err := ValidateTrajectory(body, result.EvaluationID, result.Status); err != nil {
		return xp.ArtifactReference{}, err
	}
	ref := xp.ArtifactReference{Digest: objectstore.Digest(body), MediaType: TrajectoryMediaType}
	if err := r.StoreTrajectory(ctx, ref, body); err != nil {
		return xp.ArtifactReference{}, errors.New("could not retain trajectory summary; reconcile using the saved trial ID")
	}
	return ref, nil
}
