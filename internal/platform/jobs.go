package platform

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"ikey/internal/store"
)

type jobSpec struct {
	Resource string            `json:"resource"`
	Action   string            `json:"action"`
	IDs      []int64           `json:"ids"`
	Exclude  []int64           `json:"exclude"`
	Filters  map[string]string `json:"filters"`
	All      bool              `json:"all"`
	Expected *int64            `json:"expected"`
	Reason   string            `json:"reason,omitempty"`
	Version  string            `json:"version,omitempty"`
	Codes    []string          `json:"codes,omitempty"`
}

func validJob(job jobSpec, a operator) bool {
	if job.Action == "export" {
		return slices.Contains([]string{"plans", "cards", "users", "ledger", "batches", "audit", "redemptions", "agents"}, job.Resource)
	}
	if job.Resource == "users" {
		return a.can("users") && a.userAction(job.Action) && slices.Contains([]string{"freeze", "unfreeze", "kick", "unbind"}, job.Action)
	}
	return job.Resource == "cards" && job.Action != "copy" && a.canHandleCards(job.Action)
}

var selectionChanged = conflict("SELECTION_CHANGED", "所选记录或状态已变化，请刷新后重新确认")

func (in jobSpec) checkCount(n int64) error {
	if in.Expected != nil && n != *in.Expected {
		return selectionChanged
	}
	if n == 0 {
		return invalid("没有符合范围的目标")
	}
	return nil
}

func (r *request) selection(in jobSpec) (relation, error) {
	if !in.All && len(in.IDs) == 0 {
		return relation{}, invalid("请选择处理目标")
	}
	values := url.Values{}
	if in.All || in.Resource == "cards" {
		for key, value := range in.Filters {
			values.Set(key, value)
		}
	}
	q, err := r.selectRows(in.Resource, values)
	if err != nil {
		return q, err
	}
	if in.Resource == "cards" {
		if err := q.filterCodes(in.Codes); err != nil {
			return q, err
		}
	}
	if !in.All {
		q.filter(q.id + "=ANY(" + q.param(in.IDs) + ")")
	}
	if len(in.Exclude) > 0 {
		q.filter(q.id + "<>ALL(" + q.param(in.Exclude) + ")")
	}
	return q, nil
}

func (r *request) snapshotJob(id int64, in jobSpec, q relation) (int64, error) {
	if in.Resource == "cards" && in.Version != "" {
		_, targets, err := r.inspectCards(in, q)
		if err != nil {
			return 0, err
		}
		if len(targets) == 0 {
			return 0, invalid("所选卡密均无法执行该操作")
		}
		return r.tx.CopyFrom(r, pgx.Identifier{"job_items"}, []string{"job_id", "target_id", "card_revision", "card_owner"},
			pgx.CopyFromSlice(len(targets), func(i int) ([]any, error) {
				c := targets[i]
				return []any{id, c.ID, c.Revision, c.Owner}, nil
			}))
	}
	columns, fields := "job_id,target_id", q.param(id)+","+q.id
	if in.Resource == "cards" {
		columns += ",card_revision,card_owner"
		fields += ",c.revision,coalesce(u.owner_id,0)"
	}
	tag, err := r.tx.Exec(r, "INSERT INTO job_items("+columns+") SELECT "+fields+q.source(), q.args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), in.checkCount(tag.RowsAffected())
}

func createJob(r *request) (any, error) {
	var in jobSpec
	if err := r.bind(&in); err != nil {
		return nil, err
	}
	if !validJob(in, r.actor) || !in.All && len(in.IDs) == 0 {
		return nil, invalid("请选择任务和处理目标")
	}
	if len(in.Reason) > 500 || (in.Resource == "cards" && in.Action != "export" && in.Version != "" && !nonempty(in.Reason, 500)) {
		return nil, invalid("请填写操作原因，最多 500 字节")
	}
	return r.opOnce("job", in, func() (any, error) {
		q, err := r.selection(in)
		if err != nil {
			return nil, err
		}
		var id int64
		if err = r.tx.QueryRow(r, "INSERT INTO jobs(operator_id,resource,action,reason,total) VALUES($1,$2,$3,$4,0) RETURNING id", r.actor.ID, in.Resource, in.Action, in.Reason).Scan(&id); err != nil {
			return nil, err
		}
		n, err := r.snapshotJob(id, in, q)
		if err != nil {
			return nil, err
		}
		if _, err = r.tx.Exec(r, "UPDATE jobs SET total=$1 WHERE id=$2", n, id); err != nil {
			return nil, err
		}
		return object{"id": id, "total": n}, r.log("job.create", id, 0, 0, fmt.Sprintf("%s · %s · %d 条", in.Resource, in.Action, n))
	})
}

