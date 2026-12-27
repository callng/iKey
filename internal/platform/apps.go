package platform

import (
	"net/netip"
	"regexp"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"ikey/internal/store"
)

type Policy struct {
	Version       string           `json:"version"`
	Force         bool             `json:"force_update"`
	URL           string           `json:"update_url"`
	Notice        string           `json:"notice"`
	Data          string           `json:"data"`
	Heart         int              `json:"heartbeat"`
	Lease         int              `json:"lease"`
	Sessions      int              `json:"sessions"`
	Replace       bool             `json:"replace"`
	Devices       int              `json:"devices"`
	Unbind        bool             `json:"unbind"`
	UnbindPoints  int64            `json:"unbind_points"`
	UnbindSeconds int64            `json:"unbind_seconds"`
	Register      bool             `json:"register"`
	RegLimit      int              `json:"reg_limit"`
	RegHours      int              `json:"reg_hours"`
	GiftSeconds   int64            `json:"gift_seconds"`
	GiftPoints    int64            `json:"gift_points"`
	TrialSeconds  int64            `json:"trial_seconds"`
	TrialHours    int              `json:"trial_hours"`
	Costs         map[string]int64 `json:"costs"`
}

type App struct {
	ID     int64  `json:"id"`
	Code   string `json:"code"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Policy Policy `json:"policy"`
}

func defaultPolicy() Policy {
	return Policy{Version: "1.0.0", Heart: 60, Lease: 180, Sessions: 1, Replace: true, Unbind: true, RegLimit: 3, RegHours: 24, TrialHours: 24, Costs: map[string]int64{}}
}

var (
	codeRE    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$`)
	featureRE = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,63}$`)
)

const maxSeconds = 3153600000
const maxAmount = 10000000000

func validFeatures(values map[string]int64) bool {
	if len(values) > 64 {
		return false
	}
	for code, value := range values {
		if !featureRE.MatchString(code) || value < 1 || value > maxSeconds {
			return false
		}
	}
	return true
}

func version(v string) string { return "v" + strings.TrimPrefix(v, "v") }
func (p Policy) valid() bool {
	return semver.IsValid(version(p.Version)) && len(p.Version) < 80 && len(p.Notice) <= 10000 && len(p.Data) <= 32000 &&
		(p.URL == "" || strings.HasPrefix(p.URL, "https://") || strings.HasPrefix(p.URL, "http://")) &&
		p.Heart >= 5 && p.Heart <= 3600 && p.Lease >= p.Heart*2 && p.Lease <= 86400 && p.Sessions > 0 && p.Sessions <= 100 &&
		p.Devices >= 0 && p.Devices <= 100 && p.RegLimit >= 0 && p.RegLimit <= 1000 && p.RegHours > 0 && p.RegHours <= 87600 &&
		p.UnbindPoints >= 0 && p.UnbindPoints <= maxAmount && p.UnbindSeconds >= 0 && p.UnbindSeconds <= maxSeconds &&
		p.GiftSeconds >= 0 && p.GiftSeconds <= maxSeconds && p.GiftPoints >= 0 && p.GiftPoints <= maxAmount &&
		p.TrialSeconds >= 0 && p.TrialSeconds <= maxSeconds && p.TrialHours >= 1 && p.TrialHours <= 87600 && validFeatures(p.Costs)
}

func saveApp(r *request) (any, error) {
	app := App{Status: "normal", Policy: defaultPolicy()}
	if err := r.bind(&app); err != nil {
		return nil, err
	}
	if app.Policy.Costs == nil {
		app.Policy.Costs = map[string]int64{}
	}
	if !validName(app.Name) || !codeRE.MatchString(app.Code) || !app.Policy.valid() {
		return nil, invalid("检查名称、应用编号、版本及策略，许可时长至少为心跳间隔的两倍")
	}
	if app.Status != "normal" && app.Status != "free" && app.Status != "stopped" {
		return nil, invalid("运营状态有误")
	}
	var err error
	if r.web.Request.Method == "POST" {
		err = r.tx.QueryRow(r, "INSERT INTO apps(code,name,status,policy) VALUES($1,$2,$3,$4) RETURNING id", app.Code, app.Name, app.Status, app.Policy).Scan(&app.ID)
	} else {
		app.ID = r.target()
		var previous Policy
		err = r.tx.QueryRow(r, "SELECT policy FROM apps WHERE id=$1 AND code=$2 FOR UPDATE", app.ID, app.Code).Scan(&previous)
		if err != nil {
			return nil, err
		}
		_, err = r.tx.Exec(r, "UPDATE apps SET name=$1,status=$2,policy=$3 WHERE id=$4", app.Name, app.Status, app.Policy, app.ID)
		if err == nil {
			err = r.applySessionLimits(app, previous)
		}
	}
	if err != nil {
		return nil, err
	}
	return app, r.log("app.save", app.ID, app.ID, 0, app.Name+" · "+app.Status)
}

// Login and heartbeat hold a shared lock on the application. Apply tighter
// limits under its write lock so existing sessions follow the new policy too.
func (r *request) applySessionLimits(app App, previous Policy) error {
	if app.Status == "stopped" {
		_, err := r.tx.Exec(r, "UPDATE sessions SET revoked_at=clock_timestamp() WHERE app_id=$1 AND revoked_at IS NULL", app.ID)
		return err
	}
	p := app.Policy
	if p.Devices > 0 && (previous.Devices == 0 || p.Devices < previous.Devices) {
		// Preserve binding history. The oldest bindings have priority until unbound.
		_, err := r.tx.Exec(r, `UPDATE sessions s SET revoked_at=clock_timestamp()
   WHERE s.app_id=$1 AND s.revoked_at IS NULL AND s.valid_until>now()
     AND s.device NOT IN (SELECT device FROM devices WHERE subject_id=s.subject_id
                          ORDER BY bound_at,device LIMIT $2)`, app.ID, p.Devices)
		if err != nil {
			return err
		}
	}
	if p.Sessions >= previous.Sessions {
		return nil
	}
	_, err := r.tx.Exec(r, `WITH ranked AS (
   SELECT id, row_number() OVER (PARTITION BY subject_id ORDER BY CASE WHEN $3 THEN -id ELSE id END) AS position
   FROM sessions WHERE app_id=$1 AND revoked_at IS NULL AND valid_until>now()
  ) UPDATE sessions SET revoked_at=clock_timestamp()
   WHERE id IN (SELECT id FROM ranked WHERE position>$2) AND revoked_at IS NULL`, app.ID, p.Sessions, p.Replace)
	return err
}

func (r *request) application(code string) (App, error) {
	var a App
	err := r.tx.QueryRow(r, "SELECT id,code,name,status,policy FROM apps WHERE code=$1 FOR SHARE", code).Scan(&a.ID, &a.Code, &a.Name, &a.Status, &a.Policy)
	return a, err
}

func config(r *request) (any, error) {
	a, err := r.application(r.web.Param("app_id"))
	if err != nil {
		return nil, err
	}
	p := a.Policy
	return object{"app_id": a.Code, "name": a.Name, "status": a.Status, "notice": p.Notice,
		"version": p.Version, "force_update": p.Force, "update_url": p.URL, "register": p.Register, "unbind": p.Unbind,
		"trial_seconds": p.TrialSeconds, "data": p.Data, "costs": p.Costs}, nil
}

func (r *request) allowed(a App, device, v string) error {
	if a.Status == "stopped" {
		return denied("APP_DISABLED", "该应用已停止运营")
	}
	if !nonempty(device, 200) {
		return invalid("请提供设备标识")
	}
	if a.Policy.Force && (!semver.IsValid(version(v)) || semver.Compare(version(v), version(a.Policy.Version)) < 0) {
		return denied("UPGRADE_REQUIRED", "需要更新应用版本")
	}
	blocked, err := r.q.IsDenied(r, store.IsDeniedParams{AppID: a.ID, Device: device, Ip: r.ip})
	if err != nil {
		return err
	}
	if blocked {
		return denied("ACCESS_DENIED", "当前设备或网络受限")
	}
	return nil
}

func denyAdd(r *request) (any, error) {
	var in struct {
		App     int64      `json:"app_id"`
		Kind    string     `json:"kind"`
		Value   string     `json:"value"`
		Reason  string     `json:"reason"`
		Expires *time.Time `json:"expires_at"`
	}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if !nonempty(in.Value, 200) || !nonempty(in.Reason, 500) {
		return nil, invalid("请填写限制对象和原因")
	}
	if in.Kind == "ip" {
		addr, err := netip.ParseAddr(in.Value)
		if err != nil {
			return nil, invalid("IP 地址格式有误")
		}
		in.Value = addr.Unmap().String()
	} else if in.Kind != "device" {
		return nil, invalid("限制类型有误")
	}
	if in.Expires != nil && in.Expires.Before(time.Now()) {
		return nil, invalid("截止时间需晚于当前时间")
	}
	var id int64
	err := r.tx.QueryRow(r, `INSERT INTO denylist(app_id,kind,value,reason,expires_at) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(app_id,kind,value) DO UPDATE SET reason=$4,expires_at=$5 RETURNING id`, in.App, in.Kind, in.Value, in.Reason, in.Expires).Scan(&id)
	if err != nil {
		return nil, err
	}
	_, err = r.tx.Exec(r, `UPDATE sessions SET revoked_at=clock_timestamp() WHERE app_id=$1 AND revoked_at IS NULL
 AND (($2='ip' AND ip=$3) OR ($2='device' AND device=$3))`, in.App, in.Kind, in.Value)
	if err != nil {
		return nil, err
	}
	return object{"id": id}, r.log("deny.add", id, in.App, 0, in.Reason)
}

func denyRemove(r *request) (any, error) {
	var app int64
	err := r.tx.QueryRow(r, "DELETE FROM denylist WHERE id=$1 RETURNING app_id", r.target()).Scan(&app)
	if err != nil {
		return nil, err
	}
	return nil, r.log("deny.remove", r.target(), app, 0, "解除限制")
}
