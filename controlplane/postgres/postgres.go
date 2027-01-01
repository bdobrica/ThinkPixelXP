// Package postgres implements the control-plane repository using PostgreSQL.
package postgres

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"net"
	"strings"
	cp "thinkpixelxp/controlplane"
	xp "thinkpixelxp/sdk/go/assignment"
)

//go:embed migrations/001_control.sql
var initialMigration string

//go:embed migrations/002_serving_latency.sql
var servingLatencyMigration string

//go:embed migrations/003_serving_cost.sql
var servingCostMigration string

//go:embed migrations/004_serving_outcome.sql
var servingOutcomeMigration string

type Repository struct{ DB *sql.DB }

func Open(ctx context.Context, dsn string) (*Repository, error) {
	if dsn == "" {
		return nil, errors.New("database connection string required")
	}
	configuration, e := pgx.ParseConfig(dsn)
	if e != nil {
		return nil, errors.New("invalid database configuration")
	}
	local := func(host string) bool {
		ip := net.ParseIP(host)
		return strings.HasPrefix(host, "/") || host == "localhost" || ip != nil && ip.IsLoopback()
	}
	if !local(configuration.Host) && (configuration.TLSConfig == nil || configuration.TLSConfig.InsecureSkipVerify) {
		return nil, errors.New("authenticated database TLS required")
	}
	for _, fallback := range configuration.Fallbacks {
		if !local(fallback.Host) && (fallback.TLSConfig == nil || fallback.TLSConfig.InsecureSkipVerify) {
			return nil, errors.New("insecure database fallback rejected")
		}
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, errors.New("database unavailable")
	}
	return &Repository{db}, nil
}

// Migrate applies pending migrations with a database-wide migration lock.
func (r *Repository) Migrate(ctx context.Context) error {
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(728159301)"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS public.xp_migrations (version integer PRIMARY KEY)"); err != nil {
		return err
	}
	for i, migration := range []string{initialMigration, servingLatencyMigration, servingCostMigration, servingOutcomeMigration} {
		version := i + 1
		var exists bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM public.xp_migrations WHERE version=$1)", version).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err = tx.ExecContext(ctx, migration); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO public.xp_migrations VALUES ($1)", version); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type transaction struct {
	ctx   context.Context
	tx    *sql.Tx
	scope xp.Scope
}

func (t *transaction) args(more ...any) []any {
	return append([]any{t.scope.OrganizationID, t.scope.ProjectID, t.scope.EnvironmentID}, more...)
}

const whereScope = "organization_id=$1 AND project_id=$2 AND environment_id=$3"

var tables = map[cp.Kind]string{cp.Experiments: "experiments", cp.Pipelines: "pipeline_manifests", cp.Iterations: "experiment_iterations", cp.Metrics: "metric_definitions", cp.Evaluators: "evaluator_definitions", cp.Datasets: "dataset_metadata"}

