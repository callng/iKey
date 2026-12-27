package platform

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

func createUser(r *request) (any, error) {
	var in struct {
		App      int64            `json:"app_id"`
		Username string           `json:"username"`
		Password string           `json:"password"`
		Features map[string]int64 `json:"features"`
		Points   int64            `json:"points"`
		Note     string           `json:"note"`
	}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if !validName(in.Username) || strings.HasPrefix(in.Username, "#") || in.Points < 0 || in.Points > maxAmount || !validFeatures(in.Features) || len(in.Note) > 500 {
		return nil, invalid("请检查账号、点数及授权信息")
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
	if err = r.extend(id, in.Features, "管理员开户"); err != nil {
		return nil, err
	}
	if _, err = r.points(id, in.Points, "管理员开户"); err != nil {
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
	return r.one(`SELECT id,username,frozen,note,kind,points,owner_id,app_id,created_at,
 (SELECT coalesce(jsonb_agg(g ORDER BY feature),'[]') FROM grants g WHERE subject_id=$1) AS grants,
 (SELECT coalesce(jsonb_agg(d ORDER BY bound_at),'[]') FROM devices d WHERE subject_id=$1) AS devices,
 (SELECT coalesce(jsonb_agg(recent),'[]') FROM (
    SELECT id,device,ip,version,created_at,last_seen,valid_until,revoked_at FROM sessions WHERE subject_id=$1 ORDER BY id DESC LIMIT 20) recent) AS sessions,
 (SELECT coalesce(jsonb_agg(recent),'[]') FROM (
    SELECT r.card_id,c.tail,b.snapshot->>'name' AS name,r.created_at FROM redemptions r JOIN cards c ON c.id=r.card_id
     JOIN batches b ON b.id=c.batch_id WHERE r.subject_id=$1 ORDER BY r.created_at DESC LIMIT 30) recent) AS redemptions,
 (SELECT coalesce(jsonb_agg(recent),'[]') FROM (
    SELECT amount,balance,reason,created_at FROM point_events WHERE subject_id=$1 ORDER BY id DESC LIMIT 30) recent) AS points_history,
 (SELECT coalesce(jsonb_agg(recent),'[]') FROM (
    SELECT action,details,created_at FROM audit WHERE subject_id=$1 ORDER BY id DESC LIMIT 30) recent) AS history
 FROM subjects WHERE id=$1`, s.ID)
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
	if in.Action == "points" {
		return r.opOnce(fmt.Sprint("points:", id), in, func() (any, error) { return nil, r.applyUser(id, in) })
	}
	return nil, r.applyUser(id, in)
}

func (r *request) applyUser(id int64, in userCommand) error {
	s, err := r.managedSubject(id)
	if err != nil {
		return err
	}
	if !r.actor.userAction(in.Action) {
		return forbidden
	}
	details := in.Reason
	var revoke bool
	switch in.Action {
	case "grant", "revoke":
		if !r.actor.can("grants") {
			return forbidden
		}
		if !featureRE.MatchString(in.Feature) {
			return invalid("功能标识格式有误")
		}
		details = in.Feature + " · " + details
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
			revoke = in.Feature == "app.run"
		}
	case "points":
		if !r.actor.can("grants") {
			return forbidden
		}
		if in.Amount == 0 || in.Amount > maxAmount || in.Amount < -maxAmount {
			return invalid("点数调整幅度无效")
		}
		_, err = r.points(id, in.Amount, in.Reason)
		details = fmt.Sprintf("%+d 点 · %s", in.Amount, details)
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
	return r.log("user."+in.Action, id, s.AppID, id, details)
}

func (a operator) userAction(action string) bool {
	switch action {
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
	return nil, r.log("session.kick", r.target(), s.AppID, s.ID, "结束指定会话")
}