func (r *request) updateItems(jobID int64, job jobSpec, items []cardTarget) (int, error) {
	failed := 0
	reason := job.Reason
	if reason == "" {
		reason = "批量任务 " + r.id
	}
	for _, item := range items {
		id := item.ID
		var result any
		err := pgx.BeginFunc(r, r.tx, func(tx pgx.Tx) error {
			step := *r
			step.tx = tx
			step.q = store.New(tx)
			if job.Resource == "cards" {
				var err error
				result, err = step.applyCard(item, job.Action, reason, "", true)
				return err
			}
			return step.applyUser(id, userCommand{Action: job.Action, Reason: reason})
		})
		status, msg := "done", ""
		if err != nil {
			result = nil
			status, msg = "failed", publicError(err).Message
			failed++
		}
		if _, err = r.tx.Exec(r, "UPDATE job_items SET status=$1,error=$2,result=$5 WHERE job_id=$3 AND target_id=$4", status, msg, jobID, id, result); err != nil {
			return 0, err
		}
	}
	return failed, nil
}

func (r *request) exportItems(jobID int64, job jobSpec, ids []int64) (int, error) {
	q, err := r.relation(job.Resource)
	if errors.Is(err, forbidden) {
		return r.denyItems(jobID, ids)
	}
	if err != nil {
		return 0, err
	}
	targets := q.param(ids)
	jobParam := q.param(jobID)
	q.filter(q.id + "=ANY(" + targets + ")")
	if job.Resource == "cards" {
		// Do not substitute a later activation or a different owner for a
		// confirmed row. Pre-upgrade jobs have no recorded revision.
		q.filter(`EXISTS(SELECT FROM job_items snapshot
			WHERE snapshot.job_id=` + jobParam + ` AND snapshot.target_id=c.id
			  AND (snapshot.card_revision IS NULL OR
			       (snapshot.card_revision=c.revision AND snapshot.card_owner=coalesce(u.owner_id,0))))`)
	}
	// Statistics for a just-created job can underestimate its size. Materialize
	// the scoped join once and constrain both sides to the current chunk.
	sql := "WITH visible AS MATERIALIZED (SELECT " + q.columns + q.source() + `), changes AS (
  UPDATE job_items i SET result=to_jsonb(v),
   status=CASE WHEN v.id IS NULL THEN 'failed' ELSE 'done' END,
   error=CASE WHEN v.id IS NULL THEN '目标不可见、已移除或状态已变化' ELSE '' END
  FROM unnest(` + targets + `::bigint[]) AS picked(id) LEFT JOIN visible v ON v.id=picked.id
  WHERE i.job_id=` + jobParam + ` AND i.target_id=picked.id AND i.target_id=ANY(` + targets + `)
  RETURNING i.status)
  SELECT count(*) FROM changes WHERE status='failed'`
	var failed int
	err = r.tx.QueryRow(r, sql, q.args...).Scan(&failed)
	return failed, err
}

func (r *request) denyItems(jobID int64, ids []int64) (int, error) {
	_, err := r.tx.Exec(r, "UPDATE job_items SET status='failed',error='当前账号无权操作' WHERE job_id=$1 AND target_id=ANY($2)", jobID, ids)
	return len(ids), err
}

// A job row lock leases the next chunk. Commit the business changes and the
// matching progress together, so a process restart can safely resume it.
func (s *Server) runChunk(ctx context.Context) (bool, error) {
	found := false
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var job jobSpec
		var jobID, actorID int64
		err := tx.QueryRow(ctx, `SELECT id,operator_id,action,resource,reason FROM jobs WHERE finished_at IS NULL
   ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&jobID, &actorID, &job.Action, &job.Resource, &job.Reason)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		r := &request{Context: ctx, tx: tx, q: store.New(tx), Server: s, id: fmt.Sprint("J", jobID), ip: "worker"}
		authErr := r.loadOperator(actorID)
		if authErr != nil && !errors.Is(authErr, unauthorized) {
			return authErr
		}
		rows, err := tx.Query(ctx, `SELECT target_id,coalesce(card_revision,0),coalesce(card_owner,0)
			FROM job_items WHERE job_id=$1 AND status='pending' ORDER BY target_id LIMIT 50`, jobID)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (cardTarget, error) {
			var c cardTarget
			err := row.Scan(&c.ID, &c.Revision, &c.Owner)
			return c, err
		})
		if err != nil {
			return err
		}
		ids := make([]int64, len(items))
		for i, item := range items {
			ids[i] = item.ID
		}
		var failed int
		switch {
		case authErr != nil || !validJob(job, r.actor):
			failed, err = r.denyItems(jobID, ids)
		case job.Action == "export":
			failed, err = r.exportItems(jobID, job, ids)
		default:
			failed, err = r.updateItems(jobID, job, items)
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE jobs SET done=done+$2,failed=failed+$3,
   finished_at=CASE WHEN done+$2=total THEN clock_timestamp() END WHERE id=$1`, jobID, len(ids), failed)
		return err
	})
	return found, err
}

