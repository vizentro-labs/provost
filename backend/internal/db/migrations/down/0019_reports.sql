ALTER TABLE users DROP COLUMN IF EXISTS home_dashboard_id;
DROP TABLE IF EXISTS dashboards, saved_views CASCADE;
