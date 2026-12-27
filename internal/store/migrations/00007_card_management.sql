-- +goose Up
UPDATE apps SET policy = '{"login_mode":"both"}'::jsonb || policy;

-- A disabled login method pauses sales without changing the operator's enabled flag.
-- +goose StatementBegin
CREATE FUNCTION login_allowed(policy jsonb, kind text) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE kind
        WHEN 'wallet' THEN true
        WHEN 'single' THEN policy->>'login_mode' IN ('both','card')
        WHEN 'account' THEN policy->>'login_mode' IN ('both','account')
        WHEN 'recharge' THEN policy->>'login_mode' IN ('both','account')
        ELSE false
    END
$$;
-- +goose StatementEnd

-- Legacy batches are converted by the service with the original delivery key.
ALTER TABLE batches ALTER COLUMN download_until DROP NOT NULL;

-- status='used' is a historical redemption, even when a login card is revoked later.
ALTER TABLE cards
    ADD COLUMN frozen boolean NOT NULL DEFAULT false,
    ADD COLUMN revoked boolean NOT NULL DEFAULT false CHECK (NOT revoked OR status='used'),
    ADD COLUMN deleted_at timestamptz,
    ADD COLUMN delivery bytea CHECK (delivery IS NULL OR status='new'),
    ADD COLUMN taken_at timestamptz,
    ADD COLUMN taken_by bigint REFERENCES operators(id),
    ADD COLUMN revision bigint NOT NULL DEFAULT 1,
    ADD CHECK (NOT frozen OR (status<>'void' AND NOT revoked AND deleted_at IS NULL)),
    ADD CHECK (deleted_at IS NULL OR status<>'new');

-- The old download endpoint returned every code in the batch.
WITH last_download AS (
    SELECT DISTINCT ON (target) target, created_at, operator_id
    FROM audit WHERE action='batch.download' AND result='OK'
    ORDER BY target, created_at DESC, id DESC
)
UPDATE cards c SET taken_at=d.created_at, taken_by=d.operator_id
FROM last_download d WHERE c.batch_id::text=d.target;

CREATE INDEX cards_inventory ON cards(batch_id,id) WHERE status='new' AND NOT frozen;
CREATE INDEX cards_removed ON cards(id) WHERE deleted_at IS NOT NULL;
CREATE INDEX batches_plan ON batches(plan_id,id);

ALTER TABLE jobs ADD COLUMN reason text NOT NULL DEFAULT '';
ALTER TABLE job_items ADD COLUMN card_revision bigint, ADD COLUMN card_owner bigint;
