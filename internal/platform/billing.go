package platform

import (
	"errors"

	"github.com/jackc/pgx/v5"
)

const microsPerSecond = 1000000

func (p Policy) validModes() bool {
	return (p.Billing == "time" || p.Billing == "points" || p.Billing == "mixed") &&
		(p.TimeCards == "both" || p.TimeCards == "calendar" || p.TimeCards == "online")
}

func (p Policy) permits(calendar, online, points int64) bool {
	if p.Billing == "points" {
		return calendar == 0 && online == 0
	}
	return (points == 0 || p.Billing == "mixed") &&
		(online == 0 || p.TimeCards != "calendar") &&
		(calendar == 0 || p.TimeCards != "online")
}

// Preserve the last prices for points sold before the app switched to time.
func (p Policy) featureCosts(points int64) map[string]int64 {
	if p.Billing == "time" && points == 0 {
		return map[string]int64{}
	}
	return p.Costs
}

func (p Policy) metersTime(status string) bool {
	return status != "free" && p.Billing != "points"
}

func (p Policy) validBilling() bool {
	for key := range p.CostRequiresGrant {
		if _, ok := p.Costs[key]; !ok {
			return false
		}
	}
	return p.validModes() && p.GiftOnlineSeconds >= 0 && p.GiftOnlineSeconds <= maxSeconds &&
		p.TrialOnlineSeconds >= 0 && p.TrialOnlineSeconds <= maxSeconds &&
		p.TrialPoints >= 0 && p.TrialPoints <= maxAmount &&
		p.UnbindOnlineSeconds >= 0 && p.UnbindOnlineSeconds <= maxSeconds &&
		p.permits(p.GiftSeconds, p.GiftOnlineSeconds, p.GiftPoints) &&
		p.permits(p.TrialSeconds, p.TrialOnlineSeconds, p.TrialPoints) &&
		p.permits(p.UnbindSeconds, p.UnbindOnlineSeconds, p.UnbindPoints)
}

func (p Policy) permitsPlan(plan Plan) bool {
	if !p.permits(plan.Features["app.run"], plan.OnlineSeconds, plan.Points) {
		return false
	}
	if plan.Kind == "single" {
		if p.Billing == "points" {
			return plan.Points > 0
		}
		return plan.Features["app.run"] > 0 || plan.OnlineSeconds > 0
	}
	return plan.Points > 0 || plan.OnlineSeconds > 0 || len(plan.Features) > 0
}

func (r *request) appPolicy(id int64) (Policy, error) {
	var p Policy
	err := r.tx.QueryRow(r, "SELECT policy FROM apps WHERE id=$1 FOR SHARE", id).Scan(&p)
	return p, err
}

func (r *request) incompatiblePlans(app int64, policy Policy) ([]int64, error) {
	rows, err := r.tx.Query(r, `SELECT id,kind,features,points,online_seconds
        FROM plans WHERE app_id=$1 AND enabled ORDER BY id`, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var p Plan
		if err = rows.Scan(&p.ID, &p.Kind, &p.Features, &p.Points, &p.OnlineSeconds); err != nil {
			return nil, err
		}
		if !policy.permitsPlan(p) {
			ids = append(ids, p.ID)
		}
	}
	return ids, rows.Err()
}

