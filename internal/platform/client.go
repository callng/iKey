package platform

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"ikey/internal/store"
)

type identity struct {
	App      string `json:"app_id"`
	Username string `json:"username"`
	Password string `json:"password"`
	Card     string `json:"card"`
	Device   string `json:"device"`
	Version  string `json:"version"`
}

type subject struct {
	ID     int64
	AppID  int64
	Owner  int64
	Name   string
	Kind   string
	Frozen bool
	Points int64
}

func (s subject) key() string { return "subject:" + strconv.FormatInt(s.ID, 10) }

func (r *request) lockSubject(id int64) (subject, error) {
	var s subject
	err := r.tx.QueryRow(r, `SELECT id,app_id,coalesce(owner_id,0),username,kind,frozen,points
  FROM subjects WHERE id=$1 FOR UPDATE`, id).Scan(&s.ID, &s.AppID, &s.Owner, &s.Name, &s.Kind, &s.Frozen, &s.Points)
	return s, err
}

func (r *request) identify(in identity, allowActivation bool) (App, subject, error) {
	var s subject
	if !codeRE.MatchString(in.App) || len(in.Version) > 80 || len(in.Username) > 80 || len(in.Card) > 100 {
		return App{}, s, invalid("登录信息超出范围")
	}
	if !r.allow("auth:" + r.ip + ":" + in.App + ":" + in.Username) {
		return App{}, s, limited
	}
	a, err := r.application(in.App)
	if err != nil {
		return a, s, err
	}
	if err = r.allowed(a, in.Device, in.Version); err != nil {
		return a, s, err
	}
	var id int64
	if in.Card != "" {
		if in.Username != "" || in.Password != "" {
			return a, s, invalid("请使用一种登录方式")
		}
		id, err = r.single(a, in.Card, allowActivation)
		if err != nil {
			return a, s, err
		}
	} else {
		var hash string
		err = r.tx.QueryRow(r, `SELECT id,password_hash FROM subjects WHERE app_id=$1 AND username=$2 AND kind='account'`, a.ID, in.Username).Scan(&id, &hash)
		if errors.Is(err, pgx.ErrNoRows) {
			return a, s, credentials
		}
		if err != nil {
			return a, s, err
		}
		if !matches(hash, in.Password) {
			return a, s, credentials
		}
		// Recheck the hash under lock in case a password reset raced with verification.
		err = r.tx.QueryRow(r, "SELECT id FROM subjects WHERE id=$1 AND password_hash=$2 FOR UPDATE", id, hash).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return a, s, credentials
		}
		if err != nil {
			return a, s, err
		}
	}
	s, err = r.lockSubject(id)
	if err == nil && s.Frozen {
		return a, s, denied("FROZEN", "账号已冻结")
	}
	return a, s, err
}

func (r *request) extend(id int64, features map[string]int64, source string) error {
	for code, seconds := range features {
		if seconds == 0 {
			continue
		}
		if err := r.q.ExtendFeature(r, store.ExtendFeatureParams{SubjectID: id, Feature: code, Duration: seconds, Source: source}); err != nil {
			return err
		}
	}
	return nil
}

func (r *request) points(id, amount int64, reason string) (int64, error) {
	balance, err := r.q.ChangePoints(r, store.ChangePointsParams{ID: id, Delta: amount})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, conflict("POINTS_INSUFFICIENT", "可用点数不足")
	}
	if err != nil {
		return 0, err
	}
	if amount != 0 {
		_, err = r.tx.Exec(r, "INSERT INTO point_events(subject_id,amount,balance,reason) VALUES($1,$2,$3,$4)", id, amount, balance, reason)
	}
	return balance, err
}

