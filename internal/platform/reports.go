package platform

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

// Current user counts, interval activity and wallet totals have different time bases.
// A reporting day uses the selected fixed offset for both date grouping and filtering.
func report(r *request) (any, error) {
	query := r.web.Request.URL.Query()
	app, err := intParam(query.Get("app_id"), 0)
	if err != nil {
		return nil, err
	}
	agent, err := intParam(query.Get("agent_id"), 0)
	if err != nil {
		return nil, err
	}
	if app != 0 && !r.actor.app(app) {
		return nil, forbidden
	}
	scope, err := r.scopeIDs(agent, query.Get("tree") == "1")
	if err != nil {
		return nil, err
	}
	if !r.actor.Admin {
		if agent == 0 || r.actor.Scope == "self" {
			scope = r.actor.Visible
		}
		if agent != 0 && r.actor.Scope == "direct" && agent != r.actor.ID {
			scope = []int64{agent}
		}
	}
	appIDs := r.actor.Apps
	if app != 0 {
		appIDs = []int64{app}
	}
	allApps := app == 0 && r.actor.Admin
	allAgents := agent == 0 && r.actor.Admin
	from, e1 := time.Parse(time.RFC3339, query.Get("from"))
	to, e2 := time.Parse(time.RFC3339, query.Get("to"))
	if e1 != nil || e2 != nil || !to.After(from) || to.Sub(from) > 366*24*time.Hour {
		return nil, invalid("请选择不超过 366 天的时间范围")
	}
	_, offset := from.Zone()
	args := []any{allApps, appIDs, allAgents, scope, from, to, offset}
	// Use separate aggregates to avoid joining one card to every user's session.
	return r.one(`WITH users AS MATERIALIZED (
   SELECT u.id,u.created_at,g.access_kind FROM subjects u
   JOIN subject_access g ON g.subject_id=u.id
   WHERE ($1 OR u.app_id=ANY($2::bigint[])) AND ($3 OR u.owner_id=ANY($4::bigint[]))
  ), orders AS MATERIALIZED (
   SELECT b.id,b.created_at,b.quantity,b.total,b.snapshot->>'kind' AS kind,
       login_allowed(a.policy,b.snapshot->>'kind') AS allowed
   FROM batches b LEFT JOIN apps a ON a.id=b.app_id WHERE ($1 OR b.app_id=ANY($2)) AND ($3 OR b.issuer_id=ANY($4))
  ), claimed AS MATERIALIZED (
   SELECT d.created_at,b.kind FROM redemptions d JOIN cards c ON c.id=d.card_id JOIN orders b ON b.id=c.batch_id
   WHERE d.created_at >= $5 AND d.created_at < $6
  ), issued AS (
   SELECT * FROM orders WHERE created_at >= $5 AND created_at < $6
  ), activity AS (
   SELECT created_at,1 AS registrations,0 AS issued,0 AS used FROM users WHERE created_at >= $5 AND created_at < $6
   UNION ALL SELECT created_at,0,quantity,0 FROM issued
   UNION ALL SELECT created_at,0,0,1 FROM claimed
  ), trend AS (
   SELECT ((created_at AT TIME ZONE 'UTC')+make_interval(secs=>$7))::date AS day,
     sum(registrations) AS registrations,sum(issued) AS issued,sum(used) AS used FROM activity GROUP BY 1
  ), days AS (
   SELECT generate_series((($5::timestamptz AT TIME ZONE 'UTC')+make_interval(secs=>$7))::date::timestamp,
    ((($6::timestamptz-interval '1 microsecond') AT TIME ZONE 'UTC')+make_interval(secs=>$7))::date::timestamp,'1 day')::date AS day
  )
  SELECT (SELECT count(*) FROM users) AS users,
   (SELECT count(*) FROM users WHERE created_at >= $5 AND created_at < $6) AS registrations,
   (SELECT count(DISTINCT s.subject_id) FROM sessions s JOIN users u ON u.id=s.subject_id WHERE s.revoked_at IS NULL AND s.valid_until>now()) AS online,
   (SELECT count(*) FROM users WHERE access_kind='expiring') AS expiring,
   (SELECT count(*) FROM users WHERE access_kind='long_term') AS long_term,
   (SELECT count(*) FROM users WHERE access_kind='expired') AS expired,
   (SELECT count(*) FROM users WHERE access_kind='points_only') AS points_only,
   (SELECT count(*) FROM users WHERE access_kind='online_time') AS online_time,
   (SELECT count(*) FROM users WHERE access_kind='free') AS free,
   (SELECT coalesce(sum(quantity),0) FROM issued) AS issued,
   (SELECT coalesce(sum(total),0) FROM issued) AS spent,
   (SELECT count(*) FROM claimed) AS used,
   (SELECT count(*) FROM claimed WHERE kind='single') AS activations,
   (SELECT count(*) FROM claimed WHERE kind='recharge') AS redemptions,
   (SELECT count(*) FROM cards c JOIN orders o ON c.batch_id=o.id
      WHERE c.status='new' AND NOT c.frozen AND o.allowed AND c.delivery IS NOT NULL) AS available,
   (SELECT count(*) FROM cards c JOIN orders o ON c.batch_id=o.id WHERE c.frozen) AS frozen_cards,
   (SELECT coalesce(sum(amount),0) FROM ledger WHERE ($3 OR agent_id=ANY($4)) AND amount>0 AND created_at >= $5 AND created_at < $6) AS income,
   (SELECT coalesce(-sum(amount),0) FROM ledger WHERE ($3 OR agent_id=ANY($4)) AND amount<0 AND created_at >= $5 AND created_at < $6) AS outgoing,
   (SELECT jsonb_agg(jsonb_build_object('day',d.day,'registrations',coalesce(t.registrations,0),
     'issued',coalesce(t.issued,0),'used',coalesce(t.used,0)) ORDER BY d.day)
     FROM days d LEFT JOIN trend t USING(day)) AS trend`, args...)
}

