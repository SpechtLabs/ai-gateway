-- The tags a client put on its request, such as `ci` or the name of a team's
-- tool, so that the usage of one job or one tool can be found again. The
-- column has a constant default, so adding it rewrites nothing. It has no
-- index: a filter on tags comes with a span of time, as every filter does.
ALTER TABLE usage_events
    ADD COLUMN tags text[] NOT NULL DEFAULT '{}';
