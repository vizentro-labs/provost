-- A workspace's own name, colour and logo on the console, the portal, sign-in and email.
CREATE TABLE workspace_branding (
    workspace_id uuid PRIMARY KEY REFERENCES workspaces (id) ON DELETE CASCADE,
    name         text NOT NULL DEFAULT '' CHECK (length(name) <= 60),
    accent       text NOT NULL DEFAULT '' CHECK (accent ~ '^(#[0-9a-f]{6})?$'),
    logo         bytea CHECK (length(logo) <= 204800),
    logo_type    text NOT NULL DEFAULT '' CHECK (logo_type IN ('', 'image/png', 'image/jpeg', 'image/webp')),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
