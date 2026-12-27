package platform

import (
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Every listing, selection snapshot and CSV row uses the same relation and scope.
type relation struct {
	columns string
	from    string
	id      string
	date    string
	app     string
	owner   string
	search  string
	status  string
	where   []string
	args    []any
	sort    map[string]string
}

func (q *relation) param(v any) string {
	q.args = append(q.args, v)
	return "$" + strconv.Itoa(len(q.args))
}

func (q *relation) filter(expr string) { q.where = append(q.where, expr) }
func (q *relation) source() string {
	source := " FROM " + q.from
	if len(q.where) > 0 {
		source += " WHERE " + strings.Join(q.where, " AND ")
	}
	return source
}

func intParam(raw string, fallback int64) (int64, error) {
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, invalid("编号或页码无效")
	}
	return n, nil
}

const online = `EXISTS(SELECT FROM sessions active WHERE active.subject_id=u.id AND active.revoked_at IS NULL AND active.valid_until>now())`
const agentCols = `o.id,o.username,o.parent_id,o.disabled,o.balance,o.scope,o.permissions,o.rate_bp,o.note,o.created_at,o.share_margin,o.opening_fee,o.opening_bonus,o.transfer_bp,o.child_rate_bp,
 (SELECT username FROM operators WHERE id=o.parent_id) AS parent_name,
 ARRAY(SELECT app_id FROM agent_apps WHERE agent_id=o.id) AS apps,
 (SELECT coalesce(jsonb_agg(to_jsonb(p)-'agent_id'),'[]') FROM agent_prices p WHERE p.agent_id=o.id) AS prices`

