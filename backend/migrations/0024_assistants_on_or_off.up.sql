-- 0024_assistants_on_or_off.up.sql
--
-- Assistants are on or off for everyone who can sign in; the stored setting keeps only the switch. A setting
-- that listed anyone comes back off rather than open, since dropping its lists would let in everyone they
-- kept out; the admin app then shows No one, and turning it on is one choice.

UPDATE operator_settings
SET value = jsonb_build_object(
    'enabled',
    (value->>'enabled')::boolean
        AND jsonb_array_length(COALESCE(value->'allow', '[]'::jsonb)) = 0
        AND jsonb_array_length(COALESCE(value->'block', '[]'::jsonb)) = 0
)
WHERE key = 'assistants';
