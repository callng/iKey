-- +goose Up
ALTER TABLE operators
 ADD COLUMN opening_fee bigint NOT NULL DEFAULT 0 CHECK(opening_fee BETWEEN 0 AND 10000000000),
 ADD COLUMN opening_bonus bigint NOT NULL DEFAULT 0 CHECK(opening_bonus BETWEEN 0 AND 10000000000),
 ADD COLUMN transfer_bp integer NOT NULL DEFAULT 10000 CHECK(transfer_bp BETWEEN 1 AND 10000),
 ADD COLUMN child_rate_bp integer NOT NULL DEFAULT 10000 CHECK(child_rate_bp BETWEEN 1 AND 10000);

CREATE INDEX IF NOT EXISTS redemptions_created ON redemptions(created_at,card_id);
CREATE INDEX IF NOT EXISTS ledger_batch ON ledger(batch_id) WHERE batch_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS ledger_reconcile ON ledger(agent_id,created_at);
CREATE INDEX IF NOT EXISTS batches_expiry ON batches(download_until) WHERE delivery IS NOT NULL;
CREATE INDEX IF NOT EXISTS jobs_queue ON jobs(id) WHERE finished_at IS NULL;
CREATE INDEX IF NOT EXISTS job_owner ON jobs(operator_id,id);