func (s *Server) maintain(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		r := &request{Context: ctx, tx: tx, Server: s}
		if err := r.settleAbandoned(); err != nil {
			return err
		}
		for _, statement := range []string{
			"DELETE FROM console_sessions WHERE valid_until<=now()",
			"DELETE FROM job_items WHERE job_id IN (SELECT id FROM jobs WHERE action='export' AND finished_at<now()-interval '7 days') AND status='done' AND result IS NOT NULL",
		} {
			if _, err := tx.Exec(ctx, statement); err != nil {
				return err
			}
		}
		var due bool
		if err := tx.QueryRow(ctx, "SELECT NOT EXISTS(SELECT FROM reconciliation WHERE day=current_date)").Scan(&due); err != nil {
			return err
		}
		if due {
			_, err := reconcile(ctx, tx)
			return err
		}
		return nil
	})
}

func (s *Server) Work(ctx context.Context) {
	next := time.Time{}
	for ctx.Err() == nil {
		if time.Now().After(next) {
			if err := s.maintain(ctx); err != nil {
				log.Printf("维护任务: %v", err)
			}
			next = time.Now().Add(time.Minute)
		}
		found, err := s.runChunk(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("处理任务: %v", err)
		}
		if found && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(750 * time.Millisecond):
		}
	}
}

func jobFailures(r *request) (any, error) {
	return r.rows(`SELECT target_id,error FROM job_items i JOIN jobs j ON j.id=i.job_id
  WHERE j.operator_id=$1 AND j.id=$2 AND i.status='failed' ORDER BY target_id LIMIT 200`, r.actor.ID, r.target())
}

func retryJob(r *request) (any, error) {
	var id int64
	err := r.tx.QueryRow(r, `UPDATE jobs SET finished_at=NULL,done=done-failed,failed=0 WHERE id=$1 AND operator_id=$2 AND failed>0
   AND finished_at>now()-interval '7 days' RETURNING id`, r.target(), r.actor.ID).Scan(&id)
	if err != nil {
		return nil, err
	}
	if _, err = r.tx.Exec(r, "UPDATE job_items SET status='pending',error='' WHERE job_id=$1 AND status='failed'", id); err != nil {
		return nil, err
	}
	return nil, r.log("job.retry", id, 0, 0, "重试失败项")
}

func csvValue(value any) string {
	if value == nil {
		return ""
	}
	var text string
	switch v := value.(type) {
	case string:
		text = v
	case json.Number:
		return v.String()
	default:
		raw, _ := json.Marshal(value)
		text = string(raw)
	}
	if strings.HasPrefix(text, "\t") || strings.HasPrefix(text, "\r") || strings.HasPrefix(text, "\n") || strings.ContainsAny(firstNonSpace(text), "=+-@") {
		return "'" + text
	}
	return text
}

func firstNonSpace(text string) string {
	for _, char := range strings.TrimSpace(text) {
		return string(char)
	}
	return ""
}

func jobDownload(r *request) (any, error) {
	var res string
	id := r.target()
	err := r.tx.QueryRow(r, `SELECT resource FROM jobs WHERE operator_id=$1 AND id=$2 AND action='export'
  AND finished_at>now()-interval '7 days'`, r.actor.ID, id).Scan(&res)
	if err != nil {
		return nil, err
	}
	q, err := r.relation(res)
	if err != nil {
		return nil, err
	}
	// Check visibility again at download. A scope reduction also applies to past exports.
	columns, result := q.id+" AS id", "item.result"
	scope := ""
	if res == "cards" && !r.actor.Admin {
		// The issuer can still see an issued card after the login user is
		// transferred. An older CSV may also contain that user's grant details.
		columns = q.columns
		scope = ` AND (v.in_scope OR item.result->>'in_scope' IS DISTINCT FROM 'true')`
		if !r.actor.can("users") {
			result = "item.result - 'subject_id'"
		}
	}
	sql := "SELECT " + result + " FROM job_items item JOIN (SELECT " + columns + q.source() +
		") v ON v.id=item.target_id WHERE item.job_id=" + q.param(id) + " AND item.status='done'" + scope + " ORDER BY item.target_id"
	rows, err := r.tx.Query(r, sql, q.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// Spool large exports to a private file. HTTP delivery begins after the
	// complete CSV and its audit event have both succeeded.
	r.export, err = os.CreateTemp("", "ikey-export-*.csv")
	if err != nil {
		return nil, err
	}
	if _, err = r.export.WriteString("\ufeff"); err != nil {
		return nil, err
	}
	writer := csv.NewWriter(r.export)
	writer.UseCRLF = true
	var keys []string
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var row object
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&row); err != nil {
			return nil, err
		}
		if keys == nil {
			for k := range row {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			if err := writer.Write(keys); err != nil {
				return nil, err
			}
		}
		values := make([]string, len(keys))
		for i, k := range keys {
			values[i] = csvValue(row[k])
		}
		if err := writer.Write(values); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if keys == nil {
		return nil, invalid("没有可下载的记录")
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	if _, err = r.export.Seek(0, 0); err != nil {
		return nil, err
	}
	return download{Name: "ikey-" + res + "-" + strconv.FormatInt(id, 10) + ".csv"}, r.log("job.download", id, 0, 0, res)
}
