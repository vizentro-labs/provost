-- Who has a ticket open right now. A heartbeat every ~20s refreshes a row; a viewer
-- is anyone seen in the last 45s. Unlogged: it is cheap to write and fine to lose on a crash.
CREATE UNLOGGED TABLE ticket_viewers (
    ticket_id uuid NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    user_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    last_seen timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (ticket_id, user_id)
);
CREATE INDEX ticket_viewers_seen ON ticket_viewers (last_seen);
