-- SAML 2.0 service-provider support on top of sso_providers.
ALTER TABLE sso_providers DROP CONSTRAINT sso_providers_type_check;
ALTER TABLE sso_providers ADD CONSTRAINT sso_providers_type_check CHECK (type IN ('azure', 'okta', 'google', 'oidc', 'saml'));
ALTER TABLE sso_providers
    ADD COLUMN saml_metadata text  NOT NULL DEFAULT '',   -- IdP metadata XML (carries the signing certificate)
    ADD COLUMN attr_mappings jsonb NOT NULL DEFAULT '{}'; -- {"email":..,"name":..,"subject":..} attribute names