func register(r *request) (any, error) {
	var in identity
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if !r.allow("register:" + r.ip) {
		return nil, limited
	}
	if !validName(in.Username) || strings.HasPrefix(in.Username, "#") {
		return nil, invalid("用户名不合法")
	}
	a, err := r.application(in.App)
	if err != nil {
		return nil, err
	}
	p := a.Policy
	if !p.Register {
		return nil, denied("REGISTRATION_CLOSED", "自助注册已关闭")
	}
	if err = r.allowed(a, in.Device, in.Version); err != nil {
		return nil, err
	}
	if p.RegLimit > 0 {
		if _, err = r.tx.Exec(r, "SELECT pg_advisory_xact_lock(hashtextextended($1,7))", a.Code+":"+in.Device); err != nil {
			return nil, err
		}
		var count int
		err = r.tx.QueryRow(r, `SELECT count(*) FROM subjects WHERE app_id=$1 AND registered_device=$2
   AND created_at>now()-make_interval(hours=>$3)`, a.ID, in.Device, p.RegHours).Scan(&count)
		if err != nil {
			return nil, err
		}
		if count >= p.RegLimit {
			return nil, denied("REGISTRATION_LIMIT", "设备注册次数已达上限")
		}
	}
	hash, err := PasswordHash(in.Password)
	if err != nil {
		return nil, err
	}
	var id int64
	err = r.tx.QueryRow(r, `INSERT INTO subjects(app_id,username,password_hash,registered_device,registered_ip)
  VALUES($1,$2,$3,$4,$5) RETURNING id`, a.ID, in.Username, hash, in.Device, r.ip).Scan(&id)
	if err != nil {
		return nil, err
	}
	if err = r.extend(id, map[string]int64{"app.run": p.GiftSeconds}, "注册赠送"); err != nil {
		return nil, err
	}
	if _, err = r.points(id, p.GiftPoints, "注册赠送"); err != nil {
		return nil, err
	}
	return object{"id": id, "points": p.GiftPoints, "gift_seconds": p.GiftSeconds}, r.log("account.register", id, a.ID, id, "自助注册")
}

func trial(r *request) (any, error) {
	var in identity
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	a, s, err := r.identify(in, false)
	if err != nil {
		return nil, err
	}
	if s.Kind != "account" || a.Policy.TrialSeconds <= 0 || a.Status != "normal" {
		return nil, denied("TRIAL_DISABLED", "当前无法试用")
	}
	tag, err := r.tx.Exec(r, `UPDATE subjects SET trial_at=now() WHERE id=$1 AND
   (trial_at IS NULL OR trial_at+make_interval(hours=>$2)<=now())
   AND NOT EXISTS(SELECT FROM grants WHERE subject_id=$1 AND feature='app.run' AND expires_at>now())`, s.ID, a.Policy.TrialHours)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, conflict("TRIAL_UNAVAILABLE", "当前仍有有效授权或处于试用间隔内")
	}
	if err = r.extend(s.ID, map[string]int64{"app.run": a.Policy.TrialSeconds}, "试用"); err != nil {
		return nil, err
	}
	return object{"seconds": a.Policy.TrialSeconds}, r.log("account.trial", s.ID, a.ID, s.ID, "领取试用")
}

func (r *request) bindDevice(a App, s subject, device string) error {
	if a.Policy.Devices == 0 {
		return nil
	}
	var count int
	var found bool
	err := r.tx.QueryRow(r, `SELECT count(*),coalesce(bool_or(device=$2),false)
  FROM (SELECT device FROM devices WHERE subject_id=$1 ORDER BY bound_at,device LIMIT $3) active`,
		s.ID, device, a.Policy.Devices).Scan(&count, &found)
	if err != nil || found {
		return err
	}
	if count >= a.Policy.Devices {
		return denied("DEVICE_LIMIT", "已达绑定设备数量上限")
	}
	_, err = r.tx.Exec(r, "INSERT INTO devices(subject_id,device) VALUES($1,$2)", s.ID, device)
	return err
}

func (r *request) releaseDevices(id int64) error {
	if _, err := r.tx.Exec(r, "DELETE FROM devices WHERE subject_id=$1", id); err != nil {
		return err
	}
	return r.q.RevokeSessions(r, id)
}

func unbind(r *request) (any, error) {
	var in identity
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	a, s, err := r.identify(in, false)
	if err != nil {
		return nil, err
	}
	p := a.Policy
	if !p.Unbind {
		return nil, denied("UNBIND_DISABLED", "自助解绑已关闭")
	}
	return r.once(s.key(), "unbind", in.Device, func() (any, error) {
		var bound bool
		if err := r.tx.QueryRow(r, "SELECT EXISTS(SELECT FROM devices WHERE subject_id=$1)", s.ID).Scan(&bound); err != nil {
			return nil, err
		}
		if !bound {
			return nil, invalid("没有已绑定的设备")
		}
		if p.UnbindSeconds > 0 {
			tag, err := r.tx.Exec(r, `UPDATE grants SET expires_at=expires_at-make_interval(secs=>$2)
    WHERE subject_id=$1 AND feature='app.run' AND expires_at>now()+make_interval(secs=>$2)`, s.ID, p.UnbindSeconds)
			if err != nil {
				return nil, err
			}
			if tag.RowsAffected() == 0 {
				return nil, invalid("剩余授权时长不足")
			}
		}
		if _, err := r.points(s.ID, -p.UnbindPoints, "自助解绑"); err != nil {
			return nil, err
		}
		if err := r.releaseDevices(s.ID); err != nil {
			return nil, err
		}
		return object{"seconds": p.UnbindSeconds, "points": p.UnbindPoints}, r.log("account.unbind", s.ID, a.ID, s.ID, "解除全部绑定")
	})
}

