package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"

	"github.com/jackc/pgx/v5"
)

// The database keeps the 'used' fact for reconciliation after a login card is revoked.
const cardStatus = `CASE WHEN c.revoked THEN 'void' ELSE c.status END`
const cardAllowed = `login_allowed(a.policy,b.snapshot->>'kind')`
const cardTargetColumns = `c.id,coalesce(b.app_id,0),b.issuer_id,b.snapshot->>'kind',` + cardStatus + `,
	c.frozen,c.deleted_at IS NOT NULL,c.delivery IS NOT NULL,` + cardAllowed + `,c.revision,
	coalesce(u.id,0),coalesce(u.owner_id,0),` + online

type cardTarget struct {
	ID, App, Issuer                       int64
	Kind, Status                          string
	Frozen, Deleted, HasDelivery, Allowed bool
	Revision, Subject, Owner              int64
	Online                                bool
}

func (c *cardTarget) fields() []any {
	return []any{&c.ID, &c.App, &c.Issuer, &c.Kind, &c.Status, &c.Frozen, &c.Deleted, &c.HasDelivery, &c.Allowed,
		&c.Revision, &c.Subject, &c.Owner, &c.Online}
}

func (a operator) canHandleCards(action string) bool {
	switch action {
	case "freeze", "unfreeze":
		return a.can("card_freeze")
	case "delete":
		return a.can("card_delete")
	case "void":
		return a.can("cards") || a.can("card_void_active")
	case "replace":
		return a.can("cards") && a.can("issue")
	case "copy":
		return a.can("issue")
	case "export":
		return a.can("card_access")
	}
	return false
}

func (c cardTarget) active() bool {
	return c.Kind == "single" && c.Status == "used"
}

// Use the same rules for the preview, individual requests and queued work.
func (c cardTarget) check(a operator, action string) error {
	if !a.canHandleCards(action) || !a.owns(c.Issuer) || !a.app(c.App) {
		return forbidden
	}
	if action == "export" {
		return nil
	}
	if c.Deleted {
		return conflict("CARD_STATE", "已删除的卡密只可查看")
	}
	if c.Kind == "single" && c.Subject != 0 && !a.owns(c.Owner) {
		return denied("FORBIDDEN", "登录卡用户已超出服务范围")
	}
	if c.active() && c.Subject == 0 {
		return selectionChanged
	}
	if action == "replace" || action == "copy" {
		if c.Issuer != a.ID && (!a.Admin || action == "replace") {
			return denied("FORBIDDEN", "仅原提卡人可处理")
		}
		if c.Status != "new" {
			return conflict("CARD_STATE", "仅可提取或补发未使用卡")
		}
		if !c.Allowed {
			return denied("LOGIN_MODE_DISABLED", "应用已暂停该卡类")
		}
		if c.Frozen {
			return denied("CARD_FROZEN", "卡密已冻结")
		}
		if action == "copy" && !c.HasDelivery {
			return conflict("NO_DELIVERY", "原交付文件已清理")
		}
		return nil
	}
	if c.Status == "void" || c.Status == "used" && !c.active() {
		if action == "delete" {
			return nil
		}
		return conflict("CARD_STATE", "已作废或已核销的卡密仅可删除")
	}
	if action == "void" || action == "delete" {
		if c.active() && !a.can("card_void_active") {
			return denied("FORBIDDEN", "缺少作废已激活登录卡的权限")
		}
		if c.Status == "new" && !a.can("cards") {
			return denied("FORBIDDEN", "缺少作废未用卡的权限")
		}
	}
	if action == "freeze" && c.Frozen {
		return conflict("CARD_STATE", "卡密已冻结")
	}
	if action == "unfreeze" && !c.Frozen {
		return conflict("CARD_STATE", "卡密未冻结")
	}
	return nil
}

type cardPreview struct {
	Total       int            `json:"total"`
	Eligible    int            `json:"eligible"`
	Online      int            `json:"online"`
	Activated   int            `json:"activated"`
	Skipped     map[string]int `json:"skipped"`
	Version     string         `json:"version"`
	fingerprint hash.Hash
}

// The preview version binds the identity of each selected row, including
// transfers and state changes that leave the total number of rows unchanged.
func (r *request) newCardPreview(action string) cardPreview {
	out := cardPreview{Skipped: map[string]int{}, fingerprint: sha256.New()}
	fmt.Fprintf(out.fingerprint, "%d/%s\n", r.actor.ID, action)
	return out
}

func (p *cardPreview) include(c cardTarget, actor operator, action string) bool {
	p.Total++
	affectsLogin := c.active() && (action == "void" || action == "delete" || action == "freeze")
	// Session churn on an activated card must not invalidate a copy of unused stock.
	c.Online = c.Online && affectsLogin
	fmt.Fprintln(p.fingerprint, c)
	if err := c.check(actor, action); err != nil {
		reason := publicError(err).Message
		p.Skipped[reason]++
		fmt.Fprintln(p.fingerprint, reason)
		return false
	}
	if affectsLogin {
		p.Activated++
		if c.Online {
			p.Online++
		}
	}
	p.Eligible++
	return true
}

func (p *cardPreview) verify(in jobSpec) error {
	p.Version = hex.EncodeToString(p.fingerprint.Sum(nil))
	if in.Version != "" && in.Version != p.Version {
		return selectionChanged
	}
	return in.checkCount(int64(p.Total))
}

