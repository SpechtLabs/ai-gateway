-- The vault for MCP sign-ins: what MCP servers gave to people (their
-- OAuth tokens), and how the gateway is registered at each server's
-- authorization server. Redis has the copy the replicas read. This table
-- is the record, which a worker fills from Redis and puts back after Redis
-- lost its data.
--
-- The column `sealed` is encrypted by the replicas with the keys of
-- `mcp.vault` before it gets here. The database, its backups and the
-- worker that writes this table never see a token. A removed sign-in
-- stays as a row with `deleted`, without its secret, so that a restore
-- doesn't bring it back.
--
-- The table has one row per person and server, so it doesn't grow with
-- time and needs no partitions.
CREATE TABLE mcp_vault (
    version bigint NOT NULL,
    connected_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    expires_at timestamptz,
    deleted boolean NOT NULL DEFAULT false,
    kind text NOT NULL,
    user_id text NOT NULL,
    server text NOT NULL,
    issuer text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT '',
    scopes text[] NOT NULL DEFAULT '{}',
    sealed text NOT NULL DEFAULT '',
    PRIMARY KEY (kind, user_id, server)
);

-- Who is connected to a server, for the administrators' list.
CREATE INDEX mcp_vault_by_server ON mcp_vault (server, user_id) WHERE NOT deleted;
