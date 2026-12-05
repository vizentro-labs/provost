-- Free-form request forms: more question types, and an ordered layout of blocks per form.
ALTER TABLE custom_field_defs DROP CONSTRAINT custom_field_defs_type_check;
ALTER TABLE custom_field_defs ADD CONSTRAINT custom_field_defs_type_check CHECK (type IN
    ('text', 'long_text', 'email', 'url', 'phone', 'time', 'number', 'boolean', 'date', 'select', 'multiselect', 'user', 'ci'));

-- Empty means the standard order: summary, requester, the fields, details.
ALTER TABLE ticket_templates ADD COLUMN layout jsonb NOT NULL DEFAULT '[]';
