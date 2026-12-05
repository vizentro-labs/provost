-- Knowledge base. Articles are versioned; search uses the same 'simple' text
-- configuration as tickets so behaviour is predictable across languages.
CREATE TABLE kb_articles (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    slug         text NOT NULL CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,98}$'),
    title        text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    summary      text NOT NULL DEFAULT '' CHECK (length(summary) <= 1000),
    body         text NOT NULL CHECK (length(body) BETWEEN 1 AND 200000),
    status       text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published', 'archived')),
    audience     text NOT NULL DEFAULT 'all' CHECK (audience IN ('all', 'staff')),  -- 'staff' hides it from end users
    category     text,
    tags         text[] NOT NULL DEFAULT '{}',
    author_id    uuid NOT NULL,
    version      integer NOT NULL DEFAULT 1,
    published_at timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    tsv          tsvector,
    UNIQUE (workspace_id, slug),
    UNIQUE (workspace_id, id),
    FOREIGN KEY (workspace_id, author_id) REFERENCES users (workspace_id, id)
);
CREATE INDEX kb_articles_tsv ON kb_articles USING gin (tsv);
CREATE INDEX kb_articles_list ON kb_articles (workspace_id, id DESC);

CREATE FUNCTION provost_kb_tsv() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.tsv := setweight(to_tsvector('simple', coalesce(NEW.title, '')), 'A')
            || setweight(to_tsvector('simple', coalesce(NEW.summary, '') || ' ' || array_to_string(NEW.tags, ' ')), 'B')
            || setweight(to_tsvector('simple', coalesce(NEW.body, '')), 'C');
    RETURN NEW;
END $$;
CREATE TRIGGER kb_articles_tsv BEFORE INSERT OR UPDATE OF title, summary, body, tags ON kb_articles
    FOR EACH ROW EXECUTE FUNCTION provost_kb_tsv();

CREATE TABLE kb_article_versions (
    article_id uuid NOT NULL REFERENCES kb_articles (id) ON DELETE CASCADE,
    version    integer NOT NULL,
    title      text NOT NULL,
    summary    text NOT NULL,
    body       text NOT NULL,
    editor_id  uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (article_id, version)
);

-- "This article is relevant to (or solved) this ticket."
CREATE TABLE ticket_kb_links (
    workspace_id uuid NOT NULL,
    ticket_id    uuid NOT NULL,
    article_id   uuid NOT NULL,
    linked_by    uuid NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (ticket_id, article_id),
    FOREIGN KEY (workspace_id, ticket_id)  REFERENCES tickets (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, article_id) REFERENCES kb_articles (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX ticket_kb_links_article ON ticket_kb_links (article_id);
