CREATE TABLE xp.serving_latency (
 organization_id text NOT NULL,
 project_id text NOT NULL,
 environment_id text NOT NULL,
 execution_id text NOT NULL,
 experiment_id text NOT NULL,
 experiment_version integer NOT NULL,
 variant_id text NOT NULL,
 duration_ms bigint NOT NULL CHECK (duration_ms BETWEEN 0 AND 9007199254740991),
 body jsonb NOT NULL,
 PRIMARY KEY (organization_id, project_id, environment_id, execution_id),
 FOREIGN KEY (organization_id, project_id, environment_id, experiment_id, experiment_version)
 REFERENCES xp.experiment_iterations (organization_id, project_id, environment_id, entity_id, version)
);
CREATE INDEX serving_latency_iteration ON xp.serving_latency
 (organization_id, project_id, environment_id, experiment_id, experiment_version, variant_id)
 INCLUDE (duration_ms);
CREATE TRIGGER immutable_record BEFORE UPDATE OR DELETE ON xp.serving_latency
 FOR EACH ROW EXECUTE FUNCTION xp.reject_mutation();
