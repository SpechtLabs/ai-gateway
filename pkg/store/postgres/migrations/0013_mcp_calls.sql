-- One row for every call of a tool of an MCP server, whether it went
-- through or was refused: who, with which program, which tool, what the
-- gateway decided and why, the status and the duration. The arguments and
-- the result of a call are content and are not here. A worker deletes
-- every row after `mcp.keepCalls`.
CREATE TABLE mcp_calls (
    id       uuid PRIMARY KEY,
    at       timestamptz NOT NULL,
    user_id  text NOT NULL,
    server   text NOT NULL,
    tool     text NOT NULL,
    decision text NOT NULL,
    record   jsonb NOT NULL
);

-- The log is read newest first, of everyone or of one person.
CREATE INDEX mcp_calls_at ON mcp_calls (at DESC, id DESC);
CREATE INDEX mcp_calls_user ON mcp_calls (user_id, at DESC);
CREATE INDEX mcp_calls_server ON mcp_calls (server, tool, at DESC);
