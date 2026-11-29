-- 0013_oauth_clients
--
-- Web assistants that registered themselves to sign in (dynamic client registration). A client
-- that publishes its own metadata document is fetched instead and never stored. No secret is
-- kept: these clients authenticate with PKCE alone.

CREATE TABLE oauth_clients (
    client_id     TEXT PRIMARY KEY,
    client_name   TEXT NOT NULL,
    redirect_uris TEXT[] NOT NULL CHECK (cardinality(redirect_uris) > 0),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
