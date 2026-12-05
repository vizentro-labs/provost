-- Enterprise hardening: SSO enforcement and audit retention.

-- off:     personal access tokens work for everyone.
-- members: humans who are not admins must sign in through SSO (their PATs stop working);
--          admins keep PATs as break-glass access if the identity provider is down.
-- all:     every human must use SSO. Service accounts and agents are never affected.
ALTER TABLE workspaces
    ADD COLUMN sso_enforcement text NOT NULL DEFAULT 'off' CHECK (sso_enforcement IN ('off', 'members', 'all'));

-- Drops monthly audit partitions that end before now() - retain_days and
-- returns how many. Partition-granular on purpose: DROP TABLE is instant and
-- never touches the append-only trigger. Retention is therefore global, and
-- the current month is always kept.
CREATE FUNCTION provost_drop_audit_partitions(retain_days integer) RETURNS integer
LANGUAGE plpgsql AS $$
DECLARE
    r       record;
    n       integer := 0;
    cutoff  date := ((now() AT TIME ZONE 'UTC') - make_interval(days => retain_days))::date;
    month_s date;
BEGIN
    IF retain_days < 1 THEN RETURN 0; END IF;
    FOR r IN
        SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
        WHERE i.inhparent = 'audit_log'::regclass AND c.relname ~ '^audit_log_[0-9]{4}_[0-9]{2}$'
    LOOP
        month_s := to_date(substr(r.relname, 11), 'YYYY_MM');
        IF (month_s + interval '1 month')::date <= cutoff THEN
            EXECUTE format('DROP TABLE %I', r.relname);
            n := n + 1;
        END IF;
    END LOOP;
    RETURN n;
END $$;
