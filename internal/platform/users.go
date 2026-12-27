package platform

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

func createUser(r *request) (any, error) {
	var in struct {
		App           int64            `json:"app_id"`
		Username      string           `json:"username"`
		Password      string           `json:"password"`
		Features      map[string]int64 `json:"features"`
		OnlineSeconds int64            `json:"online_seconds"`
		Points        int64            `json:"points"`
		Note          string           `json:"note"`
	}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if !validName(in.Username) || strings.HasPrefix(in.Username, "#") || in.Points < 0 || in.Points > maxAmount || in.OnlineSeconds < 0 || in.OnlineSeconds > maxSeconds || !validFeatures(in.Features) || len(in.Note) > 500 {
		return nil, invalid("请检查账号、点数及授权信息")
	}
	policy, err := r.appPolicy(in.App)
	if err != nil {
		return nil, err
	}
	if err := policy.checkLogin("account"); err != nil {
		return nil, err
	}
	if !policy.permits(in.Features["app.run"], in.OnlineSeconds, in.Points) {
		return nil, invalid("初始权益与当前应用的计费方式不符")
	}
	hash, err := PasswordHash(in.Password)
	if err != nil {
		return nil, err
	}
	var id int64
	err = r.tx.QueryRow(r, `INSERT INTO subjects(app_id,username,password_hash,note) VALUES($1,$2,$3,$4) RETURNING id`, in.App, in.Username, hash, in.Note).Scan(&id)
	if err != nil {
		return nil, err
	}
	if err = r.creditBenefits(id, in.Features, in.OnlineSeconds, in.Points, "管理员开户"); err != nil {
		return nil, err
	}
	return object{"id": id}, r.log("user.create", id, in.App, id, in.Username)
}

func (r *request) managedSubject(id int64) (subject, error) {
	s, err := r.lockSubject(id)
	if err != nil {
		return s, err
	}
	if !r.actor.app(s.AppID) || !r.actor.owns(s.Owner) || !r.actor.can("users") {
		return s, forbidden
	}
	return s, nil
}

func userDetail(r *request) (any, error) {
	s, err := r.managedSubject(r.target())
	if err != nil {
		return nil, err
	}
	timeBefore, err := intParam(r.web.Query("time_before"), math.MaxInt64)
	if err != nil {
		return nil, err
	}
	pointBefore, err := intParam(r.web.Query("point_before"), math.MaxInt64)
	if err != nil {
		return nil, err
	}
	return r.one(`SELECT u.id,u.username,u.frozen,u.note,u.kind,u.points,u.owner_id,u.app_id,u.created_at,
 b.expires_at AS calendar_expires_at, (b.remaining_us+999999)/1000000 AS online_seconds,
 b.billing_mode,b.access_kind,a.policy->>'time_cards' AS time_cards,a.policy->>'login_mode' AS login_mode,
 (SELECT CASE WHEN c.revoked THEN 'void' WHEN c.frozen THEN 'frozen' ELSE 'used' END
    FROM redemptions d JOIN cards c ON c.id=d.card_id WHERE d.subject_id=u.id AND u.kind='single') AS card_status,
 (SELECT coalesce(jsonb_agg(g ORDER BY feature),'[]') FROM grants g WHERE subject_id=$1) AS grants,
 (SELECT coalesce(jsonb_agg(d ORDER BY bound_at),'[]') FROM devices d WHERE subject_id=$1) AS devices,
 (SELECT coalesce(jsonb_agg(recent),'[]') FROM (
    SELECT id,device,ip,version,created_at,last_seen,valid_until,revoked_at FROM sessions WHERE subject_id=$1 ORDER BY id DESC LIMIT 20) recent) AS sessions,
 (SELECT coalesce(jsonb_agg(recent),'[]') FROM (
    SELECT r.card_id,c.tail,b.snapshot->>'name' AS name,r.created_at,b.snapshot->'features' AS features,
    coalesce((b.snapshot->>'online_seconds')::bigint,0) AS online_seconds,(b.snapshot->>'points')::bigint AS points
    FROM redemptions r JOIN cards c ON c.id=r.card_id
    JOIN batches b ON b.id=c.batch_id WHERE r.subject_id=$1 ORDER BY r.created_at DESC LIMIT 30) recent) AS redemptions,
 (SELECT coalesce(jsonb_agg(recent),'[]') FROM (
    SELECT id,kind,amount_us/1000000.0 AS amount,balance_us/1000000.0 AS balance,reason,created_at
    FROM time_events WHERE subject_id=$1 AND id<$2 ORDER BY id DESC LIMIT 50) recent) AS time_history,
 (SELECT coalesce(jsonb_agg(recent),'[]') FROM (
    SELECT id,amount,balance,reason,created_at FROM point_events WHERE subject_id=$1 AND id<$3 ORDER BY id DESC LIMIT 50) recent) AS points_history,
 (SELECT coalesce(jsonb_agg(recent),'[]') FROM (
    SELECT action,details,created_at FROM audit WHERE subject_id=$1 ORDER BY id DESC LIMIT 30) recent) AS history
 FROM subjects u JOIN subject_access b ON b.subject_id=u.id JOIN apps a ON a.id=u.app_id WHERE u.id=$1`, s.ID, timeBefore, pointBefore)
}