func table(k cp.Kind) (string, error) {
	name, ok := tables[k]
	if !ok {
		return "", cp.ErrInvalid
	}
	return "xp." + name, nil
}
func missing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return cp.ErrNotFound
	}
	return err
}
func (r *Repository) WithScope(ctx context.Context, scope xp.Scope, write bool, fn func(cp.Tx) error) error {
	if !cp.ValidScope(scope) {
		return cp.ErrInvalid
	}
	options := &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: !write}
	if write {
		options.Isolation = sql.LevelReadCommitted
	}
	tx, err := r.DB.BeginTx(ctx, options)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t := &transaction{ctx, tx, scope}
	query := "SELECT 1 FROM xp.environments WHERE " + whereScope
	if write {
		query += " FOR UPDATE"
	}
	var one int
	if err = tx.QueryRowContext(ctx, query, t.args()...).Scan(&one); err != nil {
		return missing(err)
	}
	if err = fn(t); err != nil {
		return err
	}
	return tx.Commit()
}
func (r *Repository) CreateScope(ctx context.Context, s xp.Scope, a cp.Audit) error {
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT INTO xp.organizations VALUES ($1) ON CONFLICT DO NOTHING", s.OrganizationID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO xp.projects VALUES ($1,$2) ON CONFLICT DO NOTHING", s.OrganizationID, s.ProjectID); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO xp.environments VALUES ($1,$2,$3) ON CONFLICT DO NOTHING", s.OrganizationID, s.ProjectID, s.EnvironmentID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		t := &transaction{ctx, tx, s}
		snapshot := xp.Snapshot{SchemaVersion: "1.0.0", Algorithm: "xp-sha256-v1", Scope: s, SnapshotID: "initial-" + a.AuditID, Revision: 1, Experiments: []xp.Experiment{}}
		body, _ := json.Marshal(snapshot)
		if err = t.SaveSnapshot(snapshot, body); err != nil {
			return err
		}
		if err = t.AppendAudit(a); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (t *transaction) Get(k cp.Kind, id string, v int64) ([]byte, error) {
	name, err := table(k)
	if err != nil {
		return nil, err
	}
	var b []byte
	err = t.tx.QueryRowContext(t.ctx, "SELECT body FROM "+name+" WHERE "+whereScope+" AND entity_id=$4 AND version=$5", t.args(id, v)...).Scan(&b)
	return b, missing(err)
}
func (t *transaction) LatestVersion(k cp.Kind, id string) (int64, error) {
	name, err := table(k)
	if err != nil {
		return 0, err
	}
	var v int64
	err = t.tx.QueryRowContext(t.ctx, "SELECT COALESCE(MAX(version),0) FROM "+name+" WHERE "+whereScope+" AND entity_id=$4", t.args(id)...).Scan(&v)
	return v, err
}
func (t *transaction) Insert(k cp.Kind, id string, v int64, b []byte) error {
	name, err := table(k)
	if err != nil {
		return err
	}
	_, err = t.tx.ExecContext(t.ctx, "INSERT INTO "+name+" (organization_id,project_id,environment_id,entity_id,version,body) VALUES ($1,$2,$3,$4,$5,$6)", t.args(id, v, b)...)
	return err
}
func (t *transaction) ListExperiments() ([]cp.ExperimentSummary, error) {
	rows, err := t.tx.QueryContext(t.ctx, `
		SELECT e.entity_id, e.body->>'name', COALESCE(o.experiment_version, 0), COALESCE(i.version, 0)
		FROM xp.experiments e
		LEFT JOIN xp.operational_state o
		  ON (o.organization_id, o.project_id, o.environment_id, o.experiment_id) =
		     (e.organization_id, e.project_id, e.environment_id, e.entity_id)
		LEFT JOIN xp.experiment_iterations i
		  ON (i.organization_id, i.project_id, i.environment_id, i.entity_id) =
		     (e.organization_id, e.project_id, e.environment_id, e.entity_id)
		WHERE e.organization_id=$1 AND e.project_id=$2 AND e.environment_id=$3
		ORDER BY e.entity_id COLLATE "C", i.version DESC `, t.args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	experiments := []cp.ExperimentSummary{}
	for rows.Next() {
		var experiment cp.ExperimentSummary
		var version int64
		if err := rows.Scan(&experiment.ExperimentID, &experiment.Name, &experiment.CurrentVersion, &version); err != nil {
			return nil, err
		}
		count := len(experiments)
		if count == 0 || experiments[count-1].ExperimentID != experiment.ExperimentID {
			experiment.PublishedVersions = []int64{}
			experiments = append(experiments, experiment)
		}
		if version > 0 {
			entry := &experiments[len(experiments)-1]
			entry.PublishedVersions = append(entry.PublishedVersions, version)
		}
	}
	return experiments, rows.Err()
}

func (t *transaction) Operations() ([]cp.Operational, error) {
	rows, err := t.tx.QueryContext(t.ctx, "SELECT experiment_id,experiment_version,state,traffic_basis_points FROM xp.operational_state WHERE "+whereScope, t.args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ops := []cp.Operational{}
	for rows.Next() {
		var o cp.Operational
		if err = rows.Scan(&o.ExperimentID, &o.Version, &o.State, &o.Traffic); err != nil {
			return nil, err
		}
		ops = append(ops, o)
	}
	return ops, rows.Err()
}
func (t *transaction) PutOperation(o cp.Operational) error {
	_, err := t.tx.ExecContext(t.ctx, `INSERT INTO xp.operational_state VALUES ($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT (organization_id,project_id,environment_id,experiment_id) DO UPDATE
 SET experiment_version=EXCLUDED.experiment_version,state=EXCLUDED.state,traffic_basis_points=EXCLUDED.traffic_basis_points`, t.args(o.ExperimentID, o.Version, o.State, o.Traffic)...)
	return err
}
func (t *transaction) Snapshot(id string) ([]byte, error) {
	query := "SELECT body FROM xp.snapshots WHERE " + whereScope
	args := t.args()
	if id != "" {
		query += " AND snapshot_id=$4"
		args = append(args, id)
	}
	query += " ORDER BY revision DESC LIMIT 1"
	var b []byte
	err := t.tx.QueryRowContext(t.ctx, query, args...).Scan(&b)
	return b, missing(err)
}
func (t *transaction) SaveSnapshot(s xp.Snapshot, b []byte) error {
	_, err := t.tx.ExecContext(t.ctx, "INSERT INTO xp.snapshots VALUES ($1,$2,$3,$4,$5,$6)", t.args(s.SnapshotID, s.Revision, b)...)
	return err
}
func (t *transaction) AppendAudit(a cp.Audit) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = t.tx.ExecContext(t.ctx, "INSERT INTO xp.audit (organization_id,project_id,environment_id,audit_id,body) VALUES ($1,$2,$3,$4,$5)", t.args(a.AuditID, b)...)
	return err
}
func (t *transaction) Audits(experimentID string, version int64) ([]cp.Audit, error) {
	query := "SELECT body FROM xp.audit WHERE " + whereScope
	args := t.args()
	if experimentID != "" {
		query += ` AND body->>'entity_id'=$4 AND body->'version'=to_jsonb($5::bigint)
 AND body->>'action' IN ('iterations.publish','experiment.resume','experiment.pause','experiment.ramp')`
		args = append(args, experimentID, version)
	}
	rows, err := t.tx.QueryContext(t.ctx, query+" ORDER BY sequence", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cp.Audit{}
	for rows.Next() {
		var b []byte
		var a cp.Audit
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &a); err != nil {
			return nil, fmt.Errorf("invalid audit record")
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