func previewBilling(r *request) (any, error) {
	var p Policy
	if err := r.bind(&p); err != nil {
		return nil, err
	}
	if !p.validModes() {
		return nil, invalid("请选择计费方式和时间卡类型")
	}
	app := r.target()
	current, err := r.appPolicy(app)
	if err != nil {
		return nil, err
	}
	if p.LoginMode == "" {
		p.LoginMode = current.LoginMode
	}
	if !p.validLoginMode() {
		return nil, invalid("登录方式无效")
	}
	ids, err := r.incompatiblePlans(app, p)
	if err != nil {
		return nil, err
	}
	return r.one(`WITH changes AS (
            SELECT kind, login_allowed($5,kind) AS resuming
            FROM (VALUES ('single'),('account'),('recharge')) methods(kind)
            WHERE login_allowed($4,kind) <> login_allowed($5,kind)
        ), affected AS (
            SELECT u.id,m.resuming FROM subjects u JOIN changes m ON m.kind=u.kind
            WHERE u.app_id=$1 AND NOT u.frozen AND NOT EXISTS (
                SELECT FROM redemptions d JOIN cards c ON c.id=d.card_id
                WHERE d.subject_id=u.id AND (c.revoked OR c.frozen))
        ), plan_counts AS (
            SELECT count(*) AS active_plans, count(*) FILTER(WHERE NOT m.resuming) AS affected_plans,
                count(*) FILTER(WHERE m.resuming AND p.id <> ALL(coalesce($2::bigint[],'{}'))) AS resumed_plans
            FROM plans p LEFT JOIN changes m ON m.kind=p.kind WHERE p.app_id=$1 AND p.enabled
        ), inventory AS (
            SELECT count(*) AS unused_cards,
                count(*) FILTER(WHERE NOT m.resuming AND NOT c.frozen) AS affected_cards,
                count(*) FILTER(WHERE m.resuming AND NOT c.frozen) AS resumed_cards
            FROM cards c JOIN batches t ON t.id=c.batch_id LEFT JOIN changes m ON m.kind=t.snapshot->>'kind'
            WHERE t.app_id=$1 AND c.status='new'
        ), balances AS (
            SELECT count(*) AS users,
                count(*) FILTER(WHERE b.expires_at>statement_timestamp()) AS calendar_users,
                count(*) FILTER(WHERE b.remaining_us>0) AS online_users,
                count(*) FILTER(WHERE u.points>0) AS point_users,
                count(*) FILTER(WHERE b.billing_mode='points' AND $3<>'points' AND u.points=0
                    AND b.remaining_us=0 AND coalesce(b.expires_at,statement_timestamp())<=statement_timestamp()) AS need_time
            FROM subjects u JOIN subject_balances b ON b.subject_id=u.id WHERE u.app_id=$1
        )
        SELECT balances.*,plan_counts.*,inventory.*,coalesce(cardinality($2::bigint[]),0) AS paused_plans,
            (SELECT count(*) FROM affected WHERE NOT resuming) AS affected_users,
            (SELECT count(*) FROM affected WHERE resuming) AS resumed_users,
            (SELECT count(*) FROM sessions s JOIN affected u ON u.id=s.subject_id
                WHERE NOT u.resuming AND s.revoked_at IS NULL AND s.valid_until>now()) AS affected_sessions
        FROM balances CROSS JOIN plan_counts CROSS JOIN inventory`, app, ids, p.Billing, current, p)
}

// The application write lock excludes login, heartbeat, sales and redemption.
// Settle on both edges of a free period so no charge can straddle the change.
func (r *request) changeBilling(app App, previous Policy, previousStatus string) error {
	restrictLogin := previous.LoginMode != app.Policy.LoginMode && app.Policy.LoginMode != "both"
	if restrictLogin || previous.metersTime(previousStatus) != app.Policy.metersTime(app.Status) {
		if _, err := r.tx.Exec(r, `SELECT id FROM subjects WHERE app_id=$1 AND online_us>0
            ORDER BY id FOR UPDATE`, app.ID); err != nil {
			return err
		}
		if restrictLogin {
			_, err := r.tx.Exec(r, `UPDATE sessions s SET revoked_at=clock_timestamp() FROM subjects u
			    WHERE s.subject_id=u.id AND s.app_id=$1 AND s.revoked_at IS NULL
			    AND NOT login_allowed($2,u.kind)`, app.ID, app.Policy)
			if err != nil {
				return err
			}
		}
		if err := r.settleUsage(0, app.ID); err != nil {
			return err
		}
	}
	if previous.Billing == app.Policy.Billing && previous.TimeCards == app.Policy.TimeCards {
		return nil
	}
	if previous.Billing == "points" && app.Policy.Billing != "points" {
		if _, err := r.tx.Exec(r, "UPDATE subjects SET pass_points=points WHERE app_id=$1 AND points>0", app.ID); err != nil {
			return err
		}
	}
	ids, err := r.incompatiblePlans(app.ID, app.Policy)
	if err != nil || len(ids) == 0 {
		return err
	}
	_, err = r.tx.Exec(r, "UPDATE plans SET enabled=false,updated_at=clock_timestamp() WHERE id=ANY($1)", ids)
	return err
}

