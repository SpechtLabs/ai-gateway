-- What requests carried, for a gateway whose operator turned
-- `store.content` on: the request as the client sent it, the request as the
-- provider got it and the answer, as one document a request. Nothing is
-- written here while the setting is `none`, which is the default. Every row
-- says when it ends, and a worker deletes it then, also after the setting
-- was turned off again. The document is text and no jsonb, because a prompt
-- can hold characters that jsonb refuses.
CREATE TABLE request_content (
    request_id uuid PRIMARY KEY,
    user_id    text NOT NULL,
    started_at timestamptz NOT NULL,
    stored_at  timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    content    text NOT NULL
);

CREATE INDEX request_content_expires_at ON request_content (expires_at);
