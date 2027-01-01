ALTER TABLE xp.serving_latency
 ADD COLUMN cost_usd_micros bigint CHECK (cost_usd_micros BETWEEN 0 AND 9007199254740991);
