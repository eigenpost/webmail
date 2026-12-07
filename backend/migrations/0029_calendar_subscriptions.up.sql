-- 0029_calendar_subscriptions.up.sql
--
-- Calendar links (.ics feeds) a person subscribes to, read-only. Only the link, a name and a colour are
-- kept; the feed itself is fetched and held in memory, never stored.

CREATE TABLE calendar_subscriptions (
    id         UUID PRIMARY KEY,
    user_id    UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    url        TEXT NOT NULL CHECK (char_length(url) BETWEEN 1 AND 2048),
    name       TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    color      TEXT CHECK (color IN ('blue', 'green', 'red', 'orange', 'yellow', 'purple', 'pink', 'teal')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, url)
);

-- Removing a subscription asks whether anyone else still names its link.
CREATE INDEX calendar_subscriptions_url_idx ON calendar_subscriptions (url);
