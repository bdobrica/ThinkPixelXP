ALTER TABLE xp.serving_latency
 ADD COLUMN outcome text CHECK (outcome IN ('completed', 'failed'));