type userCommand struct {
	Action   string     `json:"action"`
	Reason   string     `json:"reason"`
	Feature  string     `json:"feature"`
	Expires  *time.Time `json:"expires_at"`
	Amount   int64      `json:"amount"`
	Password string     `json:"password"`
	Agent    int64      `json:"agent_id"`
}

func changeUser(r *request) (any, error) {
	var in userCommand
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if !nonempty(in.Reason, 500) {
		return nil, invalid("请填写操作原因")
	}
	id := r.target()
	if in.Action == "points" || in.Action == "calendar_time" || in.Action == "online_time" {
		return r.opOnce(fmt.Sprint(in.Action, ":", id), in, func() (any, error) { return nil, r.applyUser(id, in) })
	}
	return nil, r.applyUser(id, in)
}

func (r *request) applyUser(id int64, in userCommand) error {
	if !r.actor.userAction(in.Action) {
		return forbidden
	}
	var policy Policy
	switch in.Action {
	case "points", "grant", "revoke", "calendar_time", "online_time", "unbind", "reset":
		err := r.tx.QueryRow(r, `SELECT a.policy FROM apps a JOIN subjects u ON u.app_id=a.id
			WHERE u.id=$1 FOR SHARE OF a`, id).Scan(&policy)
		if err != nil {
			return err
		}
	}
	s, err := r.managedSubject(id)
	if err != nil {
		return err
	}
	if in.Action == "unbind" || in.Action == "reset" {
		if err := policy.checkLogin(s.Kind); err != nil {
			return err
		}
	}
	if in.Feature == "app.run" || in.Action == "calendar_time" || in.Action == "online_time" {
		if err := r.settleSubject(s); err != nil {
			return err
		}
	}
	details := in.Reason
	var revoke, limitTime bool
	switch in.Action {
	case "grant", "revoke":
		if !featureRE.MatchString(in.Feature) {
			return invalid("功能标识格式有误")
		}
		details = in.Feature + " · " + details
		var before int64
		if in.Feature == "app.run" {
			if in.Action == "grant" && !policy.permits(1, 0, 0) {
				return invalid("当前应用未启用自然时间")
			}
			before, err = r.calendarRemainingUS(id)
			if err != nil {
				return err
			}
		}
		if in.Action == "grant" {
			if in.Expires == nil || !in.Expires.After(time.Now()) {
				return invalid("授权截止时间应晚于当前时间")
			}
			_, err = r.tx.Exec(r, `INSERT INTO grants(subject_id,feature,expires_at,source) VALUES($1,$2,$3,$4)
    ON CONFLICT(subject_id,feature) DO UPDATE SET expires_at=$3,source=$4,issued_at=clock_timestamp()`,
				id, in.Feature, in.Expires, in.Reason)
			details += " · " + in.Expires.Format(time.RFC3339)
		} else {
			_, err = r.tx.Exec(r, "UPDATE grants SET expires_at=clock_timestamp(),source=$3 WHERE subject_id=$1 AND feature=$2", id, in.Feature, in.Reason)
		}
		if err == nil && in.Feature == "app.run" {
			after, readErr := r.calendarRemainingUS(id)
			if readErr != nil {
				return readErr
			}
			err = r.logCalendar(id, after-before, in.Reason)
			limitTime = after < before
		}
	case "online_time", "calendar_time":
		if in.Amount == 0 || in.Amount < -maxSeconds || in.Amount > maxSeconds {
			return invalid("请填写有效的增减秒数")
		}
		if in.Action == "online_time" {
			if in.Amount > 0 && !policy.permits(0, 1, 0) {
				return invalid("当前应用未启用在线时长")
			}
			err = r.onlineTime(id, in.Amount, in.Reason)
		} else {
			if in.Amount > 0 && !policy.permits(1, 0, 0) {
				return invalid("当前应用未启用自然时间")
			}
			err = r.adjustCalendar(id, in.Amount, in.Reason)
		}
		details = fmt.Sprintf("%+d 秒 · %s", in.Amount, in.Reason)
		limitTime = in.Amount < 0
	case "points":
		if in.Amount == 0 || in.Amount > maxAmount || in.Amount < -maxAmount {
			return invalid("点数调整幅度无效")
		}
		if in.Amount > 0 && !policy.permits(0, 0, 1) {
			return invalid("当前应用未启用点数")
		}
		_, err = r.points(id, in.Amount, in.Reason)
		details = fmt.Sprintf("%+d 点 · %s", in.Amount, details)
		limitTime = in.Amount < 0
	case "freeze", "unfreeze":
		revoke = in.Action == "freeze"
		_, err = r.tx.Exec(r, "UPDATE subjects SET frozen=$1 WHERE id=$2", revoke, id)
	case "kick":
		revoke = true
	case "unbind":
		err = r.releaseDevices(id)
	case "note":
		_, err = r.tx.Exec(r, "UPDATE subjects SET note=$1 WHERE id=$2", in.Reason, id)
	case "reset":
		if !r.actor.Admin || s.Kind != "account" {
			return forbidden
		}
		hash, hashErr := PasswordHash(in.Password)
		if hashErr != nil {
			return hashErr
		}
		_, err = r.tx.Exec(r, "UPDATE subjects SET password_hash=$1 WHERE id=$2", hash, id)
		revoke = true
	case "transfer":
		if !r.actor.Admin {
			return forbidden
		}
		if in.Agent != 0 {
			apps, err := r.agentApps(in.Agent)
			if err != nil {
				return err
			}
			if !slices.Contains(apps, s.AppID) {
				return invalid("接收代理已冻结或未获该应用授权")
			}
		}
		_, err = r.tx.Exec(r, "UPDATE subjects SET owner_id=$1 WHERE id=$2", optional(in.Agent), id)
		details = fmt.Sprintf("%d → %d · %s", s.Owner, in.Agent, details)
	default:
		return invalid("用户操作无效")
	}
	if err != nil {
		return err
	}
	if revoke {
		if err = r.q.RevokeSessions(r, id); err != nil {
			return err
		}
	}
	if revoke || in.Action == "unbind" {
		if err := r.settleSubject(s); err != nil {
			return err
		}
	}
	if limitTime {
		if err := r.capLeases(id, 0); err != nil {
			return err
		}
	}
	return r.log("user."+in.Action, id, s.AppID, id, details)
}

func (a operator) userAction(action string) bool {
	switch action {
	case "grant", "revoke", "online_time", "calendar_time", "points":
		return a.can("grants")
	case "freeze", "unfreeze":
		return a.can("freeze")
	case "kick", "unbind":
		return a.can(action)
	}
	return true
}

func kick(r *request) (any, error) {
	if !r.actor.can("kick") {
		return nil, forbidden
	}
	var subjectID int64
	if err := r.tx.QueryRow(r, "SELECT subject_id FROM sessions WHERE id=$1", r.target()).Scan(&subjectID); err != nil {
		return nil, err
	}
	s, err := r.managedSubject(subjectID)
	if err != nil {
		return nil, err
	}
	if _, err = r.tx.Exec(r, "UPDATE sessions SET revoked_at=clock_timestamp() WHERE id=$1 AND revoked_at IS NULL", r.target()); err != nil {
		return nil, err
	}
	if err := r.settleSubject(s); err != nil {
		return nil, err
	}
	return nil, r.log("session.kick", r.target(), s.AppID, s.ID, "结束指定会话")
}
