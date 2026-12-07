-- 0021_brand_variants.up.sql
--
-- More of a brand's look set in the dashboard: an accent for dark mode, a logo for dark mode, a
-- square app icon (a PNG of at most 512 KB, as the operator file takes) and a favicon for the
-- browser tab (an SVG or PNG of at most 100 KB), each with its type, both or neither; the colours
-- of each mode's surfaces, kept as the dashboard sent them, the logo's height in CSS pixels, and the
-- language the brand suggests. The logo also takes what the operator file allowed (JPEG, WebP, up
-- to 512 KB), since the file's brands are copied in here at start.

ALTER TABLE brands
    DROP CONSTRAINT brands_logo_check,
    DROP CONSTRAINT brands_logo_type_check,
    ADD CONSTRAINT brands_logo_check CHECK (octet_length(logo) <= 524288),
    ADD CONSTRAINT brands_logo_type_check CHECK (logo_type IN ('image/png', 'image/svg+xml', 'image/jpeg', 'image/webp')),
    ADD COLUMN language       TEXT CHECK (language <> ''),
    ADD COLUMN accent_dark    TEXT CHECK (accent_dark ~ '^#[0-9a-f]{6}$'),
    ADD COLUMN logo_dark      BYTEA CHECK (octet_length(logo_dark) <= 262144),
    ADD COLUMN logo_dark_type TEXT CHECK (logo_dark_type IN ('image/png', 'image/svg+xml')),
    ADD COLUMN icon           BYTEA CHECK (octet_length(icon) <= 524288),
    ADD COLUMN favicon        BYTEA CHECK (octet_length(favicon) <= 102400),
    ADD COLUMN favicon_type   TEXT CHECK (favicon_type IN ('image/png', 'image/svg+xml')),
    ADD COLUMN surfaces       JSONB CHECK (jsonb_typeof(surfaces) = 'object'),
    ADD COLUMN surfaces_light JSONB CHECK (jsonb_typeof(surfaces_light) = 'object'),
    ADD COLUMN logo_height    SMALLINT CHECK (logo_height BETWEEN 16 AND 64),
    ADD CONSTRAINT brands_logo_dark_whole CHECK ((logo_dark IS NULL) = (logo_dark_type IS NULL)),
    ADD CONSTRAINT brands_favicon_whole CHECK ((favicon IS NULL) = (favicon_type IS NULL));
