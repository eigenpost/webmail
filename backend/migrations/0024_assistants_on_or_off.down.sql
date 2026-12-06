-- 0024_assistants_on_or_off.down.sql
--
-- The older setting has its lists again, empty: the switch alone decided while they were gone.

UPDATE operator_settings
SET value = jsonb_build_object('enabled', (value->>'enabled')::boolean, 'allow', '[]'::jsonb, 'block', '[]'::jsonb)
WHERE key = 'assistants';
