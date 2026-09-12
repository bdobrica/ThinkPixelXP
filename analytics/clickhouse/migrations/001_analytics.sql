CREATE TABLE IF NOT EXISTS generations_v1 (
 organization_id String, project_id String, environment_id String,
 revision UInt64, generation String, source_digest String
) ENGINE = ReplacingMergeTree ORDER BY (organization_id, project_id, environment_id, revision, generation) SETTINGS fsync_after_insert=1, fsync_part_directory=1, min_rows_to_fsync_after_merge=1;

CREATE TABLE IF NOT EXISTS raw_events_v1 (
 organization_id String, project_id String, environment_id String, generation String, row_id String,
 event_id String, event_kind LowCardinality(String), occurred_at String, received_at String, envelope String
) ENGINE = ReplacingMergeTree ORDER BY (organization_id, project_id, environment_id, generation, row_id) SETTINGS fsync_after_insert=1, fsync_part_directory=1, min_rows_to_fsync_after_merge=1;

CREATE TABLE IF NOT EXISTS facts_v1 (
 organization_id String, project_id String, environment_id String, generation String, row_id String,
 event_id String, event_kind LowCardinality(String), assignment_id String,
 experiment_id String, experiment_version Int64, variant_id String,
 execution_purpose LowCardinality(String), state LowCardinality(String), reason LowCardinality(String), fact String
) ENGINE = ReplacingMergeTree ORDER BY (organization_id, project_id, environment_id, generation, row_id) SETTINGS fsync_after_insert=1, fsync_part_directory=1, min_rows_to_fsync_after_merge=1;

CREATE TABLE IF NOT EXISTS units_v1 (
 organization_id String, project_id String, environment_id String, generation String, row_id String,
 assignment_id String, experiment_id String, experiment_version Int64, variant_id String,
 subject_unit LowCardinality(String), subject_id String, assigned_at String, weight UInt8, unit String
) ENGINE = ReplacingMergeTree ORDER BY (organization_id, project_id, environment_id, generation, row_id) SETTINGS fsync_after_insert=1, fsync_part_directory=1, min_rows_to_fsync_after_merge=1;

CREATE TABLE IF NOT EXISTS operations_v1 (
 organization_id String, project_id String, environment_id String, generation String, row_id String,
 experiment_id String, experiment_version Int64, variant_id String,
 execution_purpose LowCardinality(String), metric String, value UInt64
) ENGINE = ReplacingMergeTree ORDER BY (organization_id, project_id, environment_id, generation, row_id) SETTINGS fsync_after_insert=1, fsync_part_directory=1, min_rows_to_fsync_after_merge=1;

CREATE TABLE IF NOT EXISTS health_v1 AS operations_v1;

CREATE TABLE IF NOT EXISTS traces_v1 (
 organization_id String, project_id String, environment_id String, generation String, row_id String,
 event_id String, trace_id String, span_id String, assignment_id String,
 execution_purpose LowCardinality(String), workflow_instance_id String, state LowCardinality(String), occurred_at String
) ENGINE = ReplacingMergeTree ORDER BY (organization_id, project_id, environment_id, generation, row_id) SETTINGS fsync_after_insert=1, fsync_part_directory=1, min_rows_to_fsync_after_merge=1;
