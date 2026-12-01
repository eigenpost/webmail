-- 0019_named_brands.down.sql
--
-- Back to one brand per domain: each brand given to a domain becomes that domain's, under the
-- brand's name cut to the old limit. Brands given only to hosts or people, and those assignments,
-- are lost.

CREATE TABLE domain_brands (
    domain     TEXT PRIMARY KEY CHECK (domain = lower(domain) AND domain <> ''),
    name       TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60),
    accent     TEXT CHECK (accent ~ '^#[0-9a-f]{6}$'),
    radius     TEXT,
    logo       BYTEA CHECK (octet_length(logo) <= 262144),
    logo_type  TEXT CHECK (logo_type IN ('image/png', 'image/svg+xml')),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by UUID REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT domain_brands_logo_whole CHECK ((logo IS NULL) = (logo_type IS NULL))
);

INSERT INTO domain_brands (domain, name, accent, radius, logo, logo_type, updated_at, updated_by)
SELECT a.name, left(b.name, 60), b.accent, b.radius, b.logo, b.logo_type, b.updated_at, b.updated_by
FROM brand_assignments a JOIN brands b ON b.id = a.brand_id
WHERE a.kind = 'domain';

DROP TABLE brand_assignments;
DROP TABLE brands;
