-- Why the gateway refused a request before it started: a used-up budget, a
-- model nobody granted, a rule of the request policy. Such a request has no
-- usage event, because it cost nothing, so this short record is all that
-- answers "why" for the person and for administrators. It holds codes,
-- names and numbers, and nothing of the prompt. A replica records a few
-- refusals of each person in a minute, and a worker deletes every row
-- after `store.keepRefusals`.
CREATE TABLE refused_requests (
    request_id uuid PRIMARY KEY,
    at         timestamptz NOT NULL,
    user_id    text NOT NULL,
    record     jsonb NOT NULL
);

CREATE INDEX refused_requests_at ON refused_requests (at);
