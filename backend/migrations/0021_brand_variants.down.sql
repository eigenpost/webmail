-- 0021_brand_variants.down.sql
--
-- Brands keep one accent and one logo again; the dark ones, icons, favicons,
-- surfaces, logo heights and languages are lost.

-- A logo only the operator file allowed goes with it.
UPDATE brands SET logo = NULL, logo_type = NULL
WHERE logo_type NOT IN ('image/png', 'image/svg+xml') OR octet_length(logo) > 262144;

ALTER TABLE brands
    DROP CONSTRAINT brands_logo_check,
    DROP CONSTRAINT brands_logo_type_check,
    ADD CONSTRAINT brands_logo_check CHECK (octet_length(logo) <= 262144),
    ADD CONSTRAINT brands_logo_type_check CHECK (logo_type IN ('image/png', 'image/svg+xml')),
    DROP COLUMN language,
    DROP COLUMN accent_dark,
    DROP COLUMN logo_dark,
    DROP COLUMN logo_dark_type,
    DROP COLUMN icon,
    DROP COLUMN favicon,
    DROP COLUMN favicon_type,
    DROP COLUMN surfaces,
    DROP COLUMN surfaces_light,
    DROP COLUMN logo_height;
