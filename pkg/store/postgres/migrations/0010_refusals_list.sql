-- A person's refusals as a list, the newest first, and how many more there
-- were than the list shows. A replica records only a few refusals of each
-- person in a minute and counts the rest. `more` on a person's last record
-- of a minute is that count.
ALTER TABLE refused_requests ADD COLUMN more integer NOT NULL DEFAULT 0;

-- The index is built in the transaction, which stops writes to this table
-- for as long as it takes. Only the worker writes here, a few rows a minute
-- for each person, and what it can't store waits in Redis. The table is one
-- migration old, so it is small wherever this runs.
-- squawk-ignore require-concurrent-index-creation
CREATE INDEX refused_requests_user ON refused_requests (user_id, at DESC, request_id DESC);
