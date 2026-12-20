-- Requests the gateway refused before they started, and the moment a break
-- really ended.

-- A refused request leaves no usage event, because anybody can send one.
-- Each replica counts its own, per minute and error code, and a worker
-- copies the counts here. A row holds what one replica counted so far, so
-- storing the same count twice changes nothing. Rows leave together with
-- the events of their time.
CREATE TABLE refusal_minutes (
    minute  timestamptz NOT NULL,
    count   bigint NOT NULL,
    -- Whose the refusal is: rule, request or gateway.
    side    text NOT NULL,
    -- The error code the client got.
    code    text NOT NULL,
    -- The replica that counted, and when it started.
    source  text NOT NULL,
    PRIMARY KEY (minute, side, code, source)
);

-- When a request was answered there again. Empty while that hasn't
-- happened, also after `until`, which only says how long nothing is sent.
ALTER TABLE breaks ADD COLUMN closed_at timestamptz;

-- Breaks from before this column ended when their time was up, as far as
-- anybody knows. The table has a few rows per day.
UPDATE breaks SET closed_at = until WHERE until < now();
