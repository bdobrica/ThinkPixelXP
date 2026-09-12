-- Initial control-plane schema. Apply transactionally with the migration command.
CREATE SCHEMA IF NOT EXISTS xp;
CREATE TABLE xp.organizations (
 organization_id text PRIMARY KEY CHECK (organization_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$')
);
CREATE TABLE xp.projects (
 organization_id text NOT NULL REFERENCES xp.organizations,
 project_id text NOT NULL CHECK (project_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$'),
 PRIMARY KEY (organization_id, project_id)
);
CREATE TABLE xp.environments (
 organization_id text NOT NULL, project_id text NOT NULL, environment_id text NOT NULL,
 PRIMARY KEY (organization_id, project_id, environment_id),
 FOREIGN KEY (organization_id, project_id) REFERENCES xp.projects,
 CHECK (environment_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$')
);
CREATE FUNCTION xp.reject_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'immutable control-plane record'; END;
$$;
CREATE TABLE xp.experiments (
 organization_id text NOT NULL, project_id text NOT NULL, environment_id text NOT NULL,
 entity_id text NOT NULL CHECK (entity_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$'),
 version integer NOT NULL CHECK (version = 0),
 body jsonb NOT NULL,
 PRIMARY KEY (organization_id, project_id, environment_id, entity_id, version),
 UNIQUE (organization_id, project_id, environment_id, entity_id),
 FOREIGN KEY (organization_id, project_id, environment_id) REFERENCES xp.environments,

 CHECK ((body->>'schema_version' = '1.0.0'
   AND body->>'experiment_id' = entity_id

   AND body->'scope'->>'organization_id' = organization_id
   AND body->'scope'->>'project_id' = project_id
   AND body->'scope'->>'environment_id' = environment_id) IS TRUE)
);
CREATE TRIGGER immutable_record BEFORE UPDATE OR DELETE ON xp.experiments
 FOR EACH ROW EXECUTE FUNCTION xp.reject_mutation();
CREATE TABLE xp.pipeline_manifests (
 organization_id text NOT NULL, project_id text NOT NULL, environment_id text NOT NULL,
 entity_id text NOT NULL CHECK (entity_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$'),
 version integer NOT NULL CHECK (version > 0),
 body jsonb NOT NULL,
 PRIMARY KEY (organization_id, project_id, environment_id, entity_id, version),

 FOREIGN KEY (organization_id, project_id, environment_id) REFERENCES xp.environments,

 CHECK ((body->>'schema_version' = '1.0.0'
   AND body->>'pipeline_id' = entity_id
   AND (body->>'pipeline_version')::integer = version
   AND body->'scope'->>'organization_id' = organization_id
   AND body->'scope'->>'project_id' = project_id
   AND body->'scope'->>'environment_id' = environment_id) IS TRUE)
);
CREATE TRIGGER immutable_record BEFORE UPDATE OR DELETE ON xp.pipeline_manifests
 FOR EACH ROW EXECUTE FUNCTION xp.reject_mutation();
CREATE TABLE xp.metric_definitions (
 organization_id text NOT NULL, project_id text NOT NULL, environment_id text NOT NULL,
 entity_id text NOT NULL CHECK (entity_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$'),
 version integer NOT NULL CHECK (version > 0),
 body jsonb NOT NULL,
 PRIMARY KEY (organization_id, project_id, environment_id, entity_id, version),

 FOREIGN KEY (organization_id, project_id, environment_id) REFERENCES xp.environments,

 CHECK ((body->>'schema_version' = '1.0.0'
   AND body->>'metric_id' = entity_id
   AND (body->>'metric_version')::integer = version
   AND body->'scope'->>'organization_id' = organization_id
   AND body->'scope'->>'project_id' = project_id
   AND body->'scope'->>'environment_id' = environment_id) IS TRUE)
);
CREATE TRIGGER immutable_record BEFORE UPDATE OR DELETE ON xp.metric_definitions
 FOR EACH ROW EXECUTE FUNCTION xp.reject_mutation();
CREATE TABLE xp.evaluator_definitions (
 organization_id text NOT NULL, project_id text NOT NULL, environment_id text NOT NULL,
 entity_id text NOT NULL CHECK (entity_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$'),
 version integer NOT NULL CHECK (version > 0),
 body jsonb NOT NULL,
 PRIMARY KEY (organization_id, project_id, environment_id, entity_id, version),

 FOREIGN KEY (organization_id, project_id, environment_id) REFERENCES xp.environments,

 CHECK ((body->>'schema_version' = '1.0.0'
   AND body->>'evaluator_id' = entity_id
   AND (body->>'evaluator_version')::integer = version
   AND body->'scope'->>'organization_id' = organization_id
   AND body->'scope'->>'project_id' = project_id
   AND body->'scope'->>'environment_id' = environment_id) IS TRUE)
);
CREATE TRIGGER immutable_record BEFORE UPDATE OR DELETE ON xp.evaluator_definitions
 FOR EACH ROW EXECUTE FUNCTION xp.reject_mutation();
CREATE TABLE xp.dataset_metadata (
 organization_id text NOT NULL, project_id text NOT NULL, environment_id text NOT NULL,
 entity_id text NOT NULL CHECK (entity_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$'),
 version integer NOT NULL CHECK (version > 0),
 body jsonb NOT NULL,
 PRIMARY KEY (organization_id, project_id, environment_id, entity_id, version),

 FOREIGN KEY (organization_id, project_id, environment_id) REFERENCES xp.environments,

 CHECK ((body->>'schema_version' = '1.0.0'
   AND body->>'dataset_id' = entity_id
   AND (body->>'dataset_version')::integer = version
   AND body->'scope'->>'organization_id' = organization_id
   AND body->'scope'->>'project_id' = project_id
   AND body->'scope'->>'environment_id' = environment_id) IS TRUE)
);
CREATE TRIGGER immutable_record BEFORE UPDATE OR DELETE ON xp.dataset_metadata
 FOR EACH ROW EXECUTE FUNCTION xp.reject_mutation();
CREATE TABLE xp.experiment_iterations (
 organization_id text NOT NULL, project_id text NOT NULL, environment_id text NOT NULL,
 entity_id text NOT NULL CHECK (entity_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$'),
 version integer NOT NULL CHECK (version > 0),
 body jsonb NOT NULL,
 PRIMARY KEY (organization_id, project_id, environment_id, entity_id, version),

 FOREIGN KEY (organization_id, project_id, environment_id) REFERENCES xp.environments,
 FOREIGN KEY (organization_id, project_id, environment_id, entity_id) REFERENCES xp.experiments (organization_id, project_id, environment_id, entity_id),
 CHECK ((body->>'schema_version' = '1.0.0'
   AND body->>'experiment_id' = entity_id
   AND (body->>'experiment_version')::integer = version
   AND body->'scope'->>'organization_id' = organization_id
   AND body->'scope'->>'project_id' = project_id
   AND body->'scope'->>'environment_id' = environment_id) IS TRUE)
);
CREATE TRIGGER immutable_record BEFORE UPDATE OR DELETE ON xp.experiment_iterations
 FOR EACH ROW EXECUTE FUNCTION xp.reject_mutation();
CREATE TABLE xp.operational_state (
 organization_id text NOT NULL, project_id text NOT NULL, environment_id text NOT NULL,
 experiment_id text NOT NULL,
 experiment_version integer NOT NULL,
 state text NOT NULL CHECK (state IN ('paused','running')),
 traffic_basis_points integer NOT NULL CHECK (traffic_basis_points BETWEEN 0 AND 10000),
 PRIMARY KEY (organization_id, project_id, environment_id, experiment_id),
 FOREIGN KEY (organization_id, project_id, environment_id, experiment_id, experiment_version)
 REFERENCES xp.experiment_iterations (organization_id, project_id, environment_id, entity_id, version)
);
CREATE TABLE xp.snapshots (
 organization_id text NOT NULL, project_id text NOT NULL, environment_id text NOT NULL,
 snapshot_id text NOT NULL,
 revision integer NOT NULL CHECK (revision > 0),
 body bytea NOT NULL,
 PRIMARY KEY (organization_id, project_id, environment_id, snapshot_id),
 UNIQUE (organization_id, project_id, environment_id, revision),
 FOREIGN KEY (organization_id, project_id, environment_id) REFERENCES xp.environments
);
CREATE TRIGGER immutable_snapshot BEFORE UPDATE OR DELETE ON xp.snapshots
 FOR EACH ROW EXECUTE FUNCTION xp.reject_mutation();
CREATE TABLE xp.audit (
 sequence bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 organization_id text NOT NULL, project_id text NOT NULL, environment_id text NOT NULL,
 audit_id text NOT NULL UNIQUE,
 body jsonb NOT NULL,
 FOREIGN KEY (organization_id, project_id, environment_id) REFERENCES xp.environments
);
CREATE INDEX audit_scope_sequence ON xp.audit (organization_id, project_id, environment_id, sequence);
CREATE TRIGGER immutable_audit BEFORE UPDATE OR DELETE ON xp.audit
 FOR EACH ROW EXECUTE FUNCTION xp.reject_mutation();
