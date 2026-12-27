package platform

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type Plan struct {
	ID          int64            `json:"id"`
	App         int64            `json:"app_id"`
	Name        string           `json:"name"`
	Kind        string           `json:"kind"`
	Prefix      string           `json:"prefix"`
	Features    map[string]int64 `json:"features"`
	Points      int64            `json:"points"`
	Price       int64            `json:"price"`
	WalletValue int64            `json:"wallet_value"`
	Enabled     bool             `json:"enabled"`
}

func savePlan(r *request) (any, error) {
	p := Plan{Enabled: true, Features: map[string]int64{}}
	if err := r.bind(&p); err != nil {
		return nil, err
	}
	if !validName(p.Name) || p.Price < 0 || p.Price > maxAmount || p.Points < 0 || p.Points > maxAmount || p.Features == nil || !validFeatures(p.Features) {
		return nil, invalid("卡类名称、金额、点数或功能时长错误")
	}
	p.Prefix = strings.ToUpper(p.Prefix)
	if len(p.Prefix) > 12 || strings.Trim(p.Prefix, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-") != "" {
		return nil, invalid("前缀限 12 位字母、数字或短横线")
	}
	if p.Kind == "wallet" {
		if p.WalletValue <= 0 || p.WalletValue > maxAmount || p.App != 0 || p.Points != 0 || len(p.Features) > 0 {
			return nil, invalid("代理充值卡需指定钱包面额")
		}
	} else {
		if p.App == 0 || p.Price == 0 || p.WalletValue != 0 || p.Kind != "recharge" && p.Kind != "single" {
			return nil, invalid("请选择应用、用途和价格")
		}
		if p.Kind == "single" && p.Features["app.run"] == 0 {
			return nil, invalid("单卡需要启动时长")
		}
		if p.Points == 0 && len(p.Features) == 0 {
			return nil, invalid("至少配置一种权益")
		}
	}
	var err error
	if r.web.Request.Method == "POST" {
		err = r.tx.QueryRow(r, `INSERT INTO plans(app_id,name,kind,prefix,features,points,price,wallet_value,enabled)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, optional(p.App), p.Name, p.Kind, p.Prefix, p.Features, p.Points, p.Price, p.WalletValue, p.Enabled).Scan(&p.ID)
	} else {
		p.ID = r.target()
		err = r.tx.QueryRow(r, `UPDATE plans SET name=$2,prefix=$3,features=$4,points=$5,price=$6,wallet_value=$7,enabled=$8,updated_at=clock_timestamp()
  WHERE id=$1 AND kind=$9 AND coalesce(app_id,0)=$10 RETURNING id`, p.ID, p.Name, p.Prefix, p.Features, p.Points, p.Price, p.WalletValue, p.Enabled, p.Kind, p.App).Scan(&p.ID)
	}
	if err != nil {
		return nil, err
	}
	return p, r.log("plan.save", p.ID, p.App, 0, p.Name)
}

type orderInput struct {
	PlanID   int64  `json:"plan_id"`
	Quantity int    `json:"quantity"`
	Version  string `json:"version"`
	Note     string `json:"note"`
}

type quotation struct {
	Plan      Plan   `json:"plan"`
	Version   string `json:"version"`
	Unit      int64  `json:"unit_price"`
	Total     int64  `json:"total"`
	Balance   int64  `json:"balance"`
	Remaining int64  `json:"remaining"`
	parent    int64
	margin    int64
}

func (r *request) agentPrice(id int64, p Plan) (int64, error) {
	var price int64
	var disabled bool
	err := r.tx.QueryRow(r, `SELECT coalesce(ap.price, greatest(1,($3::bigint*o.rate_bp+5000)/10000)),coalesce(ap.disabled,false)
  FROM operators o LEFT JOIN agent_prices ap ON ap.agent_id=o.id AND ap.plan_id=$2 WHERE o.id=$1`, id, p.ID, p.Price).Scan(&price, &disabled)
	if err != nil {
		return 0, err
	}
	if disabled {
		return 0, denied("PLAN_DISABLED", "当前代理未获此卡类授权")
	}
	return price, nil
}

func (r *request) price(in orderInput) (quotation, error) {
	var quote quotation
	if in.Quantity < 1 || in.Quantity > 1000 || len(in.Note) > 500 {
		return quote, invalid("每单 1 到 1000 张，备注最多 500 字节")
	}
	p := &quote.Plan
	var updated time.Time
	err := r.tx.QueryRow(r, `SELECT id,coalesce(app_id,0),name,kind,prefix,features,points,price,wallet_value,enabled,updated_at
  FROM plans WHERE id=$1 FOR SHARE`, in.PlanID).Scan(&p.ID, &p.App, &p.Name, &p.Kind, &p.Prefix, &p.Features, &p.Points, &p.Price, &p.WalletValue, &p.Enabled, &updated)
	if err != nil {
		return quote, err
	}
	if !p.Enabled || !r.actor.app(p.App) {
		return quote, forbidden
	}
	if !r.actor.Admin {
		if p.Kind == "wallet" {
			return quote, forbidden
		}
		parent := r.actor.ParentID
		if err = r.lockWallets(parent, r.actor.ID); err != nil {
			return quote, err
		}
		if err = r.loadOperator(r.actor.ID); err != nil {
			return quote, err
		}
		if !r.actor.can("issue") || !r.actor.app(p.App) {
			return quote, forbidden
		}
		quote.Balance = r.actor.Balance
		quote.Unit, err = r.agentPrice(r.actor.ID, *p)
		if err != nil {
			return quote, err
		}
		if parent != 0 {
			cost, err := r.agentPrice(parent, *p)
			if err != nil {
				return quote, err
			}
			upper, err := r.q.GetOperator(r, parent)
			if err != nil {
				return quote, err
			}
			if quote.Unit < cost {
				return quote, conflict("PRICE_BELOW_COST", "下级进价低于上级进价，请联系平台调价")
			}
			if upper.ShareMargin && !upper.Disabled {
				quote.parent = parent
				quote.margin = (quote.Unit - cost) * int64(in.Quantity)
			}
		}
	}
	quote.Total = quote.Unit * int64(in.Quantity)
	quote.Remaining = quote.Balance - quote.Total
	version := fmt.Sprintf("%d/%d/%d/%d/%d/%d", p.ID, updated.UnixMicro(), quote.Unit, quote.margin, in.Quantity, r.actor.ID)
	quote.Version = hex.EncodeToString(digest(version))
	return quote, nil
}

func quoteCards(r *request) (any, error) {
	var in orderInput
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	return r.price(in)
}

func issueCards(r *request) (any, error) {
	var in orderInput
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	return r.opOnce("issue", in, func() (any, error) {
		q, err := r.price(in)
		if err != nil {
			return nil, err
		}
		if in.Version != q.Version {
			return nil, conflict("PRICE_CHANGED", "报价已更新，请重新确认")
		}
		return r.makeBatch(q, in.Quantity, in.Note, 0)
	})
}

func (r *request) makeBatch(q quotation, count int, note string, replace int64) (any, error) {
	p := q.Plan
	var batch int64
	var until time.Time
	err := r.tx.QueryRow(r, `INSERT INTO batches(issuer_id,app_id,plan_id,snapshot,quantity,unit_price,total,parent_id,margin,note,download_until)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,now()+interval '24 hours') RETURNING id,download_until`,
		r.actor.ID, optional(p.App), p.ID, p, count, q.Unit, q.Total, optional(q.parent), q.margin, note).Scan(&batch, &until)
	if err != nil {
		return nil, err
	}
	ref := fmt.Sprint("B", batch)
	if q.Total != 0 {
		if _, err = r.move(movement{agent: r.actor.ID, amount: -q.Total, kind: "issue", other: q.parent, ref: ref, reason: p.Name, batch: batch}); err != nil {
			return nil, err
		}
	}
	if q.margin > 0 {
		if _, err = r.move(movement{agent: q.parent, amount: q.margin, kind: "margin", other: r.actor.ID, ref: ref, reason: p.Name, batch: batch}); err != nil {
			return nil, err
		}
	}
	codes := make([]string, count)
	rows := make([][]any, count)
	for i := range codes {
		code := p.Prefix + randomCode(16)
		codes[i] = code
		rows[i] = []any{batch, digest(code), code[len(code)-6:], optional(replace)}
	}
	_, err = r.tx.CopyFrom(r, pgx.Identifier{"cards"}, []string{"batch_id", "code_hash", "tail", "replaced_from"}, pgx.CopyFromRows(rows))
	if err != nil {
		return nil, err
	}
	encrypted := r.cipher.Seal(nil, nil, []byte(strings.Join(codes, "\r\n")+"\r\n"), []byte(ref))
	if _, err = r.tx.Exec(r, "UPDATE batches SET delivery=$1 WHERE id=$2", encrypted, batch); err != nil {
		return nil, err
	}
	return object{"batch_id": batch, "quantity": count, "total": q.Total, "download_until": until},
		r.log("batch.issue", batch, p.App, 0, fmt.Sprintf("%s × %d，扣款 %d 分", p.Name, count, q.Total))
}

func downloadBatch(r *request) (any, error) {
	var encrypted []byte
	var issuer, app int64
	id := r.target()
	err := r.tx.QueryRow(r, `SELECT delivery,issuer_id,coalesce(app_id,0) FROM batches
 WHERE id=$1 AND download_until>clock_timestamp() AND delivery IS NOT NULL`, id).Scan(&encrypted, &issuer, &app)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, bad("DELIVERY_EXPIRED", "批次不存在或已超过 24 小时交付期")
	}
	if err != nil {
		return nil, err
	}
	if !r.actor.Admin && (issuer != r.actor.ID || !r.actor.app(app)) {
		return nil, forbidden
	}
	data, err := r.cipher.Open(nil, nil, encrypted, []byte(fmt.Sprint("B", id)))
	if err != nil {
		return nil, err
	}
	return download{fmt.Sprintf("ikey-batch-%d.txt", id), data}, r.log("batch.download", id, app, 0, "下载卡密")
}

type cardInfo struct {
	id     int64
	issuer int64
	batch  int64
	tail   string
	status string
	plan   Plan
	admin  bool
	issued time.Time
}

func (r *request) lookupCard(value, kind string, app int64) (cardInfo, error) {
	var card cardInfo
	hash := digest(strings.ToUpper(strings.TrimSpace(value)))
	err := r.tx.QueryRow(r, `SELECT c.id,c.batch_id,c.status,c.tail,b.issuer_id,b.snapshot,o.admin,c.created_at
 FROM cards c JOIN batches b ON b.id=c.batch_id JOIN operators o ON o.id=b.issuer_id
 WHERE c.code_hash=$1 AND coalesce(b.app_id,0)=$2 AND b.snapshot->>'kind'=$3 FOR UPDATE OF c`, hash, app, kind).
		Scan(&card.id, &card.batch, &card.status, &card.tail, &card.issuer, &card.plan, &card.admin, &card.issued)
	if errors.Is(err, pgx.ErrNoRows) {
		return card, bad("CARD_INVALID", "卡密或用途有误")
	}
	if err != nil {
		return card, err
	}
	if card.status == "void" {
		return card, denied("CARD_VOID", "卡密已作废")
	}
	return card, nil
}

func (r *request) use(card cardInfo, subject, agent int64) error {
	n, err := r.q.SettleCard(r, card.id)
	if err != nil {
		return err
	}
	if n != 1 {
		return conflict("CARD_USED", "卡密已使用")
	}
	_, err = r.tx.Exec(r, "INSERT INTO redemptions(card_id,subject_id,agent_id) VALUES($1,$2,$3)", card.id, optional(subject), optional(agent))
	return err
}

func (r *request) creditCard(c cardInfo, id int64) error {
	if err := r.use(c, id, 0); err != nil {
		return err
	}
	source := fmt.Sprintf("卡 #%d · %s", c.id, c.plan.Name)
	if err := r.extend(id, c.plan.Features, source); err != nil {
		return err
	}
	if _, err := r.points(id, c.plan.Points, source); err != nil {
		return err
	}
	if !c.admin {
		if _, err := r.tx.Exec(r, "UPDATE subjects SET owner_id=$1 WHERE id=$2 AND owner_id IS NULL", c.issuer, id); err != nil {
			return err
		}
	}
	return r.log("card."+c.plan.Kind, c.id, c.plan.App, id, source)
}

func (r *request) single(a App, code string, activate bool) (int64, error) {
	c, err := r.lookupCard(code, "single", a.ID)
	if err != nil {
		return 0, err
	}
	var id int64
	if c.status == "used" {
		err = r.tx.QueryRow(r, "SELECT subject_id FROM redemptions WHERE card_id=$1", c.id).Scan(&id)
		return id, err
	}
	if !activate {
		return 0, bad("NOT_ACTIVATED", "请先登录激活单卡")
	}
	name := fmt.Sprintf("#%d-%s", c.id, c.tail)
	err = r.tx.QueryRow(r, "INSERT INTO subjects(app_id,kind,username,registered_ip) VALUES($1,'single',$2,$3) RETURNING id", a.ID, name, r.ip).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, r.creditCard(c, id)
}

func previewRedemption(r *request) (any, error) {
	var in struct {
		App     string `json:"app_id"`
		Code    string `json:"code"`
		Device  string `json:"device"`
		Version string `json:"version"`
	}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if !r.allow("preview:" + r.ip) {
		return nil, limited
	}
	if !codeRE.MatchString(in.App) || !nonempty(in.Code, 100) || len(in.Version) > 80 {
		return nil, invalid("请检查应用编号、卡密和版本")
	}
	a, err := r.application(in.App)
	if err != nil {
		return nil, err
	}
	if err = r.allowed(a, in.Device, in.Version); err != nil {
		return nil, err
	}
	card, err := r.lookupCard(in.Code, "recharge", a.ID)
	if err != nil {
		return nil, err
	}
	return object{
		"name": card.plan.Name, "tail": card.tail, "status": card.status,
		"features": card.plan.Features, "points": card.plan.Points, "created_at": card.issued,
	}, nil
}

func redeem(r *request) (any, error) {
	var in struct {
		identity
		Code string `json:"code"`
	}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if in.Card != "" {
		return nil, invalid("请使用账号和密码兑换")
	}
	a, s, err := r.identify(in.identity, false)
	if err != nil {
		return nil, err
	}
	return r.once(s.key(), "redeem", digest(strings.TrimSpace(in.Code)), func() (any, error) {
		card, err := r.lookupCard(in.Code, "recharge", a.ID)
		if err != nil {
			return nil, err
		}
		if err = r.creditCard(card, s.ID); err != nil {
			return nil, err
		}
		return r.one(`SELECT points,(SELECT coalesce(jsonb_object_agg(feature,expires_at),'{}') FROM grants WHERE subject_id=$1) AS features
   FROM subjects WHERE id=$1`, s.ID)
	})
}

func (r *request) voidCard(id int64, reason string, reissue bool) (any, error) {
	var plan Plan
	var issuer int64
	var state string
	err := r.tx.QueryRow(r, `SELECT b.snapshot,b.issuer_id,c.status FROM cards c JOIN batches b ON c.batch_id=b.id WHERE c.id=$1 FOR UPDATE OF c`, id).
		Scan(&plan, &issuer, &state)
	if err != nil {
		return nil, err
	}
	if !r.actor.owns(issuer) || !r.actor.app(plan.App) || !r.actor.can("cards") {
		return nil, forbidden
	}
	if state != "new" {
		return nil, conflict("CARD_STATE", "仅可作废未使用的卡")
	}
	if _, err = r.tx.Exec(r, "UPDATE cards SET status='void',void_reason=$1 WHERE id=$2", reason, id); err != nil {
		return nil, err
	}
	if err = r.log("card.void", id, plan.App, 0, reason); err != nil {
		return nil, err
	}
	if !reissue {
		return nil, nil
	}
	if issuer != r.actor.ID || !r.actor.can("issue") {
		return nil, forbidden
	}
	return r.makeBatch(quotation{Plan: plan}, 1, fmt.Sprintf("补发 #%d", id), id)
}

func voidCard(r *request) (any, error) {
	var in struct {
		Reason  string `json:"reason"`
		Replace bool   `json:"replace"`
	}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if !nonempty(in.Reason, 500) {
		return nil, invalid("请填写原因")
	}
	return r.opOnce(fmt.Sprint("void:", r.target()), in, func() (any, error) { return r.voidCard(r.target(), in.Reason, in.Replace) })
}
