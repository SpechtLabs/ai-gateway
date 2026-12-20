-- What a program calls a subagent, such as `review`, and the subagent that
-- started it, so that the timeline of a session can label the lane of each
-- subagent and put it below its parent. Both are empty for the main agent
-- and where the program says nothing. The columns have constant defaults,
-- so adding them rewrites nothing.
ALTER TABLE usage_events
    ADD COLUMN agent_name text NOT NULL DEFAULT '',
    ADD COLUMN agent_parent text NOT NULL DEFAULT '';
