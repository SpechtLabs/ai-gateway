-- The tools of MCP servers: what each server offers, and what an
-- administrator approved. People only ever get the approved definition,
-- so a server that changes a description later reaches nobody until
-- somebody has read the change.
--
-- `seen` is the definition the server listed when the gateway last
-- looked, and NULL for a tool it no longer lists. `approved` is the one
-- people get, and NULL for a tool nobody approved or whose approval was
-- taken back. Both are text and not jsonb: the hash is over the exact
-- bytes, and a client gets those bytes.
--
-- One row per tool, so the table doesn't grow with time.
CREATE TABLE mcp_tools (
    seen_at timestamptz,
    approved_at timestamptz,
    cleaned integer NOT NULL DEFAULT 0,
    server text NOT NULL,
    name text NOT NULL,
    seen text,
    seen_hash text NOT NULL DEFAULT '',
    approved text,
    approved_hash text NOT NULL DEFAULT '',
    approved_by text NOT NULL DEFAULT '',
    PRIMARY KEY (server, name)
);

-- When the gateway last asked a server for its tools, as whom, and what
-- went wrong. A server people sign in to is asked with the sign-in of the
-- administrator named here.
CREATE TABLE mcp_tool_checks (
    checked_at timestamptz NOT NULL,
    server text PRIMARY KEY,
    checked_by text NOT NULL DEFAULT '',
    problem text NOT NULL DEFAULT '',
    skipped jsonb NOT NULL DEFAULT '[]'
);
