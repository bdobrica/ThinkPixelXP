package postgres

import (
	"encoding/json"

	cp "thinkpixelxp/controlplane"
)

func (t *transaction) InsertServingLatency(receipt cp.ServingLatencyReceipt, body []byte) error {
	result, err := t.tx.ExecContext(t.ctx, `INSERT INTO xp.serving_latency
 (organization_id, project_id, environment_id, execution_id, experiment_id, experiment_version, variant_id, duration_ms, cost_usd_micros, outcome, body)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,nullif($10,''),$11) ON CONFLICT DO NOTHING`,
		t.args(receipt.ExecutionID, receipt.ExperimentID, receipt.ExperimentVersion, receipt.VariantID, receipt.DurationMillis, receipt.CostUSDMicros, receipt.Outcome, body)...)
	if err != nil {
		return err
	}
	if inserted, err := result.RowsAffected(); err != nil || inserted == 1 {
		return err
	}
	var identical bool
	err = t.tx.QueryRowContext(t.ctx, "SELECT body=$5::jsonb FROM xp.serving_latency WHERE "+whereScope+" AND execution_id=$4",
		t.args(receipt.ExecutionID, body)...).Scan(&identical)
	if err == nil && !identical {
		return cp.ErrConflict
	}
	return err
}

func (t *transaction) ServingLatency(id string, version int64) ([]cp.ServingLatencyArm, error) {
	rows, err := t.tx.QueryContext(t.ctx, `SELECT variant_id,
 count(*) FILTER (WHERE outcome IS DISTINCT FROM 'failed'),
 coalesce(avg(duration_ms) FILTER (WHERE outcome IS DISTINCT FROM 'failed'), 0)::double precision,
 count(cost_usd_micros) FILTER (WHERE outcome IS DISTINCT FROM 'failed'),
 coalesce((sum(cost_usd_micros) FILTER (WHERE outcome IS DISTINCT FROM 'failed'))::text, ''),
 count(*) FILTER (WHERE outcome = 'completed'),
 count(*) FILTER (WHERE outcome = 'failed')
 FROM xp.serving_latency WHERE `+whereScope+` AND experiment_id=$4 AND experiment_version=$5
 GROUP BY variant_id ORDER BY variant_id`, t.args(id, version)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var arms []cp.ServingLatencyArm
	for rows.Next() {
		var arm cp.ServingLatencyArm
		var cost cp.ServingCost
		var outcome cp.ServingOutcomeArm
		if err := rows.Scan(&arm.VariantID, &arm.MeasuredExecutions, &arm.MeanDurationMillis,
			&cost.MeasuredExecutions, &cost.TotalUSDMicros, &outcome.Completed, &outcome.Failed); err != nil {
			return nil, err
		}
		if cost.MeasuredExecutions != 0 {
			arm.Cost = &cost
		}
		if outcome.Completed != 0 || outcome.Failed != 0 {
			outcome.VariantID = arm.VariantID
			arm.Outcome = &outcome
		}
		arms = append(arms, arm)
	}
	return arms, rows.Err()
}

func (t *transaction) ServingExecutions(id string, version int64, variant, outcome, after string, limit int) ([]cp.ServingExecution, error) {
	rows, err := t.tx.QueryContext(t.ctx, `SELECT execution_id, body->'trace'
 FROM xp.serving_latency WHERE `+whereScope+` AND experiment_id=$4 AND experiment_version=$5
 AND variant_id=$6 AND outcome=$7 AND execution_id > $8
 ORDER BY execution_id LIMIT $9`, t.args(id, version, variant, outcome, after, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var executions []cp.ServingExecution
	for rows.Next() {
		var execution cp.ServingExecution
		var trace []byte
		if err := rows.Scan(&execution.ExecutionID, &trace); err != nil {
			return nil, err
		}
		if len(trace) != 0 {
			if err := json.Unmarshal(trace, &execution.Trace); err != nil {
				return nil, err
			}
		}
		executions = append(executions, execution)
	}
	return executions, rows.Err()
}
