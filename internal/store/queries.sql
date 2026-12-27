-- name: OperatorByName :one
SELECT id, password_hash FROM operators WHERE username=$1 AND NOT disabled;

-- name: GetOperator :one
SELECT id, username, admin, coalesce(parent_id,0)::bigint AS parent_id,
       disabled, permissions, scope, rate_bp, balance, share_margin, opening_fee, opening_bonus, transfer_bp, child_rate_bp
FROM operators WHERE id=$1;

-- name: ConsoleSession :one
SELECT operator_id, csrf FROM console_sessions
WHERE token_hash=$1 AND valid_until>clock_timestamp();

-- name: RevokeSessions :exec
UPDATE sessions SET revoked_at=clock_timestamp()
WHERE subject_id=$1 AND revoked_at IS NULL;

-- name: ChangeBalance :one
UPDATE operators SET balance=balance+sqlc.arg(delta)::bigint
WHERE id=sqlc.arg(id) AND balance+sqlc.arg(delta)::bigint>=0
RETURNING balance;

-- name: ChangePoints :one
UPDATE subjects SET points=points+sqlc.arg(delta)::bigint,
    pass_points=greatest(0,pass_points+least(0,sqlc.arg(delta)::bigint))
WHERE id=sqlc.arg(id) AND points+sqlc.arg(delta)::bigint>=0
RETURNING points;

-- name: ExtendFeature :exec
INSERT INTO grants(subject_id,feature,expires_at,source)
VALUES(sqlc.arg(subject_id),sqlc.arg(feature),
    clock_timestamp()+make_interval(secs => sqlc.arg(duration)::bigint),sqlc.arg(source))
ON CONFLICT(subject_id,feature) DO UPDATE SET
    expires_at=greatest(grants.expires_at,clock_timestamp())+make_interval(secs => sqlc.arg(duration)::bigint),
    issued_at=clock_timestamp(), source=excluded.source;

-- name: AppendAudit :exec
INSERT INTO audit(operator_id,app_id,subject_id,action,target,details,ip,request_id)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8);

-- name: SettleCard :execrows
UPDATE cards SET status='used', delivery=NULL, revision=revision+1
WHERE id=$1 AND status='new' AND NOT frozen;

-- name: IsDenied :one
SELECT EXISTS(SELECT 1 FROM denylist WHERE app_id=sqlc.arg(app_id)
    AND (expires_at IS NULL OR expires_at>clock_timestamp())
    AND ((kind='ip' AND value=sqlc.arg(ip)) OR (kind='device' AND value=sqlc.arg(device)))) AS denied;
