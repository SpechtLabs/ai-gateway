-- Users and groups that an identity provider sends by SCIM, so that a group
-- there gives access to models here without a role in the token.
--
-- A provisioned user is not a row of `users`: that table has one row per
-- person who sent a request, under the ID of their token, and SCIM often
-- doesn't know that ID. `user_id` links the two once both are known. A
-- deleted user stays as a row with `deleted_at`, which keeps a token that is
-- still valid from bringing the person back. A placeholder is a member of a
-- group that the identity provider named before it sent the user.

CREATE TABLE directory_users (
    id           uuid PRIMARY KEY,
    created_at   timestamptz NOT NULL,
    changed_at   timestamptz NOT NULL,
    deleted_at   timestamptz,
    active       boolean NOT NULL DEFAULT true,
    placeholder  boolean NOT NULL DEFAULT false,
    external_id  text NOT NULL DEFAULT '',
    user_name    text NOT NULL,
    email        text NOT NULL DEFAULT '',
    display_name text NOT NULL DEFAULT '',
    user_id      text NOT NULL DEFAULT '',
    resource     jsonb NOT NULL DEFAULT '{}'
);
CREATE UNIQUE INDEX directory_users_by_name ON directory_users (lower(user_name));
CREATE UNIQUE INDEX directory_users_by_external ON directory_users (external_id) WHERE external_id <> '';
CREATE INDEX directory_users_by_email ON directory_users (lower(email)) WHERE email <> '';
CREATE INDEX directory_users_by_user ON directory_users (user_id) WHERE user_id <> '';

CREATE TABLE directory_groups (
    id           uuid PRIMARY KEY,
    created_at   timestamptz NOT NULL,
    changed_at   timestamptz NOT NULL,
    external_id  text NOT NULL DEFAULT '',
    display_name text NOT NULL,
    resource     jsonb NOT NULL DEFAULT '{}'
);
CREATE UNIQUE INDEX directory_groups_by_name ON directory_groups (lower(display_name));
CREATE UNIQUE INDEX directory_groups_by_external ON directory_groups (external_id) WHERE external_id <> '';

CREATE TABLE directory_members (
    group_id uuid NOT NULL REFERENCES directory_groups (id) ON DELETE CASCADE,
    member   uuid NOT NULL REFERENCES directory_users (id) ON DELETE CASCADE,
    added_at timestamptz NOT NULL,
    PRIMARY KEY (group_id, member)
);
CREATE INDEX directory_members_by_member ON directory_members (member);
