package postgres

import cp "thinkpixelxp/controlplane"

func (t *transaction) InsertServingLatency(receipt cp.ServingLatencyReceipt, body []byte) error {
	result, err := t.tx.ExecContext(t.ctx, `INSERT INTO xp.serving_latency
 (organization_id, project_id, environment_id, execution_id, experiment_id, experiment_version, variant_id, duration_ms, cost_usd_micros, body)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT DO NOTHING`,
		t.args(receipt.ExecutionID, receipt.ExperimentID, receipt.ExperimentVersion, receipt.VariantID, receipt.DurationMillis, receipt.CostUSDMicros, body)...)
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
	rows, err := t.tx.QueryContext(t.ctx, `SELECT variant_id, count(*), avg(duration_ms)::double precision,
 count(cost_usd_micros), coalesce(sum(cost_usd_micros)::text, '')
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
		if err := rows.Scan(&arm.VariantID, &arm.MeasuredExecutions, &arm.MeanDurationMillis,
			&cost.MeasuredExecutions, &cost.TotalUSDMicros); err != nil {
			return nil, err
		}
		if cost.MeasuredExecutions != 0 {
			arm.Cost = &cost
		}
		arms = append(arms, arm)
	}
	return arms, rows.Err()
}
