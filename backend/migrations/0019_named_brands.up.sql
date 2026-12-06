-- 0019_named_brands.up.sql
--
-- Brands become named designs an administrator gives to web addresses (hosts), mail domains and
-- people (their sign-in addresses). Each host, domain or person has at most one brand, which the
-- assignments' primary key holds. Each brand set per domain before becomes one brand given to that
-- domain.

CREATE TABLE brands (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name       TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
    accent     TEXT CHECK (accent ~ '^#[0-9a-f]{6}$'),
    radius     TEXT,
    -- A PNG or SVG of at most 256 KB, with its type; both or neither.
    logo       BYTEA CHECK (octet_length(logo) <= 262144),
    logo_type  TEXT CHECK (logo_type IN ('image/png', 'image/svg+xml')),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by UUID REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT brands_logo_whole CHECK ((logo IS NULL) = (logo_type IS NULL))
);

-- Names are told apart regardless of case, as an administrator reads them.
CREATE UNIQUE INDEX brands_name_key ON brands (lower(name));

CREATE TABLE brand_assignments (
    kind     TEXT NOT NULL CHECK (kind IN ('host', 'domain', 'user')),
    name     TEXT NOT NULL CHECK (name = lower(name) AND name <> ''),
    brand_id UUID NOT NULL REFERENCES brands (id) ON DELETE CASCADE,
    PRIMARY KEY (kind, name)
);

CREATE INDEX brand_assignments_brand_id_idx ON brand_assignments (brand_id);

-- Each brand keeps its name; one without a name takes its domain's. Names are unique now, so where
-- two brands share a name (in any case) the later ones, by domain, get " (<domain>)" added, cut to fit.
CREATE TEMPORARY TABLE named_brands AS
WITH named AS (
    SELECT domain, coalesce(nullif(btrim(name), ''), domain) AS name FROM domain_brands
), ranked AS (
    SELECT domain, name, row_number() OVER (PARTITION BY lower(name) ORDER BY domain) AS n FROM named
)
SELECT domain,
       left(CASE WHEN n = 1 THEN name
                 ELSE left(name, greatest(64 - char_length(domain) - 3, 1)) || ' (' || domain || ')' END, 64) AS name
FROM ranked;

WITH moved AS (
    INSERT INTO brands (name, accent, radius, logo, logo_type, updated_at, updated_by)
    SELECT n.name, d.accent, d.radius, d.logo, d.logo_type, d.updated_at, d.updated_by
    FROM domain_brands d JOIN named_brands n ON n.domain = d.domain
    RETURNING id, name
)
INSERT INTO brand_assignments (kind, name, brand_id)
SELECT 'domain', n.domain, moved.id FROM moved JOIN named_brands n ON n.name = moved.name;

DROP TABLE named_brands;
DROP TABLE domain_brands;