func (r *request) inspectCards(in jobSpec, q relation) (cardPreview, []cardTarget, error) {
	out := r.newCardPreview(in.Action)
	rows, err := r.tx.Query(r, "SELECT "+cardTargetColumns+q.source()+" ORDER BY c.id", q.args...)
	if err != nil {
		return out, nil, err
	}
	defer rows.Close()
	var targets []cardTarget
	for rows.Next() {
		var c cardTarget
		if err := rows.Scan(c.fields()...); err != nil {
			return out, nil, err
		}
		if out.include(c, r.actor, in.Action) && in.Version != "" {
			targets = append(targets, c)
		}
	}
	if err := rows.Err(); err != nil {
		return out, nil, err
	}
	err = out.verify(in)
	return out, targets, err
}

func previewCards(r *request) (any, error) {
	var in jobSpec
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	in.Resource = "cards"
	if !r.actor.canHandleCards(in.Action) {
		return nil, forbidden
	}
	q, err := r.selection(in)
	if err != nil {
		return nil, err
	}
	out, _, err := r.inspectCards(in, q)
	return out, err
}

type cardCommand struct {
	Reason   string `json:"reason"`
	Replace  bool   `json:"replace"`
	Revision int64  `json:"revision,omitempty"`
	Version  string `json:"version,omitempty"`
}

func changeCard(action string) handler {
	return func(r *request) (any, error) {
		var in cardCommand
		if err := r.bind(&in); err != nil {
			return nil, err
		}
		if !nonempty(in.Reason, 500) {
			return nil, invalid("请填写操作原因")
		}
		op := action
		if in.Replace && action == "void" {
			op = "replace"
		}
		if !r.actor.canHandleCards(op) {
			return nil, forbidden
		}
		target := cardTarget{ID: r.target(), Revision: in.Revision}
		return r.opOnce(fmt.Sprintf("%s:%d", action, target.ID), in, func() (any, error) {
			return r.applyCard(target, op, in.Reason, in.Version, false)
		})
	}
}

// Lock in the same order as login: application, card, then the single-card
// subject. A transfer or activation racing the request must be checked under lock.
func (r *request) applyCard(expected cardTarget, action, reason, version string, queued bool) (any, error) {
	_, err := r.tx.Exec(r, `SELECT a.id FROM cards c JOIN batches b ON b.id=c.batch_id JOIN apps a ON a.id=b.app_id
		WHERE c.id=$1 FOR SHARE OF a`, expected.ID)
	if err != nil {
		return nil, err
	}
	q, err := r.relation("cards")
	if err != nil {
		return nil, err
	}
	q.filter("c.id=" + q.param(expected.ID))
	var c cardTarget
	err = r.tx.QueryRow(r, "SELECT "+cardTargetColumns+q.source()+" FOR UPDATE OF c", q.args...).Scan(c.fields()...)
	if errors.Is(err, pgx.ErrNoRows) && !r.actor.Admin {
		return nil, forbidden
	}
	if err != nil {
		return nil, err
	}
	var s subject
	if c.Subject != 0 {
		s, err = r.lockSubject(c.Subject)
		if err != nil {
			return nil, err
		}
		c.Owner = s.Owner
	}
	if err := c.check(r.actor, action); err != nil {
		return nil, err
	}
	if version != "" {
		preview := r.newCardPreview(action)
		preview.include(c, r.actor, action)
		if err := preview.verify(jobSpec{Version: version}); err != nil {
			return nil, err
		}
	}
	if expected.Revision != 0 && (c.Revision != expected.Revision || queued && c.Owner != expected.Owner) {
		return nil, selectionChanged
	}
	// Queued operations from older consoles only applied to unused cards.
	if queued && expected.Revision == 0 && action == "void" && c.Status != "new" {
		return nil, conflict("CARD_STATE", "该任务仅可作废未使用卡")
	}
	stopping := action == "void" || action == "delete" || action == "replace"
	if stopping {
		_, err = r.tx.Exec(r, `UPDATE cards SET
			status=CASE WHEN status='new' THEN 'void' ELSE status END,
			revoked=revoked OR $2,
			void_reason=CASE WHEN status='new' OR $2 THEN $3 ELSE void_reason END,
			deleted_at=CASE WHEN $4 THEN clock_timestamp() END,
			frozen=false,delivery=NULL,revision=revision+1 WHERE id=$1`, c.ID, c.active(), reason, action == "delete")
	} else {
		_, err = r.tx.Exec(r, `UPDATE cards SET frozen=$2,revision=revision+1 WHERE id=$1`, c.ID, action == "freeze")
	}
	if err != nil {
		return nil, err
	}
	if c.active() && (stopping || action == "freeze") {
		if err = r.q.RevokeSessions(r, s.ID); err != nil {
			return nil, err
		}
		if err = r.settleSubject(s); err != nil {
			return nil, err
		}
	}
	if err = r.log("card."+action, c.ID, c.App, c.Subject, reason); err != nil {
		return nil, err
	}
	if action != "replace" {
		return nil, nil
	}
	var plan Plan
	if err = r.tx.QueryRow(r, `SELECT b.snapshot FROM batches b JOIN cards c ON c.batch_id=b.id WHERE c.id=$1`, c.ID).Scan(&plan); err != nil {
		return nil, err
	}
	return r.makeBatch(quotation{Plan: plan}, 1, fmt.Sprintf("补发 #%d", c.ID), c.ID)
}