func (r *request) relation(resource string) (relation, error) {
	q := relation{sort: map[string]string{}}
	var permission string
	switch resource {
	case "apps":
		permission = "login"
		q.columns = "a.id,a.code,a.name,a.status,a.created_at"
		if r.actor.Admin {
			q.columns += ",a.policy"
		}
		q.from = "apps a"
		q.id, q.date, q.app, q.search, q.status = "a.id", "a.created_at", "a.id", "a.name||' '||a.code", "a.status"
		q.sort["name"] = "a.name"
	case "plans":
		permission = "issue"
		q.columns = `p.id,coalesce(p.app_id,0) AS app_id,a.name AS app_name,p.name,p.kind,p.prefix,p.features,p.points,
   p.price,p.wallet_value,p.enabled,p.updated_at`
		q.from = "plans p LEFT JOIN apps a ON a.id=p.app_id"
		q.id, q.date, q.app, q.search, q.status = "p.id", "p.updated_at", "p.app_id", "p.name", "p.kind"
		if !r.actor.Admin {
			actor := q.param(r.actor.ID)
			parent := q.param(r.actor.ParentID)
			q.from += " LEFT JOIN agent_prices ap ON ap.plan_id=p.id AND ap.agent_id=" + actor
			q.filter("p.enabled AND NOT coalesce(ap.disabled,false)")
			q.filter("NOT EXISTS(SELECT FROM agent_prices up WHERE up.plan_id=p.id AND up.agent_id=" + parent + " AND up.disabled)")
			q.columns += ",coalesce(ap.price,greatest(1,(p.price*(SELECT rate_bp FROM operators WHERE id=" + actor + ")+5000)/10000)) AS cost"
		}
		q.sort["price"] = "p.price"
	case "users":
		permission = "users"
		q.columns = `u.id,u.app_id,a.name AS app_name,u.username,u.kind,u.owner_id,o.username AS owner,u.frozen,u.points,u.note,
   u.created_at,g.expires_at,` + online + ` AS online,
   ARRAY(SELECT device FROM devices WHERE subject_id=u.id) AS devices`
		q.from = `subjects u JOIN apps a ON u.app_id=a.id LEFT JOIN operators o ON o.id=u.owner_id
    LEFT JOIN grants g ON g.subject_id=u.id AND g.feature='app.run'`
		q.id, q.date, q.app, q.owner, q.search = "u.id", "u.created_at", "u.app_id", "u.owner_id", "u.username||' '||u.note"
		q.sort["expires_at"], q.sort["points"], q.sort["username"] = "g.expires_at", "u.points", "u.username"
	case "sessions":
		permission = "users"
		q.columns = `s.id,s.app_id,a.name AS app_name,s.subject_id,u.username,s.ip,s.device,s.version,s.created_at,s.last_seen,s.valid_until`
		q.from = "sessions s JOIN subjects u ON s.subject_id=u.id JOIN apps a ON s.app_id=a.id"
		q.filter("s.revoked_at IS NULL AND s.valid_until>now()")
		q.id, q.date, q.app, q.owner, q.search = "s.id", "s.created_at", "s.app_id", "u.owner_id", "u.username||' '||s.device||' '||s.ip"
		q.sort["last_seen"] = "s.last_seen"
	case "agents":
		permission = "agents"
		q.columns = agentCols
		q.from = "operators o"
		q.filter("NOT o.admin")
		if !r.actor.Admin {
			q.filter("o.parent_id=" + q.param(r.actor.ID))
		}
		q.id, q.date, q.search = "o.id", "o.created_at", "o.username||' '||o.note"
		q.sort["balance"] = "o.balance"
	case "ledger":
		permission = "login"
		q.columns = `l.id,l.agent_id,o.username,l.kind,l.ref,l.counterparty,l.reason,l.amount,l.balance,l.batch_id,l.created_at,l.reversed_id,
   (SELECT x.id FROM ledger x WHERE x.reversed_id=l.id) AS reversed_by`
		q.from = "ledger l JOIN operators o ON l.agent_id=o.id"
		q.id, q.date, q.owner, q.search, q.status = "l.id", "l.created_at", "l.agent_id", "o.username||' '||l.ref||' '||l.reason", "l.kind"
		q.sort["amount"] = "l.amount"
	case "batches":
		permission = "issue"
		q.columns = `b.id,b.issuer_id,o.username AS issuer,b.app_id,a.name AS app_name,b.snapshot->>'name' AS name,b.snapshot->>'kind' AS kind,
   b.quantity,b.unit_price,b.total,b.note,b.created_at,b.download_until,b.reversed_at,
   (SELECT count(*) FROM cards c WHERE c.batch_id=b.id AND c.status='used') AS used,
   (SELECT count(*) FROM cards c WHERE c.batch_id=b.id AND c.status='void') AS void_count`
		q.from = "batches b JOIN operators o ON o.id=b.issuer_id LEFT JOIN apps a ON a.id=b.app_id"
		q.id, q.date, q.app, q.owner, q.search, q.status = "b.id", "b.created_at", "b.app_id", "b.issuer_id", "b.note||' '||(b.snapshot->>'name')||' '||o.username", "b.snapshot->>'kind'"
		q.sort["total"] = "b.total"
	case "cards", "redemptions":
		permission = "issue"
		q.columns = `c.id,c.batch_id,c.tail,c.status,c.created_at,c.replaced_from,c.void_reason,b.issuer_id,o.username AS issuer,
    b.snapshot->>'name' AS name,b.snapshot->>'kind' AS kind,b.app_id,a.name AS app_name,b.unit_price,d.created_at AS used_at`
		q.from = `cards c JOIN batches b ON b.id=c.batch_id JOIN operators o ON o.id=b.issuer_id
   LEFT JOIN apps a ON a.id=b.app_id LEFT JOIN redemptions d ON d.card_id=c.id`
		if r.actor.Admin {
			q.columns += ",coalesce(u.username,w.username) AS recipient,d.subject_id"
			q.from += " LEFT JOIN subjects u ON u.id=d.subject_id LEFT JOIN operators w ON w.id=d.agent_id"
		}
		q.id, q.date, q.app, q.owner, q.search, q.status = "c.id", "c.created_at", "b.app_id", "b.issuer_id", "c.tail||' '||(b.snapshot->>'name')||' '||o.username", "c.status"
		if resource == "redemptions" {
			q.filter("c.status='used'")
			q.date = "d.created_at"
			q.status = "b.snapshot->>'kind'"
		}
	case "audit":
		permission = "audit"
		q.columns = "l.id,l.operator_id,o.username,l.action,l.target,l.details,l.result,l.ip,l.request_id,l.app_id,l.subject_id,l.created_at"
		q.from = "audit l LEFT JOIN operators o ON o.id=l.operator_id"
		q.id, q.date, q.owner, q.search, q.status = "l.id", "l.created_at", "l.operator_id", "l.target||' '||l.action||' '||l.request_id||' '||l.details", "l.action"
		if !r.actor.Admin {
			q.filter("(l.app_id IS NULL OR l.app_id=ANY(" + q.param(r.actor.Apps) + "))")
		}
	case "denylist":
		permission = "admin"
		q.columns = "d.id,d.app_id,a.name AS app_name,d.kind,d.value,d.reason,d.expires_at,d.created_at"
		q.from = "denylist d JOIN apps a ON a.id=d.app_id"
		q.id, q.date, q.app, q.search, q.status = "d.id", "d.created_at", "d.app_id", "d.value||' '||d.reason", "d.kind"
	case "jobs":
		permission = "login"
		q.columns = "j.id,j.action,j.resource,j.total,j.done,j.failed,j.created_at,j.finished_at"
		q.from = "jobs j"
		q.filter("j.operator_id=" + q.param(r.actor.ID))
		q.id, q.date, q.search = "j.id", "j.created_at", "j.resource||' '||j.action"
	default:
		return q, missing
	}
	if !r.actor.can(permission) {
		return q, forbidden
	}
	if !r.actor.Admin {
		if q.app != "" {
			q.filter(q.app + "=ANY(" + q.param(r.actor.Apps) + ")")
		}
		if q.owner != "" {
			q.filter(q.owner + "=ANY(" + q.param(r.actor.Visible) + ")")
		}
	}
	return q, nil
}

