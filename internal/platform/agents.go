package platform

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"ikey/internal/store"
)

type priceRule struct {
	PlanID   int64  `json:"plan_id"`
	Price    *int64 `json:"price"`
	Disabled bool   `json:"disabled"`
}

type agentInput struct {
	OpeningFee   int64       `json:"opening_fee"`
	OpeningBonus int64       `json:"opening_bonus"`
	TransferBp   int32       `json:"transfer_bp"`
	ChildRateBp  int32       `json:"child_rate_bp"`
	ExpectedFee  int64       `json:"expected_fee"`
	Username     string      `json:"username"`
	Password     string      `json:"password"`
	Parent       int64       `json:"parent_id"`
	Permissions  []string    `json:"permissions"`
	Apps         []int64     `json:"apps"`
	Prices       []priceRule `json:"prices"`
	Rate         int32       `json:"rate_bp"`
	Scope        string      `json:"scope"`
	Disabled     bool        `json:"disabled"`
	Note         string      `json:"note"`
	Share        bool        `json:"share_margin"`
}

func saveAgent(r *request) (any, error) {
	in := agentInput{TransferBp: 10000, ChildRateBp: 10000, Rate: 10000, Scope: "self", Permissions: []string{}}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if r.web.Request.Method == "POST" {
		// Never store a password-derived fingerprint with the financial request.
		pricing := in
		pricing.Password = ""
		return r.opOnce("agent.create", pricing, func() (any, error) { return r.saveAgent(in, true) })
	}
	return r.saveAgent(in, false)
}

