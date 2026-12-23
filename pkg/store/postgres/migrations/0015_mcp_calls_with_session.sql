-- aigw:no-transaction
-- The list of sessions reads the calls of the last day that have a
-- session. Clients of the newest revision of the protocol have none, so
-- this index leaves most calls out.
--
-- A build that was interrupted leaves an index behind that Postgres never
-- uses, so what is left of an earlier try goes first.
-- The linter takes two statements in a file for a transaction. This file has
-- none, see its first line.
-- squawk-ignore ban-concurrent-index-creation-in-transaction
DROP INDEX CONCURRENTLY IF EXISTS mcp_calls_with_session;

-- squawk-ignore ban-concurrent-index-creation-in-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS mcp_calls_with_session ON mcp_calls (at) WHERE record->>'session' <> '';