func (r *request) scopeIDs(id int64, tree bool) ([]int64, error) {
	if id == 0 {
		return nil, nil
	}
	if !r.actor.owns(id) {
		return nil, forbidden
	}
	if !tree {
		return []int64{id}, nil
	}
	var ids []int64
	err := r.tx.QueryRow(r, `WITH RECURSIVE branch AS (
 SELECT id FROM operators WHERE id=$1 UNION ALL SELECT o.id FROM operators o JOIN branch ON o.parent_id=branch.id
 ) SELECT ARRAY(SELECT id FROM branch)`, id).Scan(&ids)
	return ids, err
}

func (r *request) selectRows(resource string, values url.Values) (relation, error) {
	q, err := r.relation(resource)
	if err != nil {
		return q, err
	}
	ids := map[string]string{"app_id": q.app, "id": q.id}
	switch resource {
	case "agents":
		ids["parent_id"] = "coalesce(o.parent_id,0)"
	case "cards", "redemptions":
		ids["batch_id"] = "c.batch_id"
		ids["plan_id"] = "b.plan_id"
	case "batches":
		ids["plan_id"] = "b.plan_id"
	case "audit":
		ids["app_id"] = "l.app_id"
		ids["subject_id"] = "l.subject_id"
	case "sessions":
		ids["subject_id"] = "s.subject_id"
	case "ledger":
		ids["batch_id"] = "l.batch_id"
	case "users":
		if query := values.Get("device"); query != "" {
			q.filter("EXISTS(SELECT FROM devices WHERE subject_id=u.id AND device=" + q.param(query) + ")")
		}
		if name := values.Get("name"); name != "" {
			q.filter("u.username=" + q.param(name))
		}
		switch values.Get("status") {
		case "online":
			q.filter(online)
		case "offline":
			q.filter("NOT " + online)
		case "frozen":
			q.filter("u.frozen")
		case "valid":
			q.filter("g.expires_at>now()")
		case "expired":
			q.filter("(g.expires_at IS NULL OR g.expires_at<=now())")
		case "long_term":
			q.filter("g.expires_at>now()+interval '7 days'")
		case "expiring":
			q.filter("g.expires_at>now() AND g.expires_at<=now()+interval '7 days'")
		case "":
		default:
			return q, invalid("状态无效")
		}
	}
	for key, column := range ids {
		if raw := values.Get(key); raw != "" && column != "" {
			n, err := intParam(raw, 0)
			if err != nil {
				return q, err
			}
			q.filter(column + "=" + q.param(n))
		}
	}
	if q.owner != "" && values.Get("agent_id") != "" {
		id, err := intParam(values.Get("agent_id"), 0)
		if err != nil {
			return q, err
		}
		ids, err := r.scopeIDs(id, values.Get("tree") == "1")
		if err != nil {
			return q, err
		}
		if id != 0 {
			q.filter(q.owner + "=ANY(" + q.param(ids) + ")")
		}
	}
	if term := strings.TrimSpace(values.Get("q")); term != "" {
		if len(term) > 160 {
			return q, invalid("关键字过长")
		}
		term = strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(term)
		q.filter("(" + q.search + ") ILIKE " + q.param("%"+term+"%"))
	}
	if status := values.Get("status"); q.status != "" && status != "" {
		q.filter(q.status + "=" + q.param(status))
	}
	if kind := values.Get("kind"); kind != "" && resource == "cards" {
		q.filter("b.snapshot->>'kind'=" + q.param(kind))
	}
	if resource == "plans" && values.Get("enabled") == "1" {
		q.filter("p.enabled")
	}
	times := map[string]string{"from": q.date + ">=", "to": q.date + "<"}
	if resource == "users" {
		times["expiry_from"] = "g.expires_at>="
		times["expiry_to"] = "g.expires_at<"
	}
	for key, comparison := range times {
		if raw := values.Get(key); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return q, invalid("时间格式无效")
			}
			q.filter(comparison + q.param(t))
		}
	}
	return q, nil
}

