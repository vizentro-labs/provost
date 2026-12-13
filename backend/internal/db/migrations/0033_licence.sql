-- The enterprise licence installed from the console. One row for the whole server; the
-- PROVOST_LICENCE environment variable, when set, takes precedence over it.
CREATE TABLE instance_licence (
    id           boolean PRIMARY KEY DEFAULT true CHECK (id),
    licence      text NOT NULL,
    installed_by uuid REFERENCES users(id) ON DELETE SET NULL,
    installed_at timestamptz NOT NULL DEFAULT now()
);
