-- Files picked on a form before the ticket exists. Sending the ticket moves them onto it; a saved draft keeps
-- them; anything no draft mentions is removed after a day.
CREATE TABLE staged_files (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL,
    owner_id     uuid NOT NULL,
    filename     text NOT NULL CHECK (length(filename) BETWEEN 1 AND 255),
    content_type text NOT NULL,
    size_bytes   bigint NOT NULL CHECK (size_bytes >= 0),
    sha256       bytea NOT NULL,
    data         bytea NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (workspace_id, owner_id) REFERENCES users (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX staged_files_owner ON staged_files (workspace_id, owner_id);
CREATE INDEX staged_files_age ON staged_files (created_at);