func listing(r *request) (any, error) {
	values := r.web.Request.URL.Query()
	res := r.web.Param("resource")
	q, err := r.selectRows(res, values)
	if err != nil {
		return nil, err
	}
	page, err := intParam(values.Get("page"), 1)
	if err != nil || page < 1 || page > math.MaxInt32 {
		return nil, invalid("页码超出范围")
	}
	size, err := intParam(values.Get("size"), 20)
	if err != nil || size < 1 || size > 200 {
		return nil, invalid("每页 1 到 200 条")
	}
	sort := q.id
	if field := values.Get("sort"); field != "" && field != "id" {
		if field == "created_at" {
			sort = q.date
		} else {
			sort = q.sort[field]
		}
		if sort == "" {
			return nil, invalid("排序字段无效")
		}
	}
	order := " DESC"
	if values.Get("order") == "asc" {
		order = " ASC"
	}
	var total int64
	err = r.tx.QueryRow(r, "SELECT count(*)"+q.source(), q.args...).Scan(&total)
	if err != nil {
		return nil, err
	}
	if before := values.Get("before"); before != "" {
		id, err := intParam(before, 0)
		if err != nil || sort != q.id || order != " DESC" {
			return nil, invalid("请使用编号倒序游标")
		}
		q.filter(q.id + "<" + q.param(id))
		page = 1
	}
	query := "SELECT " + q.columns + q.source() + " ORDER BY " + sort + order + " NULLS LAST," + q.id + order
	query += " LIMIT " + q.param(size) + " OFFSET " + q.param(size*(page-1))
	items, err := r.rows(query, q.args...)
	if err != nil {
		return nil, err
	}
	return object{"items": items, "total": total, "page": page, "size": size}, nil
}
