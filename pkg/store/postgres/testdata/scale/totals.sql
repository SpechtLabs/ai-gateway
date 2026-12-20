-- The totals of one day of events, as the worker would have kept them. $1 is
-- the start of the day.
INSERT INTO usage_hourly (hour, key, user_id, groups, client, model, upstream, requests, errors, upstream_errors, failovers, input_tokens,
    output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, cost_micros, duration_ms, first_byte_ms)
SELECT date_trunc('hour', started_at, 'UTC'), md5(user_id || client || model || upstream)::uuid, user_id, groups, client, model, upstream,
       count(*), count(*) FILTER (WHERE status >= 400), count(*) FILTER (WHERE status >= 400 AND starts_with(error, 'upstream_')),
       count(*) FILTER (WHERE attempts > 1), sum(input_tokens), sum(output_tokens), sum(cache_read_tokens), sum(cache_write_tokens),
       sum(cache_write_1h_tokens), sum(cost_micros), sum(duration_ms), sum(first_byte_ms)
FROM usage_events WHERE started_at >= $1::timestamptz AND started_at < $1::timestamptz + interval '1 day'
GROUP BY 1, 3, 4, 5, 6, 7;

INSERT INTO usage_daily (day, key, user_id, groups, client, model, upstream, requests, errors, upstream_errors, failovers, input_tokens,
    output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, cost_micros, duration_ms, first_byte_ms)
SELECT $1::timestamptz, key, user_id, groups, client, model, upstream, sum(requests), sum(errors), sum(upstream_errors), sum(failovers),
       sum(input_tokens), sum(output_tokens), sum(cache_read_tokens), sum(cache_write_tokens), sum(cache_write_1h_tokens),
       sum(cost_micros), sum(duration_ms), sum(first_byte_ms)
FROM usage_hourly WHERE hour >= $1::timestamptz AND hour < $1::timestamptz + interval '1 day'
GROUP BY key, user_id, groups, client, model, upstream;

INSERT INTO usage_hourly_models (hour, client, model, upstream, requests, errors, upstream_errors, failovers, input_tokens, output_tokens,
    cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, cost_micros, duration_ms, first_byte_ms)
SELECT hour, client, model, upstream, sum(requests), sum(errors), sum(upstream_errors), sum(failovers), sum(input_tokens), sum(output_tokens),
       sum(cache_read_tokens), sum(cache_write_tokens), sum(cache_write_1h_tokens), sum(cost_micros), sum(duration_ms), sum(first_byte_ms)
FROM usage_hourly WHERE hour >= $1::timestamptz AND hour < $1::timestamptz + interval '1 day'
GROUP BY hour, client, model, upstream;

INSERT INTO sessions (user_id, id, user_name, client, models, started_at, ended_at, requests, errors, input_tokens, output_tokens,
    cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, cost_micros)
SELECT user_id, session, max(user_name), max(client), array_agg(DISTINCT model), min(started_at), max(started_at), count(*),
       count(*) FILTER (WHERE status >= 400), sum(input_tokens), sum(output_tokens), sum(cache_read_tokens), sum(cache_write_tokens),
       sum(cache_write_1h_tokens), sum(cost_micros)
FROM usage_events WHERE started_at >= $1::timestamptz AND started_at < $1::timestamptz + interval '1 day'
GROUP BY user_id, session;
