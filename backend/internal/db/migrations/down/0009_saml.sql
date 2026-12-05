DELETE FROM sso_providers WHERE type = 'saml';
ALTER TABLE sso_providers DROP COLUMN attr_mappings, DROP COLUMN saml_metadata;
ALTER TABLE sso_providers DROP CONSTRAINT sso_providers_type_check;
ALTER TABLE sso_providers ADD CONSTRAINT sso_providers_type_check CHECK (type IN ('azure', 'okta', 'google', 'oidc'));
