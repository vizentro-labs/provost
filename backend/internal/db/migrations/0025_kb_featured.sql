-- Featured articles are the "useful links" shown beside the ticket forms. A short, closed list: the API caps it.
ALTER TABLE kb_articles ADD COLUMN featured boolean NOT NULL DEFAULT false;
CREATE INDEX kb_articles_featured ON kb_articles (workspace_id) WHERE featured;
