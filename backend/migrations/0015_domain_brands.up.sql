-- 0015_domain_brands.up.sql
--
-- What administrators set in the dashboard, served over the operator file's settings without a
-- restart: a brand per mail domain, and the Google and Microsoft sign-in registrations. A provider's
-- client secret is sealed with the secrets keyset like the passwords, bound to its row.

CREATE TABLE domain_brands (
    domain     TEXT PRIMARY KEY CHECK (domain = lower(domain) AND domain <> ''),
    name       TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60),
    accent     TEXT CHECK (accent ~ '^#[0-9a-f]{6}$'),
    radius     TEXT,
    -- A PNG or SVG of at most 256 KB, with its type; both or neither.
    logo       BYTEA CHECK (octet_length(logo) <= 262144),
    logo_type  TEXT CHECK (logo_type IN ('image/png', 'image/svg+xml')),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by UUID REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT domain_brands_logo_whole CHECK ((logo IS NULL) = (logo_type IS NULL))
);

CREATE TABLE provider_settings (
    provider      TEXT PRIMARY KEY CHECK (provider IN ('google', 'microsoft')),
    client_id     TEXT NOT NULL CHECK (client_id <> ''),
    secret_sealed BYTEA NOT NULL,
    -- Microsoft's directory people sign in from; Google has none.
    tenant        TEXT CHECK ((provider = 'google') = (tenant IS NULL)),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by    UUID REFERENCES users (id) ON DELETE SET NULL
);
