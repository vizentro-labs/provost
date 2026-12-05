-- A team lead is a member who may manage that team's roster. It belongs to the team, not the person:
-- someone can lead one team and be an ordinary member of another.
ALTER TABLE team_members ADD COLUMN is_lead boolean NOT NULL DEFAULT false;
