-- +goose Up
UPDATE apps SET policy = jsonb_build_object(
    'billing_mode','mixed', 'time_cards','calendar', 'cost_requires_grant','{}'::jsonb,
    'gift_online_seconds',0, 'trial_online_seconds',0, 'trial_points',0, 'unbind_online_seconds',0,
    'release_notes',''
) || policy;

ALTER TABLE plans ADD COLUMN online_seconds bigint NOT NULL DEFAULT 0 CHECK (online_seconds >= 0);
-- Keep fractional seconds across heartbeat, logout and reconnect boundaries.
ALTER TABLE subjects ADD COLUMN online_us bigint NOT NULL DEFAULT 0 CHECK (online_us >= 0),
    ADD COLUMN meter_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    -- Only the unspent part of a points-only sale carries the old login right.
    ADD COLUMN pass_points bigint NOT NULL DEFAULT 0 CHECK (pass_points BETWEEN 0 AND points);
CREATE INDEX subject_meter ON subjects(app_id, id) WHERE online_us > 0;
CREATE INDEX session_meter ON sessions(subject_id, valid_until);

CREATE TABLE time_events (
    id bigserial PRIMARY KEY,
    subject_id bigint NOT NULL REFERENCES subjects(id),
    kind text NOT NULL CHECK (kind IN ('calendar','online')),
    amount_us bigint NOT NULL,
    balance_us bigint NOT NULL CHECK (balance_us >= 0),
    reason text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX time_subject ON time_events(subject_id, id);

-- Merge overlapping leases before summing. Revocation also covers administrative
-- termination, session replacement and logout. An abandoned lease ends by itself.
-- +goose StatementBegin
CREATE FUNCTION online_usage_us(account_id bigint, since_at timestamptz, until_at timestamptz)
RETURNS bigint LANGUAGE sql STABLE AS $$
    SELECT coalesce(sum(extract(epoch FROM upper(period) - lower(period)) * 1000000),0)::bigint
    FROM (
        SELECT unnest(range_agg(tstzrange(greatest(s.created_at, since_at),
                    least(s.valid_until, s.revoked_at, until_at), '[)'))) AS period
        FROM sessions s
        WHERE s.subject_id=account_id AND s.valid_until>since_at
          AND least(s.valid_until, s.revoked_at, until_at)>greatest(s.created_at, since_at)
    ) merged;
$$;
-- +goose StatementEnd

-- Read paths project outstanding consumption at one instant. Under a subject
-- lock the very same projection is used to persist the balance and its cursor.
CREATE VIEW subject_balances AS
SELECT u.id AS subject_id, u.app_id, g.expires_at, a.policy->>'billing_mode' AS billing_mode,
       u.pass_points>0 AS points_pass, a.status='free' AS free,
       CASE WHEN u.online_us=0 OR a.status='free' OR a.policy->>'billing_mode'='points'
            THEN u.online_us
            ELSE greatest(0::bigint, u.online_us - online_usage_us(u.id,
                        greatest(u.meter_at, g.expires_at), statement_timestamp()))
       END AS remaining_us
FROM subjects u JOIN apps a ON a.id=u.app_id
LEFT JOIN grants g ON g.subject_id=u.id AND g.feature='app.run';

CREATE VIEW subject_access AS
SELECT b.*,
    CASE WHEN b.billing_mode='points' THEN 'points_only'
         WHEN b.expires_at>statement_timestamp()+interval '7 days' THEN 'long_term'
         WHEN b.expires_at>statement_timestamp() THEN 'expiring'
         WHEN b.remaining_us>0 THEN 'online_time'
         WHEN b.points_pass THEN 'points_only'
         WHEN b.free THEN 'free'
         ELSE 'expired' END AS access_kind
FROM subject_balances b;
