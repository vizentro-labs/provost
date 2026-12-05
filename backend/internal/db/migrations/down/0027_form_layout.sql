ALTER TABLE ticket_templates DROP COLUMN layout;
-- Answers already on tickets stay; the question definitions fall back to plain text.
UPDATE custom_field_defs SET type = 'text' WHERE type IN ('long_text', 'email', 'url', 'phone', 'time');
ALTER TABLE custom_field_defs DROP CONSTRAINT custom_field_defs_type_check;
ALTER TABLE custom_field_defs ADD CONSTRAINT custom_field_defs_type_check CHECK (type IN
    ('text', 'number', 'boolean', 'date', 'select', 'multiselect', 'user', 'ci'));
