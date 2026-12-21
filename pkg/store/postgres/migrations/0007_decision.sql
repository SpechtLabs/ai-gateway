-- Why a request went where it went: how its name became a model, what let
-- the person use it, the providers in order with the reason each was called
-- or left out, every call, and what the gateway changed on the way. It is
-- one bounded document a request, read only when someone opens that request,
-- and it holds no content of the request. The column is empty for requests
-- from before it existed, and adding it rewrites nothing.
ALTER TABLE usage_events
    ADD COLUMN decision jsonb;