func accountPassword(r *request) (any, error) {
	var in struct {
		identity
		NewPassword string `json:"new_password"`
	}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	a, s, err := r.identify(in.identity, false)
	if err != nil {
		return nil, err
	}
	if s.Kind != "account" {
		return nil, invalid("仅账号可修改密码")
	}
	hash, err := PasswordHash(in.NewPassword)
	if err != nil {
		return nil, err
	}
	if _, err = r.tx.Exec(r, "UPDATE subjects SET password_hash=$2 WHERE id=$1", s.ID, hash); err != nil {
		return nil, err
	}
	if err = r.q.RevokeSessions(r, s.ID); err != nil {
		return nil, err
	}
	return nil, r.log("account.password", s.ID, a.ID, s.ID, "更新密码并退出")
}

type permissionSet struct {
	App        string               `json:"app_id"`
	Username   string               `json:"username"`
	ServerTime time.Time            `json:"server_time"`
	Until      time.Time            `json:"valid_until"`
	Features   map[string]time.Time `json:"features"`
	Points     int64                `json:"points"`
	Heartbeat  int                  `json:"heartbeat"`
	Token      string               `json:"token,omitempty"`
}

func (r *request) permissionSet(a App, s subject) (permissionSet, error) {
	p := permissionSet{App: a.Code, Username: s.Name, Points: s.Points, Heartbeat: a.Policy.Heart}
	err := r.tx.QueryRow(r, `SELECT clock_timestamp(),coalesce(jsonb_object_agg(feature,expires_at),'{}')
   FROM grants WHERE subject_id=$1 AND expires_at>clock_timestamp()`, s.ID).Scan(&p.ServerTime, &p.Features)
	if err != nil {
		return p, err
	}
	p.Until = p.ServerTime.Add(time.Duration(a.Policy.Lease) * time.Second)
	if a.Status == "free" {
		p.Features["app.run"] = p.Until
	}
	end := p.Features["app.run"]
	if !end.After(p.ServerTime) {
		return p, denied("LICENSE_EXPIRED", "启动授权已到期，请先续费")
	}
	if end.Before(p.Until) {
		p.Until = end
	}
	return p, nil
}

