DROP TABLE IF EXISTS idempotency_keys;
DROP TABLE IF EXISTS webhook_subscriptions;
DROP TABLE IF EXISTS outbox_events;
DROP TABLE IF EXISTS jobs;
DROP TABLE IF EXISTS audit_log CASCADE;
DROP FUNCTION IF EXISTS provost_ensure_audit_partitions(integer);
DROP FUNCTION IF EXISTS provost_audit_immutable();
