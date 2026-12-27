package platform

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ikey/internal/store"
)

const sessionCookie = "ikey_console"

var agentPermissions = []string{"issue", "cards", "users", "grants", "freeze", "unbind", "kick", "agents", "funds", "reports", "audit"}
var adminAssignedPermissions = []string{"card_freeze", "card_delete", "card_void_active"}

type operator struct {
	store.GetOperatorRow
	Apps    []int64 `json:"apps"`
	Visible []int64 `json:"-"`
}

func (a operator) can(permission string) bool {
	if permission == "card_access" {
		return a.can("issue") || a.can("cards") || a.can("card_freeze") || a.can("card_delete") || a.can("card_void_active")
	}
	return a.Admin || permission == "login" || slices.Contains(a.Permissions, permission)
}

func (a operator) app(id int64) bool  { return a.Admin || slices.Contains(a.Apps, id) }
func (a operator) owns(id int64) bool { return a.Admin || slices.Contains(a.Visible, id) }
func validName(value string) bool {
	return nonempty(value, 80) && strings.TrimSpace(value) == value && !strings.ContainsAny(value, "\t\n\r")
}

func CreateAdmin(ctx context.Context, pool *pgxpool.Pool, user, password string) error {
	if !validName(user) {
		return invalid("管理员用户名不合法")
	}
	hash, err := PasswordHash(password)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, "INSERT INTO operators(username,password_hash,admin) VALUES($1,$2,true)", user, hash)
	return err
}

// A service assignment and a login use the same current application grants.
func (r *request) agentApps(id int64) ([]int64, error) {
	var apps []int64
	err := r.tx.QueryRow(r, `WITH RECURSIVE ancestors AS (
   SELECT id,parent_id FROM operators WHERE id=$1 AND NOT admin AND NOT disabled
   UNION ALL SELECT p.id,p.parent_id FROM operators p JOIN ancestors a ON p.id=a.parent_id
  ) SELECT ARRAY(SELECT app_id FROM agent_apps WHERE agent_id IN (SELECT id FROM ancestors)
    GROUP BY app_id HAVING count(*)=(SELECT count(*) FROM ancestors))`, id).Scan(&apps)
	return apps, err
}

func (r *request) loadOperator(id int64) error {
	actor, err := r.q.GetOperator(r, id)
	if errors.Is(err, pgx.ErrNoRows) || actor.Disabled {
		return unauthorized
	}
	if err != nil {
		return err
	}
	r.actor = operator{GetOperatorRow: actor, Apps: []int64{}, Visible: []int64{id}}
	if actor.Admin {
		return nil
	}

	r.actor.Apps, err = r.agentApps(id)
	if err != nil {
		return err
	}
	if actor.Scope != "self" {
		err = r.tx.QueryRow(r, `WITH RECURSIVE branches AS (
    SELECT id,0 AS depth FROM operators WHERE id=$1
    UNION ALL SELECT o.id,b.depth+1 FROM operators o JOIN branches b ON b.id=o.parent_id
    WHERE $2 OR b.depth=0
   ) SELECT ARRAY(SELECT id FROM branches)`, id, actor.Scope == "tree").Scan(&r.actor.Visible)
	}
	return err
}

func (r *request) authorize(permission string) error {
	value, err := r.web.Cookie(sessionCookie)
	if err != nil || value == "" {
		return unauthorized
	}
	sess, err := r.q.ConsoleSession(r, digest(value))
	if errors.Is(err, pgx.ErrNoRows) {
		return unauthorized
	}
	if err != nil {
		return err
	}
	if r.web.Request.Method != http.MethodGet && subtle.ConstantTimeCompare([]byte(r.web.GetHeader("X-CSRF-Token")), []byte(sess.Csrf)) != 1 {
		return forbidden
	}
	r.web.Set("csrf", sess.Csrf)
	if err := r.loadOperator(sess.OperatorID); err != nil {
		return err
	}
	if !r.actor.can(permission) {
		return forbidden
	}
	return nil
}

func consoleLogin(r *request) (any, error) {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := r.bind(&input); err != nil {
		return nil, err
	}
	if !r.allow("console:" + r.ip) {
		return nil, limited
	}
	row, err := r.q.OperatorByName(r, input.Username)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, credentials
	}
	if err != nil {
		return nil, err
	}
	if !matches(row.PasswordHash, input.Password) {
		return nil, credentials
	}
	if err = r.loadOperator(row.ID); err != nil {
		return nil, err
	}
	token, csrf := randomCode(32), randomCode(24)
	tag, err := r.tx.Exec(r, `INSERT INTO console_sessions(token_hash,operator_id,csrf,valid_until)
   SELECT $1,id,$2,now()+interval '12 hours' FROM operators WHERE id=$3 AND password_hash=$4 AND NOT disabled FOR SHARE`,
		digest(token), csrf, row.ID, row.PasswordHash)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, credentials
	}
	r.web.SetSameSite(http.SameSiteStrictMode)
	r.web.SetCookie(sessionCookie, token, 43200, "/api/console/", "", r.secure, true)
	r.web.Set("csrf", csrf)
	if err = r.log("console.login", row.ID, 0, 0, "登录后台"); err != nil {
		return nil, err
	}
	return me(r)
}

func me(r *request) (any, error) {
	var bulletin string
	if err := r.tx.QueryRow(r, "SELECT body FROM agent_bulletin").Scan(&bulletin); err != nil {
		return nil, err
	}
	return object{"actor": r.actor, "csrf": r.web.GetString("csrf"), "bulletin": bulletin}, nil
}

func consoleLogout(r *request) (any, error) {
	cookie, _ := r.web.Cookie(sessionCookie)
	_, err := r.tx.Exec(r, "DELETE FROM console_sessions WHERE token_hash=$1", digest(cookie))
	r.web.SetCookie(sessionCookie, "", -1, "/api/console/", "", r.secure, true)
	return nil, err
}

func consolePassword(r *request) (any, error) {
	var in struct {
		Old      string `json:"old"`
		Password string `json:"password"`
	}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	var stored string
	if err := r.tx.QueryRow(r, "SELECT password_hash FROM operators WHERE id=$1 FOR UPDATE", r.actor.ID).Scan(&stored); err != nil {
		return nil, err
	}
	if !matches(stored, in.Old) {
		return nil, credentials
	}
	hash, err := PasswordHash(in.Password)
	if err != nil {
		return nil, err
	}
	if _, err = r.tx.Exec(r, "UPDATE operators SET password_hash=$1 WHERE id=$2", hash, r.actor.ID); err != nil {
		return nil, err
	}
	if _, err = r.tx.Exec(r, "DELETE FROM console_sessions WHERE operator_id=$1", r.actor.ID); err != nil {
		return nil, err
	}
	return nil, r.log("console.password", r.actor.ID, 0, 0, "修改密码并退出全部会话")
}
