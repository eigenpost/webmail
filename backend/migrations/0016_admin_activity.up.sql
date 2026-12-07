-- 0016_admin_activity.up.sql
--
-- Every change made in the admin app: who made it, what it was and what it was made to. Kept 90
-- days by the server's daily pruning. The target is an address, domain, provider, queue id or
-- person's address; never a password, secret or message content.

CREATE TABLE admin_activity (
    id      BIGSERIAL PRIMARY KEY,
    at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Nothing removes a user today; if something does, their entries go with them.
    user_id UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    action  TEXT NOT NULL CHECK (action ~ '^[a-z_]+\.[a-z_0-9]+$'),
    target  TEXT NOT NULL DEFAULT '' CHECK (char_length(target) <= 320)
);

-- Activity pages newest first by id, for everyone or one person; the prune looks only at the time.
CREATE INDEX admin_activity_user_id_idx ON admin_activity (user_id, id DESC);
CREATE INDEX admin_activity_at_idx ON admin_activity (at);
