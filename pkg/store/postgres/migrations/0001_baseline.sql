-- The tables of the first release.
--
-- Three rules hold for every table here and for every table that follows:
--
--   IDs the gateway makes are UUIDs of version 7. They start with the time, so
--   new rows land next to each other in an index.
--
--   A table that grows with time has that time in its primary key. Such a
--   table can be split into partitions by date later without being rewritten.
--
--   The tables that grow fastest are partitioned from the start. Old rows
--   leave by dropping a partition, never by deleting row by row.
--
-- The worker creates the partitions; see partitions.go.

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

-- One row per request, in one partition per day. The columns of a fixed
-- width come first, which saves the padding between them.
--
-- `cursor` numbers the events in the order they became visible, for programs
-- that read the usage API page by page. `stream_ms` and `stream_seq` are the
-- place of the event in the Redis stream, and say which of two events of one
-- request is the later one.
CREATE TABLE usage_events (
    request_id            uuid NOT NULL,
    started_at            timestamptz NOT NULL,
    cursor                bigint NOT NULL,
    stream_ms             bigint NOT NULL,
    stream_seq            bigint NOT NULL,
    first_byte_ms         bigint NOT NULL,
    duration_ms           bigint NOT NULL,
    input_tokens          bigint NOT NULL,
    output_tokens         bigint NOT NULL,
    cache_read_tokens     bigint NOT NULL,
    cache_write_tokens    bigint NOT NULL,
    cache_write_1h_tokens bigint NOT NULL,
    web_searches          bigint NOT NULL,
    cost_micros           bigint NOT NULL,
    status                integer NOT NULL,
    attempts              integer NOT NULL,
    searches              integer NOT NULL,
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
    error                 text NOT NULL,
    kind                  text NOT NULL,
    findings              jsonb NOT NULL DEFAULT '[]',
    -- The ID comes first: it finds one request, and its time says which
    -- partition to look in.
    PRIMARY KEY (request_id, started_at)
) PARTITION BY RANGE (started_at);

-- The newest requests of everyone, and the pages of the usage API.
CREATE INDEX usage_events_by_cursor ON usage_events (cursor);
-- The newest requests of one person.
CREATE INDEX usage_events_by_user ON usage_events (user_id, cursor);
-- The requests of one conversation.
CREATE INDEX usage_events_by_session ON usage_events (session, user_id, started_at) WHERE session <> '';
-- The failed requests of a provider, which are few among many.
CREATE INDEX usage_events_failed ON usage_events (upstream, cursor) WHERE status >= 400;
-- Requests whose cost is still a guess, per person.
CREATE INDEX usage_events_estimated ON usage_events (user_id, started_at) WHERE kind = 'estimated';
-- A part of a day. Events arrive in the order of their time, so a few
-- kilobytes per partition are enough to skip the rest of it.
CREATE INDEX usage_events_by_time ON usage_events USING brin (started_at);

-- The last cursor that was given out. It outlives the events.
CREATE TABLE cursors (last bigint NOT NULL);
INSERT INTO cursors VALUES (0);

-- The events of the Redis stream that were stored, because a worker can
-- deliver one again after it crashed. One partition per day of the stream's
-- own time, which is in milliseconds.
CREATE TABLE ingested (
    stream_ms  bigint NOT NULL,
    stream_seq bigint NOT NULL,
    request_id uuid NOT NULL,
    PRIMARY KEY (stream_ms, stream_seq, request_id)
) PARTITION BY RANGE (stream_ms);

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
CREATE INDEX sessions_by_user ON sessions (user_id, started_at);
CREATE INDEX sessions_by_end ON sessions (ended_at);

-- Totals, which stay when the events are gone. The dashboards read these and
-- never the events. There are three, from fine to coarse, and a question is
-- answered from the coarsest that can answer it:
--
--   usage_hourly         per person, hour, client, model and provider
--   usage_daily          the same per day, in UTC
--   usage_hourly_models  per hour, client, model and provider, of everyone
--
-- `key` is a hash of the other dimensions, because a list of groups can be
-- too long for an index. `upstream_errors` are the failures the provider
-- caused, and `failovers` the requests that needed more than one provider.
CREATE TABLE usage_hourly (
    hour                  timestamptz NOT NULL,
    key                   uuid NOT NULL,
    requests              bigint NOT NULL,
    errors                bigint NOT NULL,
    upstream_errors       bigint NOT NULL,
    failovers             bigint NOT NULL,
    input_tokens          bigint NOT NULL,
    output_tokens         bigint NOT NULL,
    cache_read_tokens     bigint NOT NULL,
    cache_write_tokens    bigint NOT NULL,
    cache_write_1h_tokens bigint NOT NULL,
    cost_micros           bigint NOT NULL,
    duration_ms           bigint NOT NULL,
    first_byte_ms         bigint NOT NULL,
    user_id               text NOT NULL,
    groups                text[] NOT NULL,
    client                text NOT NULL,
    model                 text NOT NULL,
    upstream              text NOT NULL,
    PRIMARY KEY (hour, key)
) PARTITION BY RANGE (hour);
CREATE INDEX usage_hourly_by_user ON usage_hourly (user_id, hour);

CREATE TABLE usage_daily (
    day                   timestamptz NOT NULL,
    key                   uuid NOT NULL,
    requests              bigint NOT NULL,
    errors                bigint NOT NULL,
    upstream_errors       bigint NOT NULL,
    failovers             bigint NOT NULL,
    input_tokens          bigint NOT NULL,
    output_tokens         bigint NOT NULL,
    cache_read_tokens     bigint NOT NULL,
    cache_write_tokens    bigint NOT NULL,
    cache_write_1h_tokens bigint NOT NULL,
    cost_micros           bigint NOT NULL,
    duration_ms           bigint NOT NULL,
    first_byte_ms         bigint NOT NULL,
    user_id               text NOT NULL,
    groups                text[] NOT NULL,
    client                text NOT NULL,
    model                 text NOT NULL,
    upstream              text NOT NULL,
    PRIMARY KEY (day, key)
) PARTITION BY RANGE (day);
CREATE INDEX usage_daily_by_user ON usage_daily (user_id, day);

CREATE TABLE usage_hourly_models (
    hour                  timestamptz NOT NULL,
    requests              bigint NOT NULL,
    errors                bigint NOT NULL,
    upstream_errors       bigint NOT NULL,
    failovers             bigint NOT NULL,
    input_tokens          bigint NOT NULL,
    output_tokens         bigint NOT NULL,
    cache_read_tokens     bigint NOT NULL,
    cache_write_tokens    bigint NOT NULL,
    cache_write_1h_tokens bigint NOT NULL,
    cost_micros           bigint NOT NULL,
    duration_ms           bigint NOT NULL,
    first_byte_ms         bigint NOT NULL,
    client                text NOT NULL,
    model                 text NOT NULL,
    upstream              text NOT NULL,
    PRIMARY KEY (hour, client, model, upstream)
);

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
    id            uuid PRIMARY KEY,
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
    at      timestamptz NOT NULL,
    id      uuid NOT NULL,
    actor   text NOT NULL,
    action  text NOT NULL,
    target  text NOT NULL,
    details jsonb NOT NULL DEFAULT '{}',
    PRIMARY KEY (at, id)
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
    started_at timestamptz NOT NULL,
    id         uuid NOT NULL,
    report     jsonb NOT NULL,
    PRIMARY KEY (started_at, id)
);
CREATE UNIQUE INDEX shadow_reports_by_id ON shadow_reports (id);
