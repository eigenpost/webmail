-- An action can name a sub-step (settings.systemMail.test): allow more than one dot.
ALTER TABLE admin_activity DROP CONSTRAINT admin_activity_action_check;
ALTER TABLE admin_activity ADD CONSTRAINT admin_activity_action_check CHECK (action ~ '^[a-z_]+(\.[a-zA-Z_0-9]+)+$');
