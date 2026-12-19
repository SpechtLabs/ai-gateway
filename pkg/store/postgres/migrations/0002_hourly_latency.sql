-- Time spent per hour, so that the average latency of a model or an upstream
-- stays known when the events are gone. Hours from before this are zero.
ALTER TABLE usage_hourly
    ADD COLUMN duration_ms   bigint NOT NULL DEFAULT 0,
    ADD COLUMN first_byte_ms bigint NOT NULL DEFAULT 0;