// When a balance is reduced or paid operation resumes, shorten existing leases
// too. A later top-up must not pay for an old session that ran out of credit.
func (r *request) capLeases(subjectID, appID int64) error {
	_, err := r.tx.Exec(r, `WITH deadlines AS MATERIALIZED (
        SELECT b.subject_id, greatest(statement_timestamp(),b.expires_at)
            + b.remaining_us * interval '1 microsecond' AS cutoff
        FROM subject_balances b
        WHERE (b.subject_id=$1 OR b.app_id=$2)
          AND NOT b.free AND b.billing_mode<>'points' AND NOT b.points_pass
          AND EXISTS (SELECT FROM sessions s WHERE s.subject_id=b.subject_id
              AND s.revoked_at IS NULL AND s.valid_until>statement_timestamp())
    )
    UPDATE sessions s SET valid_until=d.cutoff FROM deadlines d
    WHERE s.subject_id=d.subject_id AND s.revoked_at IS NULL AND s.valid_until>d.cutoff`, subjectID, appID)
	return err
}

func (r *request) settleSubject(s subject) error {
	if !s.Metered {
		return nil
	}
	return r.settleUsage(s.ID, 0)
}

// Call only after locking the subject(s). The cursor, balance and ledger advance
// together, including when several server instances renew the same account.
func (r *request) settleUsage(subjectID, appID int64) error {
	_, err := r.tx.Exec(r, `WITH usage AS MATERIALIZED (
        SELECT u.id, u.online_us AS before_us, b.remaining_us
        FROM subjects u JOIN subject_balances b ON b.subject_id=u.id
        WHERE u.online_us>0 AND (u.id=$1 OR u.app_id=$2)
    ), changed AS (
        UPDATE subjects u SET online_us=m.remaining_us, meter_at=statement_timestamp()
        FROM usage m WHERE u.id=m.id AND ($2<>0 OR m.before_us>m.remaining_us)
        RETURNING u.id,m.remaining_us-m.before_us AS delta,u.online_us
    )
    INSERT INTO time_events(subject_id,kind,amount_us,balance_us,reason)
    SELECT id,'online',delta,online_us,'在线使用' FROM changed WHERE delta<0`, subjectID, appID)
	return err
}

// Flush abandoned sessions even when nobody reconnects. Other reads already
// project the same liability, so a delayed sweep cannot extend access.
func (r *request) settleAbandoned() error {
	rows, err := r.tx.Query(r, `SELECT u.id FROM subjects u JOIN apps a ON a.id=u.app_id
        LEFT JOIN grants g ON g.subject_id=u.id AND g.feature='app.run'
        WHERE u.online_us>0 AND a.status<>'free' AND a.policy->>'billing_mode'<>'points'
        AND EXISTS (SELECT FROM sessions s WHERE s.subject_id=u.id
            AND least(s.valid_until,s.revoked_at)>greatest(u.meter_at,g.expires_at)
            AND least(s.valid_until,s.revoked_at)<=statement_timestamp())
        AND NOT EXISTS (SELECT FROM sessions s WHERE s.subject_id=u.id
            AND s.revoked_at IS NULL AND s.valid_until>statement_timestamp())
        ORDER BY u.id LIMIT 200 FOR UPDATE OF u SKIP LOCKED`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = r.settleUsage(id, 0); err != nil {
			return err
		}
	}
	return nil
}