func (r *request) saveAgent(in agentInput, creating bool) (any, error) {
	if in.OpeningFee < 0 || in.OpeningFee > maxAmount || in.OpeningBonus < 0 || in.OpeningBonus > maxAmount || in.TransferBp < 1 || in.TransferBp > 10000 || in.ChildRateBp < 1 || in.ChildRateBp > 10000 {
		return nil, invalid("请检查开户费、赠送金额和下级费率")
	}
	if !validName(in.Username) || in.Rate < 1 || in.Rate > 10000 || len(in.Note) > 500 || in.Permissions == nil {
		return nil, invalid("请检查代理账号、权限和费率")
	}
	for _, p := range in.Permissions {
		if slices.Contains(adminAssignedPermissions, p) {
			if !r.actor.Admin {
				return nil, forbidden
			}
			continue
		}
		if !slices.Contains(agentPermissions, p) {
			return nil, invalid("权限名称无效")
		}
	}
	id := r.target()
	var openingFee, openingBonus int64
	if !r.actor.Admin {
		// A parent may open and manage direct accounts only. Price, app and capability
		// changes on existing accounts remain a platform action.
		if !creating || in.Parent != r.actor.ID || in.Scope != "self" || in.Share || len(in.Prices) > 0 || in.OpeningFee != 0 || in.OpeningBonus != 0 || in.TransferBp != 10000 || in.ChildRateBp != 10000 {
			return nil, forbidden
		}
	}
	if in.Parent != 0 {
		if err := r.lockWallets(in.Parent); err != nil {
			return nil, err
		}
		parent, err := r.q.GetOperator(r, in.Parent)
		if err != nil {
			return nil, err
		}
		if parent.Admin || parent.ParentID != 0 || (parent.Disabled && creating) || in.Parent == id {
			return nil, invalid("上级必须是启用中的一级代理")
		}
		if !r.actor.Admin {
			openingFee, openingBonus = parent.OpeningFee, parent.OpeningBonus
			if !slices.Contains(parent.Permissions, "agents") {
				return nil, forbidden
			}
			if in.ExpectedFee != openingFee {
				return nil, conflict("PRICE_CHANGED", "开户费用已更新，请刷新后确认")
			}
			if in.Rate < parent.RateBp {
				return nil, denied("INVALID_RATE", "下级费率需大于或等于上级费率")
			}
			for _, p := range in.Permissions {
				if !slices.Contains(parent.Permissions, p) {
					return nil, forbidden
				}
			}
		}
		for _, appID := range in.Apps {
			var allowed bool
			if err := r.tx.QueryRow(r, "SELECT EXISTS(SELECT FROM agent_apps WHERE agent_id=$1 AND app_id=$2)", in.Parent, appID).Scan(&allowed); err != nil {
				return nil, err
			}
			if !allowed {
				return nil, denied("APP_SCOPE", "上级未获该应用授权")
			}
		}
	}
	var hash string
	var err error
	if creating || in.Password != "" {
		hash, err = PasswordHash(in.Password)
		if err != nil {
			return nil, err
		}
	}
	if creating {
		err = r.tx.QueryRow(r, `INSERT INTO operators(username,password_hash,parent_id,permissions,scope,rate_bp,disabled,note,share_margin)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, in.Username, hash, optional(in.Parent), in.Permissions, in.Scope, in.Rate, in.Disabled, in.Note, in.Share).Scan(&id)
	} else {
		err = r.tx.QueryRow(r, `UPDATE operators SET password_hash=coalesce(nullif($2,''),password_hash),permissions=$3,
   scope=$4,rate_bp=$5,disabled=$6,note=$7,share_margin=$8
   WHERE id=$1 AND NOT admin AND username=$9 AND coalesce(parent_id,0)=$10 RETURNING id`,
			id, hash, in.Permissions, in.Scope, in.Rate, in.Disabled, in.Note, in.Share, in.Username, in.Parent).Scan(&id)
	}
	if err != nil {
		return nil, err
	}
	if r.actor.Admin {
		_, err = r.tx.Exec(r, "UPDATE operators SET opening_fee=$2,opening_bonus=$3,transfer_bp=$4,child_rate_bp=$5 WHERE id=$1", id, in.OpeningFee, in.OpeningBonus, in.TransferBp, in.ChildRateBp)
		if err != nil {
			return nil, err
		}
	}
	if openingFee > 0 {
		_, err = r.move(movement{agent: in.Parent, other: id, amount: -openingFee, kind: "opening_fee", ref: fmt.Sprint("A", id), reason: "开通下级代理"})
		if err != nil {
			return nil, err
		}
	}
	if openingBonus > 0 {
		_, err = r.move(movement{agent: id, other: in.Parent, amount: openingBonus, kind: "opening_bonus", ref: fmt.Sprint("A", id), reason: "平台开户赠金"})
		if err != nil {
			return nil, err
		}
	}
	if hash != "" || in.Disabled {
		if _, err = r.tx.Exec(r, "DELETE FROM console_sessions WHERE operator_id=$1", id); err != nil {
			return nil, err
		}
	}
	if _, err = r.tx.Exec(r, "DELETE FROM agent_apps WHERE agent_id=$1", id); err != nil {
		return nil, err
	}
	if _, err = r.tx.Exec(r, "DELETE FROM agent_prices WHERE agent_id=$1", id); err != nil {
		return nil, err
	}
	for _, app := range in.Apps {
		if !r.actor.app(app) {
			return nil, forbidden
		}
		if _, err = r.tx.Exec(r, "INSERT INTO agent_apps(agent_id,app_id) VALUES($1,$2)", id, app); err != nil {
			return nil, err
		}
	}
	for _, rule := range in.Prices {
		var app int64
		if err = r.tx.QueryRow(r, "SELECT app_id FROM plans WHERE id=$1 AND kind<>'wallet'", rule.PlanID).Scan(&app); err != nil {
			return nil, err
		}
		if !slices.Contains(in.Apps, app) || rule.Price != nil && (*rule.Price < 1 || *rule.Price > maxAmount) {
			return nil, invalid("请检查卡类所属应用和独立进价")
		}
		_, err = r.tx.Exec(r, `INSERT INTO agent_prices(agent_id,plan_id,price,disabled) VALUES($1,$2,$3,$4)`, id, rule.PlanID, rule.Price, rule.Disabled)
		if err != nil {
			return nil, err
		}
	}
	return object{"id": id}, r.log("agent.save", id, 0, 0, fmt.Sprintf("%s · 费率 %.2f%% · %s", in.Username, float64(in.Rate)/100, strings.Join(in.Permissions, ",")))
}

func saveBulletin(r *request) (any, error) {
	var input struct {
		Body *string `json:"body"`
	}
	if err := r.bind(&input); err != nil {
		return nil, err
	}
	if input.Body == nil || utf8.RuneCountInString(*input.Body) > 1000 {
		return nil, invalid("请提供公告内容，最多 1000 个字符")
	}
	body := strings.TrimSpace(*input.Body)
	if _, err := r.tx.Exec(r, "UPDATE agent_bulletin SET body=$1 WHERE singleton", body); err != nil {
		return nil, err
	}
	action := "更新代理公告"
	if body == "" {
		action = "撤下代理公告"
	}
	return nil, r.log("agent.bulletin", "agents", 0, 0, action)
}

func agentTree(r *request) (any, error) {
	parent, err := intParam(r.web.Query("parent_id"), 0)
	if err != nil {
		return nil, err
	}
	if !r.actor.Admin && parent != r.actor.ID && !(r.actor.Scope == "tree" && r.actor.owns(parent)) {
		return nil, forbidden
	}
	return r.rows(`SELECT a.id,a.username,a.disabled,
  EXISTS(SELECT FROM operators c WHERE c.parent_id=a.id) AS children
  FROM operators a WHERE NOT a.admin AND coalesce(a.parent_id,0)=$1 ORDER BY id`, parent)
}

func (r *request) lockWallets(ids ...int64) error {
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		if id == 0 {
			continue
		}
		var locked int64
		err := r.tx.QueryRow(r, "SELECT id FROM operators WHERE id=$1 AND NOT admin FOR UPDATE", id).Scan(&locked)
		if err != nil {
			return err
		}
	}
	return nil
}

type movement struct {
	agent    int64
	amount   int64
	kind     string
	other    int64
	reason   string
	ref      string
	batch    int64
	reversed int64
}

func (r *request) move(m movement) (int64, error) {
	balance, err := r.q.ChangeBalance(r, store.ChangeBalanceParams{ID: m.agent, Delta: m.amount})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, conflict("INSUFFICIENT_BALANCE", "钱包余额不足")
	}
	if err != nil {
		return 0, err
	}
	if m.amount == 0 {
		return balance, nil
	}
	_, err = r.tx.Exec(r, `INSERT INTO ledger(agent_id,actor_id,counterparty,ref,kind,amount,balance,reason,batch_id,reversed_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, m.agent, r.actor.ID, optional(m.other), m.ref, m.kind, m.amount, balance, m.reason, optional(m.batch), optional(m.reversed))
	return balance, err
}

func fundAgent(r *request) (any, error) {
	var in struct {
		ID           int64  `json:"agent_id"`
		ExpectedCost *int64 `json:"expected_cost"`
		Amount       int64  `json:"amount"`
		Reason       string `json:"reason"`
	}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if in.Amount <= 0 || in.Amount > maxAmount || !nonempty(in.Reason, 500) || in.ID == r.actor.ID {
		return nil, invalid("请检查金额、收款人和说明")
	}
	return r.opOnce("fund", in, func() (any, error) {
		var sender int64
		kind := "deposit"
		ref := randomCode(12)
		if !r.actor.Admin {
			sender = r.actor.ID
			kind = "transfer_in"
		}
		if err := r.lockWallets(sender, in.ID); err != nil {
			return nil, err
		}
		target, err := r.q.GetOperator(r, in.ID)
		if err != nil {
			return nil, err
		}
		if target.Disabled || !r.actor.Admin && target.ParentID != sender {
			return nil, forbidden
		}
		cost := in.Amount
		if sender != 0 {
			upper, err := r.q.GetOperator(r, sender)
			if err != nil {
				return nil, err
			}
			if upper.Disabled || !slices.Contains(upper.Permissions, "funds") {
				return nil, forbidden
			}
			cost = max(1, (in.Amount*int64(upper.TransferBp)+5000)/10000)
			if in.ExpectedCost != nil && cost != *in.ExpectedCost || in.ExpectedCost == nil && cost != in.Amount {
				return nil, conflict("PRICE_CHANGED", "划拨扣费已变化，请刷新后确认")
			}
			if _, err = r.move(movement{agent: sender, other: in.ID, kind: "transfer_out", amount: -cost, ref: ref, reason: in.Reason}); err != nil {
				return nil, err
			}
		}
		balance, err := r.move(movement{agent: in.ID, other: sender, kind: kind, amount: cost, ref: ref, reason: in.Reason})
		if err != nil {
			return nil, err
		}
		if cost < in.Amount {
			balance, err = r.move(movement{agent: in.ID, other: sender, kind: "subsidy", amount: in.Amount - cost, ref: ref, reason: "平台划拨补贴"})
			if err != nil {
				return nil, err
			}
		}
		return object{"ref": ref, "balance": balance, "cost": cost}, r.log("wallet.fund", in.ID, 0, 0, fmt.Sprintf("%s · %d 分 · %s", ref, in.Amount, in.Reason))
	})
}

func reverseTransfer(r *request) (any, error) {
	var in struct {
		Ref    string `json:"ref"`
		Reason string `json:"reason"`
	}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if !nonempty(in.Reason, 500) {
		return nil, invalid("请填写冲正原因")
	}
	return r.opOnce("reverse", in, func() (any, error) {
		ref, err := r.reverseLedger(in.Ref, in.Reason, 0)
		if err != nil {
			return nil, err
		}
		return object{"ref": ref}, r.log("wallet.reverse", in.Ref, 0, 0, in.Reason)
	})
}

func walletRedeem(r *request) (any, error) {
	if r.actor.Admin {
		return nil, forbidden
	}
	var in struct {
		Card string `json:"card"`
	}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if !r.allow("wallet:" + r.ip) {
		return nil, limited
	}
	return r.opOnce("wallet_redeem", in, func() (any, error) {
		card, err := r.lookupCard(in.Card, "wallet", 0)
		if err != nil {
			return nil, err
		}
		if err = r.use(card, 0, r.actor.ID); err != nil {
			return nil, err
		}
		ref := randomCode(12)
		balance, err := r.move(movement{agent: r.actor.ID, kind: "wallet_card", amount: card.plan.WalletValue, batch: card.batch, ref: ref, reason: "代理充值卡"})
		if err != nil {
			return nil, err
		}
		return object{"balance": balance, "ref": ref}, r.log("wallet.redeem", card.id, 0, 0, ref)
	})
}
