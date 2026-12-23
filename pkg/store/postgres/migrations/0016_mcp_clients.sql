-- What the gateway keeps as the authorization server of its own MCP
-- endpoints, for clients that sign in with OAuth.
--
-- A grant is one person's yes to one client for one MCP server. `person`
-- is what their sign-in said about them: the ID, the name, the issuer and
-- the groups of the token. No token is stored, only the digests of the
-- refresh tokens and of the access tokens issued with them, so that
-- ending a grant can take its access tokens from Redis.
CREATE TABLE mcp_client_grants (
    id          uuid PRIMARY KEY,
    created_at  timestamptz NOT NULL,
    used_at     timestamptz NOT NULL,
    expires_at  timestamptz NOT NULL,
    user_id     text NOT NULL,
    client_id   text NOT NULL,
    client_name text NOT NULL,
    server      text NOT NULL,
    person      jsonb NOT NULL
);

CREATE INDEX mcp_client_grants_user ON mcp_client_grants (user_id);
CREATE INDEX mcp_client_grants_expiry ON mcp_client_grants (expires_at);

-- `superseded_at` is when a refresh token was used. It works for a minute
-- more, because several clients renew from two processes at once. After
-- that, seeing it again ends the grant.
CREATE TABLE mcp_client_tokens (
    grant_id      uuid NOT NULL REFERENCES mcp_client_grants (id) ON DELETE CASCADE,
    created_at    timestamptz NOT NULL,
    superseded_at timestamptz,
    refresh       text PRIMARY KEY,
    access        text NOT NULL
);

CREATE INDEX mcp_client_tokens_grant ON mcp_client_tokens (grant_id);
CREATE INDEX mcp_client_tokens_access ON mcp_client_tokens (access);

-- Clients that registered themselves, where `mcp.clients.registration`
-- allows it. A worker deletes the ones nobody used for a month.
CREATE TABLE mcp_clients (
    created_at timestamptz NOT NULL,
    used_at    timestamptz NOT NULL,
    id         text PRIMARY KEY,
    name       text NOT NULL,
    redirects  jsonb NOT NULL
);