func (r *request) onlineTime(id, seconds int64, reason string) error {
	if seconds == 0 {
		return nil
	}
	if seconds < -maxSeconds || seconds > maxSeconds {
		return invalid("时长调整幅度无效")
	}
	var balance int64
	change := seconds * microsPerSecond
	// The API displays a partly used last second as one second. A debit of the
	// entire displayed balance clears exactly the underlying microseconds.
	if seconds < 0 {
		var available int64
		if err := r.tx.QueryRow(r, "SELECT online_us FROM subjects WHERE id=$1 FOR UPDATE", id).Scan(&available); err != nil {
			return err
		}
		if secondsLeft(available) == -seconds {
			change = -available
		}
	}
	err := r.tx.QueryRow(r, `UPDATE subjects SET online_us=online_us+$2,
        meter_at=CASE WHEN online_us=0 THEN statement_timestamp() ELSE meter_at END
        WHERE id=$1 AND online_us+$2 BETWEEN 0 AND $3 RETURNING online_us`, id, change, int64(maxSeconds)*microsPerSecond).Scan(&balance)
	if errors.Is(err, pgx.ErrNoRows) {
		return conflict("TIME_BALANCE", "可用在线时长不足或累计时长超过上限")
	}
	if err != nil {
		return err
	}
	_, err = r.tx.Exec(r, `INSERT INTO time_events(subject_id,kind,amount_us,balance_us,reason)
        VALUES($1,'online',$2,$3,$4)`, id, change, balance, reason)
	return err
}

func (r *request) logCalendar(id, change int64, reason string) error {
	_, err := r.tx.Exec(r, `INSERT INTO time_events(subject_id,kind,amount_us,balance_us,reason)
        SELECT subject_id,'calendar',$2,
        greatest(0,extract(epoch FROM expires_at-statement_timestamp())*1000000)::bigint,$3
        FROM grants WHERE subject_id=$1 AND feature='app.run'`, id, change, reason)
	return err
}

func (r *request) adjustCalendar(id, seconds int64, reason string) error {
	if seconds == 0 {
		return nil
	}
	if seconds < -maxSeconds || seconds > maxSeconds {
		return invalid("时长调整幅度无效")
	}
	if seconds > 0 {
		return r.extend(id, map[string]int64{"app.run": seconds}, reason)
	}
	remaining, err := r.calendarRemainingUS(id)
	if err != nil {
		return err
	}
	if secondsLeft(remaining) < -seconds {
		return conflict("TIME_BALANCE", "剩余自然时间不足")
	}
	_, err = r.tx.Exec(r, `UPDATE grants SET expires_at=greatest(statement_timestamp(),expires_at+make_interval(secs=>$2)),source=$3
        WHERE subject_id=$1 AND feature='app.run'`, id, seconds, reason)
	if err != nil {
		return err
	}
	return r.logCalendar(id, max(seconds*microsPerSecond, -remaining), reason)
}

func (r *request) calendarRemainingUS(id int64) (int64, error) {
	var remaining int64
	err := r.tx.QueryRow(r, `SELECT coalesce((SELECT greatest(0,extract(epoch FROM expires_at-statement_timestamp())*1000000)::bigint
        FROM grants WHERE subject_id=$1 AND feature='app.run'),0)`, id).Scan(&remaining)
	return remaining, err
}

func (r *request) creditBenefits(id int64, features map[string]int64, onlineSeconds, points int64, reason string) error {
	if err := r.extend(id, features, reason); err != nil {
		return err
	}
	if err := r.onlineTime(id, onlineSeconds, reason); err != nil {
		return err
	}
	_, err := r.points(id, points, reason)
	return err
}

func secondsLeft(us int64) int64 { return (us + microsPerSecond - 1) / microsPerSecond }