func clientLogin(r *request) (any, error) {
	var in identity
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	a, s, err := r.identify(in, true)
	if err != nil {
		return nil, err
	}
	if err = r.bindDevice(a, s, in.Device); err != nil {
		return nil, err
	}
	rows, err := r.tx.Query(r, `SELECT id FROM sessions WHERE subject_id=$1 AND revoked_at IS NULL
  AND valid_until>clock_timestamp() ORDER BY id`, s.ID)
	if err != nil {
		return nil, err
	}
	active, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	if len(active) >= a.Policy.Sessions {
		if !a.Policy.Replace {
			return nil, conflict("SESSION_LIMIT", "已达到在线会话上限")
		}
		discard := active[:len(active)-a.Policy.Sessions+1]
		if _, err = r.tx.Exec(r, "UPDATE sessions SET revoked_at=clock_timestamp() WHERE id=ANY($1)", discard); err != nil {
			return nil, err
		}
	}
	p, err := r.permissionSet(a, s)
	if err != nil {
		return nil, err
	}
	p.Token = randomCode(32)
	var id int64
	err = r.tx.QueryRow(r, `INSERT INTO sessions(subject_id,app_id,token_hash,device,ip,version,valid_until)
   VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, s.ID, a.ID, digest(p.Token), in.Device, r.ip, in.Version, p.Until).Scan(&id)
	if err != nil {
		return nil, err
	}
	return p, r.log("session.login", id, a.ID, s.ID, "客户端登录")
}

type liveSession struct {
	id      int64
	account subject
	app     App
	grants  permissionSet
}

var expired = &fault{401, "SESSION_REVOKED", "会话已失效，请重新登录"}

func (r *request) live() (liveSession, error) {
	var l liveSession
	raw, ok := strings.CutPrefix(r.web.GetHeader("Authorization"), "Bearer ")
	if !ok || len(raw) != 52 {
		return l, expired
	}
	var userID int64
	var code, device, clientVersion string
	err := r.tx.QueryRow(r, `SELECT s.id,s.subject_id,a.code,s.device,s.version FROM sessions s
   JOIN apps a ON a.id=s.app_id WHERE token_hash=$1 AND revoked_at IS NULL AND valid_until>clock_timestamp()`, digest(raw)).
		Scan(&l.id, &userID, &code, &device, &clientVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, expired
	}
	if err != nil {
		return l, err
	}
	l.app, err = r.application(code)
	if err != nil {
		return l, err
	}
	if err = r.allowed(l.app, device, clientVersion); err != nil {
		return l, err
	}
	l.account, err = r.lockSubject(userID)
	if err != nil {
		return l, err
	}
	if l.account.Frozen {
		return l, denied("FROZEN", "账号已冻结")
	}
	var until time.Time
	err = r.tx.QueryRow(r, "SELECT valid_until FROM sessions WHERE id=$1 AND revoked_at IS NULL AND valid_until>clock_timestamp() FOR UPDATE", l.id).Scan(&until)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, expired
	}
	if err != nil {
		return l, err
	}
	l.grants, err = r.permissionSet(l.app, l.account)
	if err != nil {
		return l, err
	}
	if !until.After(l.grants.ServerTime) {
		return l, expired
	}
	return l, nil
}

func heartbeat(r *request) (any, error) {
	l, err := r.live()
	if err != nil {
		return nil, err
	}
	_, err = r.tx.Exec(r, "UPDATE sessions SET valid_until=$2,last_seen=clock_timestamp(),ip=$3 WHERE id=$1", l.id, l.grants.Until, r.ip)
	return l.grants, err
}

func clientLogout(r *request) (any, error) {
	token, ok := strings.CutPrefix(r.web.GetHeader("Authorization"), "Bearer ")
	if !ok {
		return nil, expired
	}
	_, err := r.tx.Exec(r, "UPDATE sessions SET revoked_at=clock_timestamp() WHERE token_hash=$1 AND revoked_at IS NULL", digest(token))
	return nil, err
}

func checkFeature(r *request) (any, error) {
	l, err := r.live()
	if err != nil {
		return nil, err
	}
	code := r.web.Param("code")
	end := l.grants.Features[code]
	if !end.After(l.grants.ServerTime) {
		return nil, denied("FEATURE_DENIED", "没有当前功能的有效授权")
	}
	return object{"code": code, "expires_at": end, "allowed": true}, nil
}

func pointDebit(r *request) (any, error) {
	var in struct {
		Feature string `json:"feature"`
	}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	l, err := r.live()
	if err != nil {
		return nil, err
	}
	s := l.account
	return r.once(s.key(), "charge", in, func() (any, error) {
		cost := l.app.Policy.Costs[in.Feature]
		if cost <= 0 || !l.grants.Features[in.Feature].After(l.grants.ServerTime) {
			return nil, denied("FEATURE_DENIED", "当前功能未获授权或未配置计费")
		}
		balance, err := r.points(s.ID, -cost, in.Feature)
		if err != nil {
			return nil, err
		}
		return object{"points": balance, "cost": cost}, r.log("account.debit", in.Feature, s.AppID, s.ID, fmt.Sprintf("消费 %d 点", cost))
	})
}

func clientData(r *request) (any, error) {
	l, err := r.live()
	if err != nil {
		return nil, err
	}
	id := l.account.ID
	if r.web.Request.Method == "PUT" {
		var in struct {
			Data string `json:"data"`
		}
		if err = r.bind(&in); err != nil {
			return nil, err
		}
		if len(in.Data) > 32768 {
			return nil, invalid("数据上限 32 KiB")
		}
		_, err = r.tx.Exec(r, "UPDATE subjects SET user_data=$2 WHERE id=$1", id, in.Data)
		return nil, err
	}
	return r.one("SELECT user_data AS data,points FROM subjects WHERE id=$1", id)
}
