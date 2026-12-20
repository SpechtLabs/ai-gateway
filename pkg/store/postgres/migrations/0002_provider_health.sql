-- Whose failure a request was, and which providers it called. The three
-- columns have constant defaults, so adding them rewrites nothing.
ALTER TABLE usage_events
    ADD COLUMN side text NOT NULL DEFAULT '',
    ADD COLUMN tried jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN tried_upstreams text[] NOT NULL DEFAULT '{}';

-- The calls to every provider, minute by minute. The provider page reads a
-- week of it at once, which is some ten thousand rows per provider instead
-- of millions of events. Rows leave together with the events they count.
CREATE TABLE health_minutes (
    minute              timestamptz NOT NULL,
    -- Requests that ended at this provider, and those of them that failed,
    -- by side. The provider is empty for requests that never reached one.
    requests            bigint NOT NULL,
    failed_provider     bigint NOT NULL,
    failed_gateway      bigint NOT NULL,
    failed_rule         bigint NOT NULL,
    failed_request      bigint NOT NULL,
    -- Calls to this provider, and those of them that failed, by kind.
    attempts            bigint NOT NULL,
    failed_rate_limit   bigint NOT NULL,
    failed_server_error bigint NOT NULL,
    failed_timeout      bigint NOT NULL,
    failed_auth         bigint NOT NULL,
    failed_stream       bigint NOT NULL,
    -- Failed calls whose request was answered after all.
    rescued             bigint NOT NULL,
    upstream            text NOT NULL,
    -- How long the answered calls waited for their first byte, counted in
    -- slots with fixed bounds, which health.go lists. Slots can be added up
    -- over any number of minutes, and a percentile can't.
    first_byte          bigint[] NOT NULL,
    PRIMARY KEY (minute, upstream)
);

-- Requests that called more than one provider, hour by hour.
CREATE TABLE failovers_hourly (
    hour          timestamptz NOT NULL,
    requests      bigint NOT NULL,
    lost_ms       bigint NOT NULL,
    model         text NOT NULL,
    from_upstream text NOT NULL,
    to_upstream   text NOT NULL,
    kind          text NOT NULL,
    PRIMARY KEY (hour, model, from_upstream, to_upstream, kind)
);

-- Every time the circuit breaker took a model out at a provider. A worker
-- copies them from Redis, possibly twice, so the key is what happened.
CREATE TABLE breaks (
    opened_at  timestamptz NOT NULL,
    until      timestamptz NOT NULL,
    failures   bigint NOT NULL,
    status     integer NOT NULL,
    upstream   text NOT NULL,
    model_id   text NOT NULL,
    model      text NOT NULL,
    kind       text NOT NULL,
    message    text NOT NULL,
    request_id text NOT NULL,
    PRIMARY KEY (upstream, model_id, opened_at)
);
-- The breaks of a span of time, newest first.
CREATE INDEX breaks_by_time ON breaks (opened_at);
