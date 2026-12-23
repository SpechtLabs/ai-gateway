-- What administrators switched off about MCP: all of it (`off`), one
-- server (`server`), one session of a client (`session`), or what one
-- person had open (`cut`). A replica reads these from a document in Redis,
-- which a worker writes again from this table every minute.
--
-- `until` is when a stop ends by itself: a session ID is no longer
-- accepted after a day, and a cut only has to outlast the two seconds a
-- replica needs to see it. A worker deletes what has ended.
CREATE TABLE mcp_stops (
    at      timestamptz NOT NULL,
    until   timestamptz,
    kind    text NOT NULL,
    subject text NOT NULL DEFAULT '',
    scope   text NOT NULL DEFAULT '',
    by_user text NOT NULL DEFAULT '',
    reason  text NOT NULL DEFAULT '',
    PRIMARY KEY (kind, subject, scope)
);
