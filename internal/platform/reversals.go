package platform

import (
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Reversing the original entries also undoes discounts or historical margin,
// even if today's agent hierarchy or prices differ.
func (r *request) reverseLedger(ref, reason string, batchID int64) (string, error) {
	rows, err := r.tx.Query(r, `SELECT id,agent_id,amount,coalesce(counterparty,0) FROM ledger
  WHERE ref=$1 AND (($2::bigint=0 AND kind IN ('deposit','transfer_in','transfer_out','subsidy'))
    OR (batch_id=$2 AND kind IN ('issue','margin')))
  ORDER BY agent_id,id FOR UPDATE`, ref, batchID)
	if err != nil {
		return "", err
	}
	type entry struct{ ID, Agent, Amount, Other int64 }
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[entry])
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		return "", invalid("找不到可冲正的原始流水")
	}
	var already bool
	if err = r.tx.QueryRow(r, "SELECT EXISTS(SELECT FROM ledger WHERE reversed_id=$1)", items[0].ID).Scan(&already); err != nil {
		return "", err
	}
	if already {
		return "", conflict("ALREADY_REVERSED", "该交易已经冲正")
	}
	newRef := randomCode(12)
	for _, item := range items {
		_, err = r.move(movement{agent: item.Agent, other: item.Other, kind: "reversal", amount: -item.Amount, ref: newRef, reason: reason, reversed: item.ID, batch: batchID})
		if err != nil {
			return "", err
		}
	}
	return newRef, nil
}

func reverseOrder(r *request) (any, error) {
	var in struct {
		Reason string `json:"reason"`
	}
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if !nonempty(in.Reason, 500) {
		return nil, invalid("请填写冲正原因")
	}
	id := r.target()
	return r.opOnce(fmt.Sprint("reverse-batch:", id), in, func() (any, error) {
		var qty int64
		var app int64
		if err := r.tx.QueryRow(r, `SELECT quantity,app_id FROM batches
   WHERE id=$1 AND total>0 AND reversed_at IS NULL FOR UPDATE`, id).Scan(&qty, &app); err != nil {
			return nil, err
		}
		// Recheck "new" under the update locks. A concurrent redemption wins or
		// loses atomically, and a partial cancellation always rolls back.
		tag, err := r.tx.Exec(r, `UPDATE cards SET status='void',void_reason=$1,frozen=false,
            delivery=NULL,revision=revision+1 WHERE batch_id=$2 AND status='new'`, in.Reason, id)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() != qty {
			return nil, conflict("BATCH_IN_USE", "仅可整单冲正全部卡密未使用且未作废的批次")
		}
		ref, err := r.reverseLedger(fmt.Sprint("B", id), in.Reason, id)
		if err != nil {
			return nil, err
		}
		if _, err = r.tx.Exec(r, "UPDATE batches SET reversed_at=clock_timestamp(),delivery=NULL WHERE id=$1", id); err != nil {
			return nil, err
		}
		return object{"ref": ref}, r.log("batch.reverse", id, app, 0, ref+" · "+in.Reason)
	})
}
