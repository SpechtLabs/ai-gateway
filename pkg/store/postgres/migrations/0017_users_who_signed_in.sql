-- A person is a user from their first sign-in to the web UI, and not only
-- from their first request. Someone who signed in and sent no request yet
-- has no first and no last request, so both columns may be empty, and
-- `signed_in_at` says when they last signed in.
--
-- Gateways without SCIM need this: there the identity provider never sends
-- anybody, and an admin could find a colleague only after that colleague's
-- first request.
--
-- The version before this one keeps working with empty values: it reads both
-- columns into optional fields, and its own writes always set them.
-- squawk-ignore ban-drop-not-null
ALTER TABLE users ALTER COLUMN first_seen DROP NOT NULL;
-- squawk-ignore ban-drop-not-null
ALTER TABLE users ALTER COLUMN last_seen DROP NOT NULL;
ALTER TABLE users ADD COLUMN signed_in_at timestamptz;
