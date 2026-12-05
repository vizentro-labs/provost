-- How long the assistant waits for the model before giving up (the server cuts requests off at 30 s).
ALTER TABLE workspace_ai ADD COLUMN timeout_s smallint NOT NULL DEFAULT 25 CHECK (timeout_s BETWEEN 5 AND 28);
