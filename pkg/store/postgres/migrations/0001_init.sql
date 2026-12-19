-- People the gateway has seen, by `issuer:user`.
CREATE TABLE users (
    id         text PRIMARY KEY,
    name       text NOT NULL DEFAULT '',
    groups     text[] NOT NULL DEFAULT '{}',
    first_seen timestamptz NOT NULL,
    last_seen  timestamptz NOT NULL
);
CREATE INDEX users_by_name ON users (lower(name) COLLATE "C", id COLLATE "C");

-- A block doesn't need a known user, so there is no foreign key.
CREATE TABLE blocks (
    user_id    text PRIMARY KEY,
    reason     text NOT NULL,
    blocked_by text NOT NULL,
    blocked_at timestamptz NOT NULL
);

-- One row per request. `stream_ms` and `stream_seq` are the place of the
-- event in the Redis stream, and say which of two events is the later one.
-- `cursor` is empty until a worker numbers the event.
CREATE TABLE usage_events (
    started_at            timestamptz NOT NULL,
    request_id            text NOT NULL,
    cursor                bigint,
    stream_ms             bigint NOT NULL,
    stream_seq            bigint NOT NULL,
    user_id               text NOT NULL,
    user_name             text NOT NULL,
    groups                text[] NOT NULL,
    client                text NOT NULL,
    client_version        text NOT NULL,
    session               text NOT NULL,
    agent                 text NOT NULL,
    endpoint              text NOT NULL,
    requested_model       text NOT NULL,
    model                 text NOT NULL,
    upstream              text NOT NULL,
    model_id              text NOT NULL,
    upstream_request_id   text NOT NULL,
    retention             text NOT NULL,
    proof                 text NOT NULL,
    status                integer NOT NULL,
    error                 text NOT NULL,
    attempts              integer NOT NULL,
    searches              integer NOT NULL,
    first_byte_ms         bigint NOT NULL,
    duration_ms           bigint NOT NULL,
    input_tokens          bigint NOT NULL,
    output_tokens         bigint NOT NULL,
    cache_read_tokens     bigint NOT NULL,
    cache_write_tokens    bigint NOT NULL,
    cache_write_1h_tokens bigint NOT NULL,
    web_searches          bigint NOT NULL,
    cost_micros           bigint NOT NULL,
    kind                  text NOT NULL,
    findings              jsonb NOT NULL DEFAULT '[]',
    PRIMARY KEY (started_at, request_id)
) PARTITION BY RANGE (started_at);
CREATE INDEX usage_events_by_cursor ON usage_events (cursor);
CREATE INDEX usage_events_by_user ON usage_events (user_id, started_at);
CREATE INDEX usage_events_by_session ON usage_events (session, user_id) WHERE session <> '';
CREATE INDEX usage_events_estimated ON usage_events (user_id, started_at) WHERE kind = 'estimated';
CREATE INDEX usage_events_without_cursor ON usage_events (started_at) WHERE cursor IS NULL;

-- The last cursor that was given out. It outlives the events.
CREATE TABLE cursors (last bigint NOT NULL);
INSERT INTO cursors VALUES (0);

-- The events of the Redis stream that were stored, because a worker can
-- deliver one again after it crashed.
CREATE TABLE ingested (
    stream_id  text NOT NULL,
    request_id text NOT NULL,
    at         timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (stream_id, request_id)
);
CREATE INDEX ingested_by_time ON ingested (at);

CREATE TABLE sessions (
    user_id               text NOT NULL,
    id                    text NOT NULL,
    user_name             text NOT NULL,
    client                text NOT NULL,
    models                text[] NOT NULL,
    started_at            timestamptz NOT NULL,
    ended_at              timestamptz NOT NULL,
    requests              bigint NOT NULL,
    errors                bigint NOT NULL,
    input_tokens          bigint NOT NULL,
    output_tokens         bigint NOT NULL,
    cache_read_tokens     bigint NOT NULL,
    cache_write_tokens    bigint NOT NULL,
    cache_write_1h_tokens bigint NOT NULL,
    cost_micros           bigint NOT NULL,
    PRIMARY KEY (user_id, id)
);
CREATE INDEX sessions_by_id ON sessions (id);
CREATE INDEX sessions_by_start ON sessions (started_at, user_id, id);
CREATE INDEX sessions_by_end ON sessions (ended_at);

-- Totals by hour. They stay when the events are gone. `key` is a hash of the
-- other dimensions, because a list of groups can be too long for an index.
CREATE TABLE usage_hourly (
    hour                  timestamptz NOT NULL,
    key                   bytea NOT NULL,
    user_id               text NOT NULL,
    groups                text[] NOT NULL,
    client                text NOT NULL,
    model                 text NOT NULL,
    upstream              text NOT NULL,
    requests              bigint NOT NULL,
    errors                bigint NOT NULL,
    input_tokens          bigint NOT NULL,
    output_tokens         bigint NOT NULL,
    cache_read_tokens     bigint NOT NULL,
    cache_write_tokens    bigint NOT NULL,
    cache_write_1h_tokens bigint NOT NULL,
    cost_micros           bigint NOT NULL,
    PRIMARY KEY (hour, key)
);
CREATE INDEX usage_hourly_by_user ON usage_hourly (user_id, hour);

-- What every user spent in every window of every budget.
CREATE TABLE budget_charges (
    user_id      text NOT NULL,
    budget       text NOT NULL,
    window_start timestamptz NOT NULL,
    window_end   timestamptz NOT NULL,
    spent_micros bigint NOT NULL,
    PRIMARY KEY (user_id, budget, window_start, window_end)
);
CREATE INDEX budget_charges_by_end ON budget_charges (window_end);

CREATE TABLE grants (
    id            text PRIMARY KEY,
    user_id       text NOT NULL,
    budget        text NOT NULL,
    amount_micros bigint NOT NULL CHECK (amount_micros > 0),
    window_start  timestamptz NOT NULL,
    window_end    timestamptz NOT NULL,
    reason        text NOT NULL,
    created_by    text NOT NULL,
    created_at    timestamptz NOT NULL,
    revoked_at    timestamptz
);
CREATE INDEX grants_by_end ON grants (window_end);

CREATE TABLE audit_log (
    id      bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at      timestamptz NOT NULL,
    actor   text NOT NULL,
    action  text NOT NULL,
    target  text NOT NULL,
    details jsonb NOT NULL DEFAULT '{}'
);

-- Every price with the time it was valid. The current one has no end.
CREATE TABLE prices (
    upstream   text NOT NULL,
    model      text NOT NULL,
    valid_from timestamptz NOT NULL,
    valid_to   timestamptz,
    price      jsonb NOT NULL,
    PRIMARY KEY (upstream, model, valid_from)
);
CREATE UNIQUE INDEX prices_current ON prices (upstream, model) WHERE valid_to IS NULL;

CREATE TABLE documents (
    name      text PRIMARY KEY,
    version   text NOT NULL,
    content   bytea NOT NULL,
    stored_at timestamptz NOT NULL
);

CREATE TABLE shadow_reports (
    id         text PRIMARY KEY,
    started_at timestamptz NOT NULL,
    report     jsonb NOT NULL
);
CREATE INDEX shadow_reports_by_start ON shadow_reports (started_at DESC);