const reconcileSQL = `WITH lines AS (
 SELECT l.*,lag(balance,1,0::bigint) OVER (PARTITION BY agent_id ORDER BY id) AS previous
 FROM ledger l
), wallets AS (
 SELECT o.id,o.username,o.balance,coalesce(sum(l.amount),0) AS expected,
   count(*) FILTER(WHERE l.balance<>l.previous+l.amount) AS mismatches
 FROM operators o LEFT JOIN lines l ON l.agent_id=o.id WHERE NOT o.admin GROUP BY o.id
), failures AS (
 SELECT b.id FROM batches b LEFT JOIN cards c ON c.batch_id=b.id
 GROUP BY b.id HAVING count(c.id)<>b.quantity OR b.total <>
  (SELECT coalesce(-sum(amount),0) FROM ledger WHERE batch_id=b.id AND kind='issue')
 OR b.margin<>(SELECT coalesce(sum(amount),0) FROM ledger WHERE batch_id=b.id AND kind='margin')
 OR (b.reversed_at IS NOT NULL AND (bool_or(c.status<>'void') OR (SELECT coalesce(sum(amount),0) FROM ledger WHERE batch_id=b.id)<>0))
), invalid_cards AS (
 SELECT c.id FROM cards c JOIN batches b ON b.id=c.batch_id LEFT JOIN redemptions d ON c.id=d.card_id
 WHERE (c.status='used')<>(d.card_id IS NOT NULL)
 OR (c.revoked AND b.snapshot->>'kind'<>'single')
 OR (c.status='used' AND b.snapshot->>'kind'='single' AND c.deleted_at IS NOT NULL AND NOT c.revoked)
)
SELECT jsonb_build_object(
 'wallets',(SELECT count(*) FROM wallets),
 'balance',(SELECT coalesce(sum(balance),0) FROM wallets),
 'wallet_errors',(SELECT coalesce(jsonb_agg(id),'[]') FROM wallets WHERE balance<>expected OR mismatches>0),
 'batch_errors',(SELECT coalesce(jsonb_agg(id),'[]') FROM failures),
 'card_errors',(SELECT coalesce(jsonb_agg(id),'[]') FROM invalid_cards),
 'checked_at',clock_timestamp()
)`

func reconcile(ctx context.Context, tx pgx.Tx) (json.RawMessage, error) {
	var result json.RawMessage
	if err := tx.QueryRow(ctx, reconcileSQL).Scan(&result); err != nil {
		return nil, err
	}
	_, err := tx.Exec(ctx, `INSERT INTO reconciliation(day,details) VALUES(current_date,$1)
  ON CONFLICT(day) DO UPDATE SET details=excluded.details,checked_at=now()`, result)
	return result, err
}

func runCheck(r *request) (any, error) {
	result, err := reconcile(r, r.tx)
	if err != nil {
		return nil, err
	}
	return result, r.log("ledger.reconcile", "wallets", 0, 0, "核对钱包余额、交易、卡密和批次")
}
