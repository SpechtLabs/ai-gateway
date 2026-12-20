-- One day of usage events, as a large company makes them. $1 is the start of
-- the day, $2 the number of requests and $3 the cursor before the first.
--
-- The data has the shape that makes the questions hard: a few people send
-- most requests, a conversation stays with one client and mostly one model,
-- a model has one provider and sometimes another, and two requests in a
-- hundred fail.
INSERT INTO usage_events (
    request_id, started_at, cursor, stream_ms, stream_seq, first_byte_ms, duration_ms, input_tokens, output_tokens,
    cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, web_searches, cost_micros, status, attempts, searches,
    user_id, user_name, groups, client, client_version, session, agent, endpoint, requested_model, model, upstream,
    model_id, upstream_request_id, retention, proof, error, kind
)
SELECT (lpad(to_hex((extract(epoch FROM started_at) * 1000)::bigint), 12, '0') || '7' || substr(hash, 1, 3) || '8' || substr(hash, 4, 15))::uuid,
       started_at, $3 + row_number() OVER (ORDER BY started_at), (extract(epoch FROM started_at) * 1000)::bigint, 0,
       200 + c % 900, 1500 + c % 40000, 1000 + c % 90000, 50 + c % 4000, c % 150000, c % 3000, 0, 0, 100 + c % 250000,
       CASE WHEN e < 0.014 THEN (ARRAY[529, 502, 503, 504])[1 + c % 4] WHEN e < 0.02 THEN (ARRAY[429, 400, 403])[1 + c % 3] ELSE 200 END,
       1 + (c % 40 = 0)::integer, 0,
       'https://idp.example.com:user' || u, 'Person ' || u, ARRAY['everyone', 'team-' || (u % 40), 'role-' || (u % 7)],
       (ARRAY['claude-code', 'claude-code', 'claude-code', 'codex', 'opencode'])[1 + conversation % 5], '2.' || (conversation % 9),
       'sess-' || u || '-' || to_char($1::timestamptz AT TIME ZONE 'UTC', 'YYYYMMDD') || '-' || s,
       CASE WHEN c % 6 = 0 THEN 'subagent' ELSE '' END,
       (ARRAY['/v1/messages', '/v1/messages', '/v1/responses', '/v1/chat/completions'])[1 + conversation % 4],
       model, model, upstream, model || '-id', 'up_' || substr(hash, 1, 12), 'zdr', '',
       CASE WHEN e < 0.014 THEN 'upstream_' || (ARRAY[529, 502, 503, 504])[1 + c % 4] WHEN e < 0.02 THEN (ARRAY['budget_exceeded', 'invalid_request', 'model_not_allowed'])[1 + c % 3] ELSE '' END,
       'final'
FROM (
    SELECT $1::timestamptz + random() * interval '1 day' AS started_at, md5(random()::text) AS hash,
           floor(5000 * power(random(), 2.5))::integer AS u, floor(random() * 5)::integer AS s,
           floor(random() * 1000000)::integer AS c, random() AS e, random() AS other
    FROM generate_series(1, $2)
) AS seed,
LATERAL (SELECT abs(hashint4(u * 31 + s + extract(doy FROM $1::timestamptz)::integer * 7919)) AS conversation) AS hashed,
-- Four requests in five go to the model of the conversation, the others to a
-- small one, as subagents do.
LATERAL (SELECT CASE WHEN other < 0.8 THEN (ARRAY['claude-opus-5-5', 'claude-opus-5-5', 'claude-sonnet-5-5', 'claude-sonnet-5-5', 'claude-fable-5-2', 'gpt-6.1-sol',
                                                 'gpt-6.1-sol', 'gpt-6-codex', 'grok-5', 'gemini-4-pro', 'claude-opus-5', 'o5-mini'])[1 + conversation % 12]
                     ELSE 'claude-haiku-5-5' END AS model) AS named,
LATERAL (SELECT CASE WHEN c % 40 = 0 THEN 'azure'
                     WHEN model LIKE 'claude%' THEN (ARRAY['bedrock', 'bedrock', 'anthropic'])[1 + c % 3]
                     WHEN model LIKE 'gpt%' OR model LIKE 'o5%' THEN 'azure'
                     WHEN model LIKE 'grok%' THEN 'oracle' ELSE 'vertex' END AS upstream) AS routed
WHERE started_at < now()
